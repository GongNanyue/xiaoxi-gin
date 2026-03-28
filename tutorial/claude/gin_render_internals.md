# Gin 数据渲染（render）内部源码深度解析

> 源码版本：gin-gonic/gin（本地项目）
> 涉及文件：`render/render.go`、`render/json.go`、`render/html.go`、`render/text.go`、`render/xml.go`、`render/yaml.go`、`render/redirect.go`、`render/data.go`、`render/reader.go`、`context.go`

---

## 目录

1. [整体架构：接口驱动设计](#整体架构接口驱动设计)
2. [Render 接口：核心契约](#render-接口核心契约)
3. [Context.Render()：统一渲染入口](#contextrender统一渲染入口)
4. [JSON 渲染族（5种变体）](#json-渲染族5种变体)
5. [HTML 模板渲染：生产 vs 调试模式](#html-模板渲染生产-vs-调试模式)
6. [文本与字节渲染](#文本与字节渲染)
7. [XML / YAML / TOML](#xml--yaml--toml)
8. [重定向渲染](#重定向渲染)
9. [流式渲染：Reader](#流式渲染reader)
10. [writeContentType：只写一次的保护机制](#writecontenttype只写一次的保护机制)
11. [渲染器对比速查表](#渲染器对比速查表)
12. [自定义 Renderer 实现](#自定义-renderer-实现)

---

## 整体架构：接口驱动设计

Gin 的 render 系统是一个典型的**策略模式（Strategy Pattern）**实现：

```
c.JSON(200, obj)
     ↓ 构造 render.JSON{Data: obj}
c.Render(200, render.JSON{...})
     ↓ 调用接口方法
render.JSON.Render(http.ResponseWriter)
     ↓
WriteContentType + Marshal + Write
```

所有渲染器都实现同一个 `Render` 接口，`Context.Render()` 是唯一的统一入口。

---

## Render 接口：核心契约

### 源码（`render/render.go`）

```go
// Render interface is to be implemented by JSON, XML, HTML, YAML and so on.
type Render interface {
    Render(http.ResponseWriter) error
    WriteContentType(w http.ResponseWriter)
}
```

接口只有两个方法：

| 方法 | 职责 |
|------|------|
| `Render(w)` | 写入 Content-Type 头 + 序列化数据 + 写入响应体 |
| `WriteContentType(w)` | **仅**写入 Content-Type 头（不写 body） |

**为什么要分离 `WriteContentType`？**

当 HTTP 状态码不允许响应体时（如 204 No Content、304 Not Modified），`Context.Render()` 只调用 `WriteContentType` 而不调用 `Render`，避免写入不应该存在的 body。

```go
// render/render.go L37-L42
// 全局工具函数：Content-Type 只写一次
func writeContentType(w http.ResponseWriter, value []string) {
    header := w.Header()
    if val := header["Content-Type"]; len(val) == 0 {
        header["Content-Type"] = value  // 已存在则不覆盖
    }
}
```

**编译期接口检查**（`render.go` L17-L35）：

```go
var (
    _ Render     = (*JSON)(nil)
    _ Render     = (*IndentedJSON)(nil)
    _ Render     = (*SecureJSON)(nil)
    // ... 所有渲染器均在此验证
)
```

这些空白赋值语句在编译期强制验证每个渲染器都实现了 `Render` 接口，若未实现则编译失败。

---

## Context.Render()：统一渲染入口

### 源码（`context.go` L1158-L1173）

```go
func (c *Context) Render(code int, r render.Render) {
    c.Status(code)  // ① 设置 HTTP 状态码

    if !bodyAllowedForStatus(code) {  // ② 204/304 等不允许有 body
        r.WriteContentType(c.Writer)   //    只写 Content-Type
        c.Writer.WriteHeaderNow()      //    立即刷新响应头
        return
    }

    if err := r.Render(c.Writer); err != nil {  // ③ 调用具体渲染器
        _ = c.Error(err)   // 错误记录到 c.Errors
        c.Abort()          // 终止 handler 链
    }
}
```

**三个关键步骤：**

1. `c.Status(code)`：设置状态码（写入内部 buffer，尚未发送）
2. 状态码检查：204/304 只写头不写体
3. 调用 `r.Render(w)`：由具体渲染器完成序列化和写入

> ⚠️ **注意**：`Redirect` 是个特例，调用时传入 `code = -1`：
> ```go
> c.Render(-1, render.Redirect{Code: 301, ...})
> ```
> `-1` 不会触发 `bodyAllowedForStatus` 判断，重定向状态码由 `http.Redirect` 内部设置。

---

## JSON 渲染族（5种变体）

Gin 提供了 5 种 JSON 渲染器，对应不同场景：

### 1. JSON（标准）

```go
// render/json.go L57-L76
func (r JSON) Render(w http.ResponseWriter) error {
    return WriteJSON(w, r.Data)
}

func WriteJSON(w http.ResponseWriter, obj any) error {
    writeContentType(w, jsonContentType)        // Content-Type: application/json; charset=utf-8
    jsonBytes, err := json.API.Marshal(obj)     // 调用可替换 JSON 库
    if err != nil {
        return err
    }
    _, err = w.Write(jsonBytes)
    return err
}
```

使用：`c.JSON(200, gin.H{"msg": "ok"})`

---

### 2. IndentedJSON（格式化 JSON）

```go
func (r IndentedJSON) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    jsonBytes, err := json.API.MarshalIndent(r.Data, "", "    ")  // 四空格缩进
    if err != nil { return err }
    _, err = w.Write(jsonBytes)
    return err
}
```

使用：`c.IndentedJSON(200, obj)`

> 🔴 **性能警告**：IndentedJSON 比普通 JSON 消耗更多 CPU 和带宽，仅建议开发调试使用。

---

### 3. SecureJSON（防 JSON 劫持）

```go
func (r SecureJSON) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    jsonBytes, _ := json.API.Marshal(r.Data)

    // 只有当响应是 JSON 数组时才加前缀
    if bytes.HasPrefix(jsonBytes, []byte("[")) &&
        bytes.HasSuffix(jsonBytes, []byte("]")) {
        w.Write([]byte(r.Prefix))  // 默认前缀："while(1),"
    }
    _, err = w.Write(jsonBytes)
    return err
}
```

**设计原因**：老式浏览器存在 JSON 劫持漏洞（通过 `<script>` 跨域读取 JSON 数组），在数组前加 `while(1),` 使非正规请求陷入死循环。

Engine 中默认前缀配置：
```go
// gin.go
e.secureJSONPrefix = "while(1),"
```

使用：`c.SecureJSON(200, []string{"a", "b"})`
输出体：`while(1),["a","b"]`

---

### 4. JSONP（跨域回调）

```go
func (r JsonpJSON) Render(w http.ResponseWriter) (err error) {
    r.WriteContentType(w)
    ret, _ := json.API.Marshal(r.Data)

    if r.Callback == "" {
        _, err = w.Write(ret)  // 无回调退化为普通 JSON
        return
    }

    callback := template.JSEscapeString(r.Callback)  // XSS 防护
    w.Write([]byte(callback))
    w.Write([]byte("("))
    w.Write(ret)
    w.Write([]byte(");"))
    return nil
}
```

Context 层自动从查询参数读取回调名：
```go
func (c *Context) JSONP(code int, obj any) {
    callback := c.DefaultQuery("callback", "")
    if callback == "" {
        c.Render(code, render.JSON{Data: obj})  // 无 callback 参数时降级为普通 JSON
        return
    }
    c.Render(code, render.JsonpJSON{Callback: callback, Data: obj})
}
```

请求 `GET /api?callback=myFunc`，输出体：`myFunc({"key":"val"});`

---

### 5. AsciiJSON（非 ASCII 转义）

```go
func (r AsciiJSON) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    ret, _ := json.API.Marshal(r.Data)

    var buffer bytes.Buffer
    escapeBuf := make([]byte, 0, 6)  // 预分配 \uXXXX 格式的 buffer

    for _, r := range string(ret) {
        if r > unicode.MaxASCII {  // 非 ASCII 字符
            escapeBuf = fmt.Appendf(escapeBuf[:0], "\\u%04x", r)
            buffer.Write(escapeBuf)
        } else {
            buffer.WriteByte(byte(r))
        }
    }
    _, err = w.Write(buffer.Bytes())
    return err
}
```

**场景**：接收方不能处理 UTF-8 编码时（某些老系统），将中文等非 ASCII 字符转为 `\uXXXX`。

输入：`gin.H{"name": "张三"}` → 输出：`{"name":"\u5f20\u4e09"}`

---

### 6. PureJSON（禁用 HTML 转义）

```go
func (r PureJSON) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    encoder := json.API.NewEncoder(w)
    encoder.SetEscapeHTML(false)  // 关键：禁用 HTML 转义
    return encoder.Encode(r.Data)
}
```

标准 `JSON` 会将 `<`、`>`、`&` 等 HTML 字符转义为 `\u003c` 等形式（防 XSS），`PureJSON` 关闭这个行为，原样输出 HTML 字符。

| 渲染器 | `<script>` | 适用场景 |
|-------|-----------|---------|
| `JSON` | `\u003cscript\u003e` | 通用（默认推荐）|
| `PureJSON` | `<script>` | 需要原始 HTML 内容时 |

---

## HTML 模板渲染：生产 vs 调试模式

HTML 渲染有两层接口设计：

```go
// render/html.go
type HTMLRender interface {
    Instance(name string, data any) Render  // 返回带数据的 HTML Render 实例
}
```

### HTMLProduction（生产模式）

```go
type HTMLProduction struct {
    Template *template.Template
    Delims   Delims
}

func (r HTMLProduction) Instance(name string, data any) Render {
    return HTML{
        Template: r.Template,  // 复用同一个已解析的模板对象
        Name:     name,
        Data:     data,
    }
}
```

**特点**：模板在启动时解析一次，之后每次请求复用，**性能高**。

### HTMLDebug（调试模式）

```go
type HTMLDebug struct {
    Files      []string
    Glob       string
    FileSystem http.FileSystem
    Patterns   []string
    Delims     Delims
    FuncMap    template.FuncMap
}

func (r HTMLDebug) Instance(name string, data any) Render {
    return HTML{
        Template: r.loadTemplate(),  // 每次请求重新从磁盘加载模板
        Name:     name,
        Data:     data,
    }
}

func (r HTMLDebug) loadTemplate() *template.Template {
    if len(r.Files) > 0 {
        return template.Must(...ParseFiles(r.Files...))
    }
    if r.Glob != "" {
        return template.Must(...ParseGlob(r.Glob))
    }
    if r.FileSystem != nil && len(r.Patterns) > 0 {
        return template.Must(...ParseFS(r.FileSystem, r.Patterns...))
    }
    panic("未配置 Files、Glob 或 FileSystem+Patterns")
}
```

**特点**：每次请求重加载模板文件，无需重启即可看到模板修改。

### HTML 实际渲染

```go
// render/html.go L88-L101
func (r HTML) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)

    if r.Name == "" {
        return r.Template.Execute(w, r.Data)          // 执行唯一模板
    }
    return r.Template.ExecuteTemplate(w, r.Name, r.Data)  // 按名称执行指定模板
}
```

Context 层调用：

```go
func (c *Context) HTML(code int, name string, obj any) {
    instance := c.engine.HTMLRender.Instance(name, obj)  // 通过 HTMLRender 接口获取实例
    c.Render(code, instance)
}
```

**gin.Default() vs gin.New()** 设置 HTMLRender：

```go
// loadHTMLGlob 内部
r.HTMLRender = render.HTMLProduction{Template: templ}  // 生产/Debug模式由 gin.IsDebugging() 决定
```

---

## 文本与字节渲染

### String（格式化文本）

```go
// render/text.go
type String struct {
    Format string
    Data   []any
}

func WriteString(w http.ResponseWriter, format string, data []any) error {
    writeContentType(w, plainContentType)  // text/plain; charset=utf-8
    if len(data) > 0 {
        _, err = fmt.Fprintf(w, format, data...)  // 类似 Printf 格式化
        return err
    }
    _, err = w.Write(bytesconv.StringToBytes(format))  // 无参数直接写字符串
    return err
}
```

`bytesconv.StringToBytes` 是零拷贝字符串转 `[]byte`（通过 `unsafe`），避免内存分配。

使用：
```go
c.String(200, "Hello, %s! You are %d years old.", "Alice", 30)
// 或
c.String(200, "plain text")
```

---

### Data（原始字节）

```go
// render/data.go
type Data struct {
    ContentType string
    Data        []byte
}

func (r Data) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    if len(r.Data) > 0 {
        w.Header().Set("Content-Length", strconv.Itoa(len(r.Data)))  // 自动设置 Content-Length
    }
    _, err = w.Write(r.Data)
    return err
}
```

使用：
```go
c.Data(200, "image/png", pngBytes)
c.Data(200, "application/pdf", pdfBytes)
```

---

## XML / YAML / TOML

这三种渲染器结构相同，均是序列化后写入：

```go
// XML
func (r XML) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)   // application/xml; charset=utf-8
    return xml.NewEncoder(w).Encode(r.Data)  // 标准库 encoding/xml
}

// YAML
func (r YAML) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)   // application/yaml; charset=utf-8
    bytes, err := yaml.Marshal(r.Data)  // github.com/goccy/go-yaml
    // ...
    _, err = w.Write(bytes)
    return err
}

// TOML 类似 YAML，使用 github.com/pelletier/go-toml/v2
```

---

## 重定向渲染

```go
// render/redirect.go
type Redirect struct {
    Code     int
    Request  *http.Request
    Location string
}

func (r Redirect) Render(w http.ResponseWriter) error {
    // 严格验证状态码范围：301-308 或 201
    if (r.Code < http.StatusMultipleChoices || r.Code > http.StatusPermanentRedirect) &&
        r.Code != http.StatusCreated {
        panic(fmt.Sprintf("Cannot redirect with status code %d", r.Code))
    }
    http.Redirect(w, r.Request, r.Location, r.Code)
    return nil
}

// 重定向不需要 Content-Type
func (r Redirect) WriteContentType(http.ResponseWriter) {}
```

Context 层：

```go
func (c *Context) Redirect(code int, location string) {
    c.Render(-1, render.Redirect{  // 注意：code 传 -1！
        Code:     code,
        Location: location,
        Request:  c.Request,
    })
}
```

**为什么传 `-1`**？`Context.Render` 中 `c.Status(-1)` 是无效调用（不会设置状态码），避免 gin 自己设置状态码与 `http.Redirect` 内部设置冲突。

---

## 流式渲染：Reader

```go
// render/reader.go
type Reader struct {
    ContentType   string
    ContentLength int64
    Reader        io.Reader
    Headers       map[string]string  // 自定义额外响应头
}

func (r Reader) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    if r.ContentLength >= 0 {
        r.Headers["Content-Length"] = strconv.FormatInt(r.ContentLength, 10)
    }
    r.writeHeaders(w)           // 写入所有自定义头
    _, err = io.Copy(w, r.Reader)  // 流式拷贝，不全量读入内存
    return err
}
```

**适用场景**：大文件下载、视频流、实时生成的内容，避免全量读入内存。

使用：
```go
func (c *Context) DataFromReader(code int, contentLength int64,
    contentType string, reader io.Reader, extraHeaders map[string]string) {
    c.Render(code, render.Reader{
        Headers:       extraHeaders,
        ContentType:   contentType,
        ContentLength: contentLength,
        Reader:        reader,
    })
}
```

---

## writeContentType：只写一次的保护机制

所有渲染器都通过全局函数 `writeContentType` 设置 Content-Type：

```go
func writeContentType(w http.ResponseWriter, value []string) {
    header := w.Header()
    if val := header["Content-Type"]; len(val) == 0 {
        header["Content-Type"] = value  // 已存在则跳过（不覆盖）
    }
}
```

**为什么这样设计？**

1. **防止重复写入**：在某些情况下，中间件可能已设置 Content-Type，渲染器不应覆盖它
2. **自定义 Content-Type**：可在调用渲染方法前手动设置，渲染器会跳过自动设置

```go
// 示例：手动设置 Content-Type，JSON 渲染器不会覆盖
c.Header("Content-Type", "application/json; charset=gbk")
c.JSON(200, obj)  // writeContentType 检测到已有值，跳过
```

---

## 渲染器对比速查表

| 渲染器 | 调用方法 | Content-Type | 使用场景 |
|--------|---------|--------------|---------|
| `JSON` | `c.JSON` | `application/json; charset=utf-8` | 标准 API 响应 |
| `IndentedJSON` | `c.IndentedJSON` | `application/json; charset=utf-8` | 开发调试可读输出 |
| `SecureJSON` | `c.SecureJSON` | `application/json; charset=utf-8` | 防 JSON 劫持（老浏览器） |
| `JsonpJSON` | `c.JSONP` | `application/javascript; charset=utf-8` | 跨域 JSONP 请求 |
| `AsciiJSON` | `c.AsciiJSON` | `application/json` | 非 ASCII 环境 |
| `PureJSON` | `c.PureJSON` | `application/json; charset=utf-8` | 需要原始 HTML 字符 |
| `HTML` | `c.HTML` | `text/html; charset=utf-8` | 服务端模板渲染 |
| `String` | `c.String` | `text/plain; charset=utf-8` | 纯文本 / 格式化输出 |
| `Data` | `c.Data` | 自定义 | 原始二进制（图片/PDF） |
| `Reader` | `c.DataFromReader` | 自定义 | 大文件流式传输 |
| `XML` | `c.XML` | `application/xml; charset=utf-8` | XML API 响应 |
| `YAML` | `c.YAML` | `application/yaml; charset=utf-8` | YAML 配置/数据 |
| `TOML` | `c.TOML` | `application/toml` | TOML 配置 |
| `ProtoBuf` | `c.ProtoBuf` | `application/x-protobuf` | gRPC/Protobuf 场景 |
| `Redirect` | `c.Redirect` | （无）| HTTP 重定向 |

---

## 自定义 Renderer 实现

实现 `Render` 接口即可接入 gin 的渲染体系：

```go
// 示例：MessagePack 渲染器
type MsgPack struct {
    Data any
}

var msgpackContentType = []string{"application/msgpack"}

func (r MsgPack) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)
    enc := msgpack.NewEncoder(w)
    return enc.Encode(r.Data)
}

func (r MsgPack) WriteContentType(w http.ResponseWriter) {
    writeContentType(w, msgpackContentType)
}

// 注册快捷方法（可选）
func MsgPackResponse(c *gin.Context, code int, obj any) {
    c.Render(code, MsgPack{Data: obj})
}
```

---

## 总结：渲染流程全景图

```
用户代码调用 c.JSON / c.XML / c.HTML 等
         ↓
    构造对应 Render 结构体（携带 Data）
         ↓
    c.Render(code, r)        ← 统一入口
    ├── c.Status(code)       ← 写状态码
    ├── 检查 bodyAllowed?
    │     NO  → WriteContentType + WriteHeaderNow
    │    YES  → r.Render(w)
    │           ├── writeContentType(w, [...])   ← 设置 Content-Type（只写一次）
    │           ├── 序列化数据（Marshal / Execute / io.Copy）
    │           └── w.Write(bytes) 或 io.Copy(w, reader)
    └── 错误 → c.Error(err) + c.Abort()
```
