# 第 14 章：`binding` 输入系统，请求数据怎么进结构体

## 本章目标

这一章开始读 Gin 的输入系统。  
当你在业务代码里写：

```go
var req LoginReq
if err := c.ShouldBindJSON(&req); err != nil { ... }
```

背后真正工作的就是 [`binding/`](../../binding) 这一整包。

## 先抓总入口：`binding/binding.go`

这个文件先给 Gin 定义了几类“绑定器接口”：

- `Binding`
- `BindingBody`
- `BindingUri`

这说明 Gin 不是把 JSON、表单、URI 写成三套完全不相干的逻辑，  
而是先用接口把它们抽象成统一能力。

## `Context` 侧的入口有哪些

在 [`context.go`](../../context.go) 里，你会看到两大类 API：

### `Bind*`

例如：

- `Bind()`
- `BindJSON()`
- `BindQuery()`

它们出错时会自动中断请求并写 400 或 413。

### `ShouldBind*`

例如：

- `ShouldBind()`
- `ShouldBindJSON()`
- `ShouldBindQuery()`

它们只返回错误，不帮你自动终止请求。

很多人第一次学 Gin 时，只记住了名字差别，没有真正理解行为差别。  
而对源码阅读者来说，这一差别正是设计重点。

## `Bind` 和 `ShouldBind` 的核心区别

本质上：

- `Bind*` -> `MustBindWith`
- `ShouldBind*` -> `ShouldBindWith`

区别不在“是否能绑定成功”，而在于：

**绑定失败时，是框架自动帮你处理，还是你自己决定怎么处理。**

这属于一种框架 API 风格分层：

- 想偷懒，用 `Bind`
- 想更精细控制，用 `ShouldBind`

## `binding.Default()` 说明了 Gin 怎么选择 binder

在 [`binding/binding.go`](../../binding/binding.go) 里，`Default(method, contentType)` 负责根据：

- HTTP 方法
- Content-Type

选择应该使用哪个 binder。

典型规则是：

- `GET` 默认走 `Form`
- `application/json` 走 `JSON`
- `application/xml` 走 `XML`
- `multipart/form-data` 走 `FormMultipart`

这说明 Gin 的“自动绑定”并不是魔法，而是明确的规则选择。

## JSON、XML、YAML binder 的结构都很像

你看：

- [`binding/json.go`](../../binding/json.go)
- [`binding/xml.go`](../../binding/xml.go)
- [`binding/yaml.go`](../../binding/yaml.go)
- [`binding/toml.go`](../../binding/toml.go)

它们的共同套路都差不多：

1. 从请求 body 读数据
2. 用对应 decoder 解码到对象
3. 调 `validate(obj)`

也就是说，复杂度并不在“协议解码”本身，而在“绑定完成后如何统一进入校验和框架流程”。

## Query、Form、Header、URI binder 为什么更值得看

因为它们不是简单 body decode，而是要把：

- URL query
- 表单键值
- Header map
- 路径参数

这些散装文本数据映射到结构体字段。

这一步就会引入：

- tag 解析
- 反射
- 默认值
- 时间格式
- 切片处理

所以真正难的是它们，尤其是表单绑定。

## `ShouldBindBodyWith()` 解决了什么问题

普通 body 绑定有个经典限制：

- `Request.Body` 一旦读掉，再读就 EOF 了

Gin 提供了 `ShouldBindBodyWith()`，会先把 body 缓存在 `Context` 里，再复用这份缓存做多次绑定。

它解决的是：

**有些场景下你想尝试按不同结构或不同格式解释同一份 body。**

代价则是：

- 多了一次 body 缓存
- 会有额外内存和拷贝成本

所以它不是“总是更高级”，而是“特定场景下更方便”。

## `binding` 包和 `Context` 的关系怎么理解

你可以这么记：

- `Context` 提供对外 API
- `binding` 提供具体绑定实现

例如：

```text
Context.ShouldBindJSON()
  -> Context.ShouldBindWith(obj, binding.JSON)
  -> jsonBinding.Bind(...)
```

这种分层带来的好处是：

- `Context` 负责统一用户体验
- `binding` 负责协议和映射细节

职责清晰，扩展也更容易。

## 自定义校验和自定义 binder 的入口在哪里

这也是读源码时很值得注意的一点。

Gin 默认提供：

- 一套默认 binder
- 一个默认 validator

但它并没有把扩展口封死。

例如：

- `binding.Validator` 可以替换
- `Context.ShouldBindWith()` 可以传自定义 binder

所以 Gin 的绑定系统不是封闭黑箱，而是有意留了可扩展接口。

## 读这一章时最推荐配合的文件

建议一起看：

- [`binding/binding.go`](../../binding/binding.go)
- [`binding/json.go`](../../binding/json.go)
- [`binding/form.go`](../../binding/form.go)
- [`binding/query.go`](../../binding/query.go)
- [`binding/header.go`](../../binding/header.go)
- [`binding/uri.go`](../../binding/uri.go)
- [`binding/binding_test.go`](../../binding/binding_test.go)

先看通用抽象，再看具体 binder，再去用测试确认行为。

## 本章小结

这一章最关键的理解是：

1. Gin 把不同输入来源统一抽象成 binder。
2. `Bind*` 和 `ShouldBind*` 的差别在错误处理策略，不在绑定能力。
3. 协议解码只是表层，真正复杂的是文本键值到结构体字段的映射。

下一章我们就专门进入这块最难的核心：`form_mapping.go`。

## 把关键源码直接贴出来

这一章建议你先对着下面这几段源码看：

```go
func (c *Context) ShouldBind(obj any) error {
    b := binding.Default(c.Request.Method, c.ContentType())
    return c.ShouldBindWith(obj, b)
}

func (c *Context) MustBindWith(obj any, b binding.Binding) error {
    err := c.ShouldBindWith(obj, b)
    if err != nil {
        c.AbortWithError(http.StatusBadRequest, err).SetType(ErrorTypeBind)
        return err
    }
    return nil
}

func (c *Context) ShouldBindBodyWith(obj any, bb binding.BindingBody) (err error) {
    var body []byte
    if cb, ok := c.Get(BodyBytesKey); ok {
        if cbb, ok := cb.([]byte); ok {
            body = cbb
        }
    }
    if body == nil {
        body, err = io.ReadAll(c.Request.Body)
        if err != nil {
            return err
        }
        c.Set(BodyBytesKey, body)
    }
    return bb.BindBody(body, obj)
}
```

```go
func Default(method, contentType string) Binding {
    if method == http.MethodGet {
        return Form
    }
    switch contentType {
    case MIMEJSON:
        return JSON
    case MIMEXML, MIMEXML2:
        return XML
    case MIMEMultipartPOSTForm:
        return FormMultipart
    default:
        return Form
    }
}
```

## 先用一句最通俗的话概括

Gin 的 `binding` 系统做的不是“神秘自动魔法”，而是：

**先根据请求方法和 `Content-Type` 选一个合适的 binder，再让这个 binder 去把数据塞进结构体。**

所以你以后看到：

```go
c.ShouldBind(&req)
```

不要把它理解成“万能入口”，而要理解成：

- 先自动选工具
- 再调用那个工具去绑定

## 用 3 个最常见的例子一口气讲清

### 例子一：GET 请求默认走表单风格绑定

请求：

```text
GET /users?page=2&size=20
```

代码：

```go
type ListReq struct {
    Page int `form:"page"`
    Size int `form:"size"`
}

var req ListReq
_ = c.ShouldBind(&req)
```

这时候 `ShouldBind()` 会先看：

- 方法是 `GET`

于是直接走：

```go
return Form
```

也就是说，哪怕你没显式写 `ShouldBindQuery()`，Gin 也会按“表单/查询参数风格”去处理。

### 例子二：JSON 请求会自动选 `JSON` binder

请求头：

```text
Content-Type: application/json
```

请求体：

```json
{"name":"alice","age":18}
```

代码：

```go
type CreateUserReq struct {
    Name string `json:"name"`
    Age  int    `json:"age"`
}

var req CreateUserReq
_ = c.ShouldBind(&req)
```

这时 `binding.Default()` 会选 `binding.JSON`，后面再由 JSON binder 去解码。

### 例子三：同一份 body 想绑定两次怎么办

普通 `Request.Body` 读完一次就没了，所以这段代码通常会有问题：

```go
_ = c.ShouldBindJSON(&a)
_ = c.ShouldBindJSON(&b)
```

第二次往往会读到 EOF。

Gin 专门提供了：

```go
c.ShouldBindBodyWith(&a, binding.JSON)
c.ShouldBindBodyWith(&b, binding.JSON)
```

原因就在源码里：

- 第一次先把 body 整个读成 `[]byte`
- 放进 `Context`
- 后面重复绑定时直接复用这份缓存

代价也很明确：

- 多一次缓存
- 多一份内存占用

所以它不是“总是更高级”，而是“特定场景更方便”。

## `Bind*` 和 `ShouldBind*` 的差别一定要对着源码看

很多人只会背一句：

- `Bind` 会自动 400
- `ShouldBind` 不会

但最好直接看这段：

```go
err := c.ShouldBindWith(obj, b)
if err != nil {
    c.AbortWithError(http.StatusBadRequest, err).SetType(ErrorTypeBind)
    return err
}
```

这样你就会明白，差别不是“绑定能力不同”，而是：

- `ShouldBind*` 只负责把错误返回给你
- `Bind*` 还会顺手把请求中断，并把错误挂进 `c.Errors`

所以：

- 想偷懒，直接 `Bind*`
- 想自己控制错误响应格式，优先 `ShouldBind*`

## `ShouldBindUri()` 为什么和别的 binder 不太一样

它的输入来源不是 body，也不是 query，而是路由参数。

源码里会先把 `c.Params` 变成：

```go
map[string][]string
```

再交给 `binding.Uri.BindUri(...)`。

这说明在 Gin 看来：

- 不管你来自 query、form、header 还是 uri
- 最终都可以尽量统一成“把文本数据映射进结构体”的问题

## 这一章最容易误解的 3 个点

### 误解一：`ShouldBind()` 自己就会解析所有协议

更准确地说，它只是“自动挑选 binder 的调度入口”。

### 误解二：`Bind*` 和 `ShouldBind*` 绑定能力不一样

不一样的是错误处理策略，不是绑定能力。

### 误解三：`ShouldBindBodyWith()` 更高级，所以总该优先用

不对。  
如果你只绑定一次，直接 `ShouldBindWith()` 或 `ShouldBindJSON()` 通常更省。

## 这一章读完以后，你应该能复述这句话

> Gin 的输入系统本质上是“`Context` 负责统一入口，`binding` 包负责具体绑定器实现”：`ShouldBind()` 先按方法和 `Content-Type` 选 binder，`Bind*` 和 `ShouldBind*` 的区别在错误处理策略，而 `ShouldBindBodyWith()` 只是为“同一个 body 需要重复绑定”这个场景额外准备的缓存方案。
