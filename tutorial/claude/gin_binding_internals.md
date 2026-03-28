# Gin 参数绑定（binding）内部源码深度解析

> 源码版本：gin-gonic/gin（本地项目）
> 涉及文件：`binding/binding.go`、`binding/json.go`、`binding/form.go`、`binding/form_mapping.go`、`binding/default_validator.go`、`binding/uri.go`、`binding/query.go`、`binding/header.go`、`context.go`

---

## 目录

1. [整体架构：三层接口体系](#整体架构三层接口体系)
2. [接口定义与全局实例](#接口定义与全局实例)
3. [Default()：自动选择绑定器](#default自动选择绑定器)
4. [Context 层：Bind vs ShouldBind](#context-层bind-vs-shouldbind)
5. [JSON 绑定器：两个全局开关](#json-绑定器两个全局开关)
6. [Form 绑定族：三种变体](#form-绑定族三种变体)
7. [form_mapping：反射映射引擎（核心）](#form_mapping反射映射引擎核心)
8. [Query 绑定](#query-绑定)
9. [URI 绑定](#uri-绑定)
10. [Header 绑定](#header-绑定)
11. [defaultValidator：懒加载校验引擎](#defaultvalidator懒加载校验引擎)
12. [Tag 系统完整参考](#tag-系统完整参考)
13. [完整使用示例](#完整使用示例)
14. [总结：绑定流程全景图](#总结绑定流程全景图)

---

## 整体架构：三层接口体系

Gin binding 分为三层接口，分别对应不同的数据来源：

```
┌─────────────────────────────────────────────────────────────┐
│                      Binding Interface                       │
│         Bind(*http.Request, any) error                       │
│    → JSON / XML / Form / Query / Header / YAML / TOML …     │
├─────────────────────────────────────────────────────────────┤
│                    BindingBody Interface                      │
│  extends Binding + BindBody([]byte, any) error               │
│    → JSON / XML / YAML / TOML / Plain / ProtoBuf / BSON      │
├─────────────────────────────────────────────────────────────┤
│                    BindingUri Interface                       │
│         BindUri(map[string][]string, any) error              │
│    → Uri（路由参数 /:id）                                     │
└─────────────────────────────────────────────────────────────┘
```

---

## 接口定义与全局实例

### 源码（`binding/binding.go` L29-L68）

```go
// 基础绑定接口：从 *http.Request 中读取数据
type Binding interface {
    Name() string
    Bind(*http.Request, any) error
}

// 扩展：支持从已读取的 []byte body 中绑定（用于 ShouldBindBodyWith）
type BindingBody interface {
    Binding
    BindBody([]byte, any) error
}

// URI 参数绑定，数据源是路由参数 map
type BindingUri interface {
    Name() string
    BindUri(map[string][]string, any) error
}
```

### 全局单例绑定器

```go
// binding/binding.go L77-L92
var (
    JSON          BindingBody = jsonBinding{}
    XML           BindingBody = xmlBinding{}
    Form          Binding     = formBinding{}
    Query         Binding     = queryBinding{}
    FormPost      Binding     = formPostBinding{}
    FormMultipart Binding     = formMultipartBinding{}
    ProtoBuf      BindingBody = protobufBinding{}
    MsgPack       BindingBody = msgpackBinding{}
    YAML          BindingBody = yamlBinding{}
    Uri           BindingUri  = uriBinding{}
    Header        Binding     = headerBinding{}
    Plain         BindingBody = plainBinding{}
    TOML          BindingBody = tomlBinding{}
    BSON          BindingBody = bsonBinding{}
)
```

**所有绑定器都是空结构体**（`jsonBinding{}`），没有任何状态，天然线程安全，可全局复用。

---

## Default()：自动选择绑定器

`c.Bind()` 调用此函数自动按 HTTP Method + Content-Type 选择绑定器：

```go
// binding/binding.go L96-L121
func Default(method, contentType string) Binding {
    if method == http.MethodGet {
        return Form  // GET 请求 → 只读 Query String + URL Form
    }

    switch contentType {
    case MIMEJSON:               return JSON
    case MIMEXML, MIMEXML2:     return XML
    case MIMEPROTOBUF:           return ProtoBuf
    case MIMEMSGPACK, MIMEMSGPACK2: return MsgPack
    case MIMEYAML, MIMEYAML2:   return YAML
    case MIMETOML:               return TOML
    case MIMEMultipartPOSTForm:  return FormMultipart
    case MIMEBSON:               return BSON
    default:                     return Form  // 默认 form-urlencoded
    }
}
```

**关键细节**：GET 请求无论 Content-Type 如何，一律返回 `Form`。`Form` 绑定器会同时解析 URL query 参数和 body form 数据（`req.Form`）。

---

## Context 层：Bind vs ShouldBind

这是最常被问到的区别，直接看源码：

### MustBindWith（Bind 族底层实现）

```go
// context.go L817-L834
func (c *Context) MustBindWith(obj any, b binding.Binding) error {
    err := c.ShouldBindWith(obj, b)
    if err != nil {
        var maxBytesErr *http.MaxBytesError

        switch {
        case errors.As(err, &maxBytesErr):
            // 请求体超过 MaxBytesReader 限制 → 413
            c.AbortWithError(http.StatusRequestEntityTooLarge, err).SetType(ErrorTypeBind)
        default:
            // 其他绑定错误 → 400
            c.AbortWithError(http.StatusBadRequest, err).SetType(ErrorTypeBind)
        }
        return err
    }
    return nil
}
```

### ShouldBindWith（ShouldBind 族底层实现）

```go
func (c *Context) ShouldBindWith(obj any, b binding.Binding) error {
    return b.Bind(c.Request, obj)  // 直接调用绑定器，不做任何错误处理
}
```

### 两族方法的本质区别

| 特性 | `Bind` 族（MustBindWith） | `ShouldBind` 族（ShouldBindWith） |
|------|--------------------------|----------------------------------|
| 绑定失败时 | 自动 `AbortWithError`（400/413）| 仅返回 error，不中止请求 |
| 响应头 | 立即写入状态码 | 不写入 |
| 适用场景 | 快速原型 / 简单场景 | 需要自定义错误响应（**推荐**）|

> **最佳实践**：生产代码推荐使用 `ShouldBind` 族，自己控制错误响应格式。

### BindUri 的特殊实现

```go
// context.go L806-L812
func (c *Context) BindUri(obj any) error {
    if err := c.ShouldBindUri(obj); err != nil {
        c.AbortWithError(http.StatusBadRequest, err).SetType(ErrorTypeBind)
        return err
    }
    return nil
}

// ShouldBindUri 构造 map 再调用 binding.Uri.BindUri
func (c *Context) ShouldBindUri(obj any) error {
    m := make(map[string][]string, len(c.Params))
    for _, v := range c.Params {
        m[v.Key] = []string{v.Value}
    }
    return binding.Uri.BindUri(m, obj)
}
```

---

## JSON 绑定器：两个全局开关

```go
// binding/json.go

// 开关1：将 JSON 数字解析为 Number 而非 float64
var EnableDecoderUseNumber = false

// 开关2：遇到 JSON 中存在但 struct 中不存在的字段时报错
var EnableDecoderDisallowUnknownFields = false

func decodeJSON(r io.Reader, obj any) error {
    decoder := json.API.NewDecoder(r)
    if EnableDecoderUseNumber {
        decoder.UseNumber()           // 数字保留精度，不转 float64
    }
    if EnableDecoderDisallowUnknownFields {
        decoder.DisallowUnknownFields()  // 严格模式：多余字段报错
    }
    if err := decoder.Decode(obj); err != nil {
        return err
    }
    return validate(obj)  // 解码成功后进行 struct 校验
}
```

**两个开关的使用时机**：

| 开关 | 默认 | 开启场景 |
|------|------|---------|
| `EnableDecoderUseNumber` | `false` | JSON 包含大整数（> 2^53），防止 float64 精度丢失 |
| `EnableDecoderDisallowUnknownFields` | `false` | 严格 API 校验，拒绝客户端传入未知字段 |

启用方式：
```go
func init() {
    binding.EnableDecoderUseNumber = true
    binding.EnableDecoderDisallowUnknownFields = true
}
```

`BindingBody.BindBody([]byte, obj)` 与 `Bind` 的区别：从 `[]byte` 而非 `req.Body` 读取，用于 `ShouldBindBodyWith` 场景（body 被缓存后可多次绑定）。

---

## Form 绑定族：三种变体

### formBinding（最通用）

```go
// binding/form.go
func (formBinding) Bind(req *http.Request, obj any) error {
    // 1. 解析 URL query + form body （req.Form = query + body）
    if err := req.ParseForm(); err != nil { return err }
    // 2. 尝试解析 multipart（如果有）
    if err := req.ParseMultipartForm(defaultMemory); err != nil &&
        !errors.Is(err, http.ErrNotMultipart) { return err }
    // 3. 反射映射到 struct
    if err := mapForm(obj, req.Form); err != nil { return err }
    return validate(obj)
}
```

`req.Form`：包含 **URL query 参数 + body form 参数**（合并）

### formPostBinding

```go
func (formPostBinding) Bind(req *http.Request, obj any) error {
    if err := req.ParseForm(); err != nil { return err }
    if err := mapForm(obj, req.PostForm); err != nil { return err }  // 只有 body
    return validate(obj)
}
```

`req.PostForm`：只包含 **body** 中的 form 参数（不含 URL query）

### formMultipartBinding（文件上传）

```go
func (formMultipartBinding) Bind(req *http.Request, obj any) error {
    if err := req.ParseMultipartForm(defaultMemory); err != nil { return err }
    // 使用专用的 multipartRequest 适配器处理文件字段
    if err := mappingByPtr(obj, (*multipartRequest)(req), "form"); err != nil { return err }
    return validate(obj)
}
```

`defaultMemory = 32 << 20`（32MB）：multipart 表单在内存中的最大缓冲大小，超出部分写临时文件。

### 三者数据来源对比

| 绑定器 | gin 方法 | 数据来源 |
|--------|---------|---------|
| `Form` | `c.Bind`（GET）/ `c.ShouldBind` | `req.Form`（query + body） |
| `FormPost` | `c.ShouldBindWith(obj, binding.FormPost)` | `req.PostForm`（仅 body）|
| `FormMultipart` | `c.Bind`（multipart Content-Type）| `req.MultipartForm` |

---

## form_mapping：反射映射引擎（核心）

这是 binding 系统最复杂的部分，负责将 `map[string][]string` 通过反射映射到任意 struct。

### 入口函数链

```
mapForm(ptr, form) 
    └── mapFormByTag(ptr, form, "form")
            ├── 如果 ptr 是 map → setFormMap（直接拷贝）
            └── 如果 ptr 是 struct → mappingByPtr(ptr, formSource(form), "form")
                    └── mapping(reflect.ValueOf(ptr), emptyField, setter, tag)
```

### mapping：递归反射映射

```go
func mapping(value reflect.Value, field reflect.StructField, setter setter, tag string) (bool, error) {
    // 1. tag="-" → 跳过此字段
    if field.Tag.Get(tag) == "-" { return false, nil }

    vKind := value.Kind()

    // 2. 指针类型：懒初始化
    if vKind == reflect.Ptr {
        var isNew bool
        vPtr := value
        if value.IsNil() {
            isNew = true
            vPtr = reflect.New(value.Type().Elem())  // new(T)
        }
        isSet, err := mapping(vPtr.Elem(), field, setter, tag)
        if isNew && isSet {
            value.Set(vPtr)  // 只有真正设了值才赋指针
        }
        return isSet, err
    }

    // 3. 非 struct 或非匿名内嵌 → 直接尝试赋值
    if vKind != reflect.Struct || !field.Anonymous {
        ok, err := tryToSetValue(value, field, setter, tag)
        if ok { return true, nil }
    }

    // 4. struct 类型 → 遍历所有字段递归
    if vKind == reflect.Struct {
        tValue := value.Type()
        for i := range value.NumField() {
            sf := tValue.Field(i)
            if sf.PkgPath != "" && !sf.Anonymous { continue }  // 跳过非导出字段
            mapping(value.Field(i), sf, setter, tag)
        }
    }
    return false, nil
}
```

**指针懒初始化**的设计意义：只有请求中真正带有该字段的值时，才分配指针内存，节省资源。

### tryToSetValue：解析 tag 选项

```go
// form_mapping.go L153-L188
func tryToSetValue(value reflect.Value, field reflect.StructField, setter setter, tag string) (bool, error) {
    tagValue = field.Tag.Get(tag)           // 例："username,default=guest"
    tagValue, opts := head(tagValue, ",")   // tagValue="username", opts="default=guest"

    if tagValue == "" {
        tagValue = field.Name               // 没有 tag → 使用字段名
    }

    // 解析 options
    for len(opts) > 0 {
        opt, opts = head(opts, ",")
        if k, v := head(opt, "="); k == "default" {
            setOpt.isDefaultExists = true
            setOpt.defaultValue = v         // default=guest
        } else if k, v = head(opt, "="); k == "parser" {
            setOpt.parser = v               // parser=encoding.TextUnmarshaler
        }
    }
    return setter.TrySet(value, field, tagValue, setOpt)
}
```

### setByForm：核心赋值函数

```go
func setByForm(value reflect.Value, field reflect.StructField, form map[string][]string, tagValue string, opt setOptions) (isSet bool, err error) {
    vs, ok := form[tagValue]
    if !ok && !opt.isDefaultExists {
        return false, nil  // 请求中无此参数且无默认值 → 跳过
    }

    switch value.Kind() {
    case reflect.Slice:
        // 切片：多值映射（?tag=a&tag=b → []string{"a","b"}）
        // 支持 collection_format: csv/ssv/tsv/pipes
    case reflect.Array:
        // 固定长度数组
    default:
        // 标量：取第一个值
        // 优先级：parser标签 > BindUnmarshaler接口 > setWithProperType
    }
}
```

### setWithProperType：类型转换全覆盖

```go
func setWithProperType(val string, value reflect.Value, field reflect.StructField, opt setOptions) error {
    switch value.Kind() {
    case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
        return setIntField(val, bitSize, value)    // strconv.ParseInt
    case reflect.Int64:
        if _, ok := value.Interface().(time.Duration); ok {
            return setTimeDuration(val, value)      // time.ParseDuration
        }
        return setIntField(val, 64, value)
    case reflect.Uint...:   return setUintField(...)
    case reflect.Bool:      return setBoolField(...)   // strconv.ParseBool
    case reflect.Float32/64: return setFloatField(...)
    case reflect.String:    value.SetString(val)
    case reflect.Struct:
        if _, ok := value.Interface().(time.Time); ok {
            return setTimeField(val, field, value)  // time.ParseInLocation
        }
        return json.API.Unmarshal([]byte(val), ...)  // 兜底：JSON 反序列化
    case reflect.Map:
        return json.API.Unmarshal([]byte(val), ...)  // JSON 反序列化
    }
}
```

**`time.Time` 的时间格式控制**（通过额外 tag）：

```go
// setTimeField 源码
timeFormat := structField.Tag.Get("time_format")
if timeFormat == "" {
    timeFormat = time.RFC3339  // 默认 ISO8601
}

// 支持 Unix 时间戳
switch strings.ToLower(timeFormat) {
case "unix":      t = time.Unix(tv, 0)
case "unixmilli": t = time.UnixMilli(tv)
case "unixmicro": t = time.UnixMicro(tv)
case "unixnano":  t = time.Unix(0, tv)
}

// 时区控制
if isUTC, _ := strconv.ParseBool(field.Tag.Get("time_utc")); isUTC {
    l = time.UTC
}
if locTag := field.Tag.Get("time_location"); locTag != "" {
    l, _ = time.LoadLocation(locTag)  // 指定时区
}
t, _ = time.ParseInLocation(timeFormat, val, l)
```

### 自定义类型解析：两种方式

**方式1：实现 `BindUnmarshaler` 接口**（gin 专用）

```go
type BindUnmarshaler interface {
    UnmarshalParam(param string) error
}

// 示例：自定义 CSV 列表类型
type CSVList []string

func (c *CSVList) UnmarshalParam(param string) error {
    *c = strings.Split(param, ",")
    return nil
}
```

**方式2：使用 `parser` tag + `encoding.TextUnmarshaler`**（标准库接口）

```go
type MyIP net.IP

func (ip *MyIP) UnmarshalText(text []byte) error {
    parsed := net.ParseIP(string(text))
    // ...
    return nil
}

type Req struct {
    IP MyIP `form:"ip,parser=encoding.TextUnmarshaler"`
}
```

**优先级**：`parser tag` > `BindUnmarshaler` > `setWithProperType`

---

## Query 绑定

```go
// binding/query.go
func (queryBinding) Bind(req *http.Request, obj any) error {
    values := req.URL.Query()       // 只读 URL 查询参数
    if err := mapForm(obj, values); err != nil { return err }
    return validate(obj)
}
```

**与 Form 的区别**：`queryBinding` 只读 `req.URL.Query()`（纯 URL 参数），`formBinding` 读 `req.Form`（URL + body 合并）。

使用：`c.ShouldBindQuery(&req)` → 结构体 tag 用 `form:"xxx"`

---

## URI 绑定

```go
// binding/uri.go
func (uriBinding) BindUri(m map[string][]string, obj any) error {
    if err := mapURI(obj, m); err != nil { return err }
    return validate(obj)
}

// form_mapping.go L32-L34
func mapURI(ptr any, m map[string][]string) error {
    return mapFormByTag(ptr, m, "uri")  // 使用 "uri" tag
}
```

URI 绑定与 form 绑定共用同一套反射引擎，唯一区别是 tag 名为 `"uri"` 而非 `"form"`。

Context 层构造 map：
```go
m := make(map[string][]string, len(c.Params))
for _, v := range c.Params {
    m[v.Key] = []string{v.Value}  // 路由参数包装为 []string
}
```

---

## Header 绑定

```go
// binding/header.go
func (headerBinding) Bind(req *http.Request, obj any) error {
    if err := mapHeader(obj, req.Header); err != nil { return err }
    return validate(obj)
}

func mapHeader(ptr any, h map[string][]string) error {
    return mappingByPtr(ptr, headerSource(h), "header")  // tag 名为 "header"
}

type headerSource map[string][]string

func (hs headerSource) TrySet(value reflect.Value, field reflect.StructField, tagValue string, opt setOptions) (bool, error) {
    // 自动规范化 Header Key：Content-Type → Content-Type
    return setByForm(value, field, hs, textproto.CanonicalMIMEHeaderKey(tagValue), opt)
}
```

**`textproto.CanonicalMIMEHeaderKey`** 自动将 header tag 转为标准格式（首字母大写），所以 `header:"content-type"` 和 `header:"Content-Type"` 效果相同。

---

## defaultValidator：懒加载校验引擎

```go
// binding/default_validator.go
type defaultValidator struct {
    once     sync.Once           // 确保只初始化一次
    validate *validator.Validate // go-playground/validator v10
}

var Validator StructValidator = &defaultValidator{}

func (v *defaultValidator) lazyinit() {
    v.once.Do(func() {
        v.validate = validator.New()
        v.validate.SetTagName("binding")  // 校验规则写在 binding tag 中
    })
}
```

**`sync.Once` 的作用**：`validator.New()` 有一定初始化开销，使用懒加载在第一次实际校验时才初始化，避免不使用校验时浪费资源。

**`SetTagName("binding")`**：将校验 tag 名设置为 `binding`，所以：

```go
type User struct {
    Name string `form:"name" binding:"required,min=2"`
    Age  int    `form:"age"  binding:"gte=0,lte=130"`
}
```

`binding:"required,min=2"` 就是 go-playground/validator 的规则。

### ValidateStruct：支持 slice/array 递归校验

```go
func (v *defaultValidator) ValidateStruct(obj any) error {
    value := reflect.ValueOf(obj)
    switch value.Kind() {
    case reflect.Ptr:
        return v.ValidateStruct(value.Elem().Interface())  // 解引用
    case reflect.Struct:
        return v.validateStruct(obj)
    case reflect.Slice, reflect.Array:
        // 逐个元素校验，收集所有错误
        validateRet := make(SliceValidationError, 0)
        for i := range value.Len() {
            if err := v.ValidateStruct(value.Index(i).Interface()); err != nil {
                validateRet = append(validateRet, err)
            }
        }
        if len(validateRet) > 0 { return validateRet }
    }
    return nil
}
```

### 替换默认校验器

```go
// 使用自定义校验器
binding.Validator = myCustomValidator{}

// 获取底层 validator 实例注册自定义规则
if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
    v.RegisterValidation("phone", validatePhone)
}
```

---

## Tag 系统完整参考

### 不同来源的 tag 名

| 数据来源 | tag 名 | 示例 |
|---------|--------|-----|
| URL Query / Form body | `form` | `form:"name"` |
| URI 路由参数 | `uri` | `uri:"id"` |
| HTTP Header | `header` | `header:"Authorization"` |
| JSON body | `json` | `json:"name"` |
| XML body | `xml` | `xml:"name"` |
| 校验规则 | `binding` | `binding:"required"` |

### form tag 选项

```go
type Example struct {
    // 基本映射
    Name string `form:"name"`

    // 默认值（请求中不存在或为空时使用）
    Page int `form:"page,default=1"`

    // 自定义解析器
    IP net.IP `form:"ip,parser=encoding.TextUnmarshaler"`

    // 忽略此字段
    Internal string `form:"-"`

    // 字段名缺省时使用结构体字段名
    Username string `form:""`  // 等价于 form:"Username"
}
```

### 时间相关 tag（与 form/uri 配合）

```go
type TimeParams struct {
    // RFC3339 格式（默认）: "2024-01-15T10:30:00Z"
    CreatedAt time.Time `form:"created_at"`

    // Unix 时间戳（秒）: "1705312200"
    UpdatedAt time.Time `form:"updated_at" time_format:"unix"`

    // 毫秒时间戳
    DeletedAt time.Time `form:"deleted_at" time_format:"unixmilli"`

    // 自定义格式 + UTC 时区
    BirthDate time.Time `form:"birth" time_format:"2006-01-02" time_utc:"1"`

    // 自定义格式 + 指定时区
    EventTime time.Time `form:"event" time_format:"2006-01-02 15:04:05" time_location:"America/New_York"`
}
```

### 切片/数组的 collection_format

```go
type ListParams struct {
    // multi（默认）: ?ids=1&ids=2&ids=3
    IDs []int `form:"ids"`

    // csv: ?tags=a,b,c
    Tags []string `form:"tags" collection_format:"csv"`

    // ssv: ?flags=a b c
    Flags []string `form:"flags" collection_format:"ssv"`

    // pipes: ?codes=a|b|c
    Codes []string `form:"codes" collection_format:"pipes"`
}
```

---

## 完整使用示例

### 场景1：JSON 请求体 + 校验

```go
type CreateUserReq struct {
    Name  string `json:"name"  binding:"required,min=2,max=50"`
    Email string `json:"email" binding:"required,email"`
    Age   int    `json:"age"   binding:"gte=0,lte=150"`
}

r.POST("/users", func(c *gin.Context) {
    var req CreateUserReq
    if err := c.ShouldBindJSON(&req); err != nil {
        c.JSON(400, gin.H{"error": err.Error()})
        return
    }
    c.JSON(201, req)
})
```

### 场景2：多种来源组合绑定

```go
type GetArticleReq struct {
    // URI 路由参数
    ID int `uri:"id" binding:"required,gt=0"`
}

type GetArticleQuery struct {
    // Query 参数
    Format   string `form:"format" binding:"oneof=json xml"`
    Page     int    `form:"page,default=1" binding:"gte=1"`
    PageSize int    `form:"page_size,default=20" binding:"gte=1,lte=100"`
}

r.GET("/articles/:id", func(c *gin.Context) {
    var uriReq GetArticleReq
    if err := c.ShouldBindUri(&uriReq); err != nil {
        c.JSON(400, gin.H{"error": err.Error()})
        return
    }

    var query GetArticleQuery
    if err := c.ShouldBindQuery(&query); err != nil {
        c.JSON(400, gin.H{"error": err.Error()})
        return
    }
    // ...
})
```

### 场景3：ShouldBindBodyWith（body 多次绑定）

```go
// body 只能读一次，ShouldBindBodyWith 会缓存 body bytes
r.POST("/webhook", func(c *gin.Context) {
    // 第一次绑定（读取并缓存 body）
    var event WebhookEvent
    if err := c.ShouldBindBodyWith(&event, binding.JSON); err != nil {
        c.JSON(400, gin.H{"error": err.Error()})
        return
    }

    // 第二次绑定同一 body（从缓存读取）
    var rawMap map[string]any
    c.ShouldBindBodyWith(&rawMap, binding.JSON)  // 不会重新读 body
})
```

### 场景4：自定义业务校验规则

```go
func init() {
    if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
        // 注册自定义校验：手机号格式
        v.RegisterValidation("phone", func(fl validator.FieldLevel) bool {
            phone := fl.Field().String()
            matched, _ := regexp.MatchString(`^1[3-9]\d{9}$`, phone)
            return matched
        })
    }
}

type RegisterReq struct {
    Phone    string `json:"phone" binding:"required,phone"`
    Password string `json:"password" binding:"required,min=8"`
}
```

---

## 总结：绑定流程全景图

```
c.ShouldBindJSON(&req)
        ↓
c.ShouldBindWith(req, binding.JSON)
        ↓
jsonBinding.Bind(r, obj)
        ↓
decodeJSON(r.Body, obj)
    ├── json.NewDecoder(body)
    ├── UseNumber?  DisallowUnknownFields?
    ├── decoder.Decode(obj)  ← 标准 JSON 解码
    └── validate(obj)
            ↓
        defaultValidator.ValidateStruct(obj)
            ↓
        v.once.Do(lazyinit)  ← 懒加载 validator
            ↓
        validator.Validate.Struct(obj)  ← go-playground/validator
            ↓
        读取 binding:"required,min=2" 等规则逐字段校验


c.ShouldBindQuery(&req)
        ↓
queryBinding.Bind(r, obj)
        ↓
mapForm(obj, r.URL.Query())
        ↓
mapFormByTag(obj, map, "form")
        ↓
mappingByPtr → mapping（递归遍历 struct 字段）
        ↓
tryToSetValue → 解析 tag + 选项
        ↓
setter.TrySet → setByForm
        ↓
setWithProperType → strconv.ParseInt / ParseBool / time.Parse … 
        ↓
validate(obj)
```
