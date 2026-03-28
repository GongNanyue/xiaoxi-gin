# 第 24 章：`Errors` 错误处理机制，Gin 是怎么收集、分类和消费错误的

## 本章目标

这一章专门回答一个很容易被误解的问题：

**Gin 的 `Errors` 到底是不是“统一异常处理器”？**

答案是否定的。  
更准确地说，它是：

**当前请求上的错误收集器。**

这一章要把下面几条链路彻底串起来：

1. `c.Error(err)` 做了什么
2. `c.AbortWithError(code, err)` 和 `c.Abort()` 的关系是什么
3. `Bind* / MustBind*` 为什么会自动把错误塞进 `c.Errors`
4. `Render()` 失败时为什么也会进入 `c.Errors`
5. `ErrorLogger()` 怎样把 `c.Errors` 写回响应
6. `Recovery()` 和 `Errors` 到底是不是一套机制

建议和这些章节连起来看：

- [`10-context-gin-里的总工作台.md`](./10-context-gin-%E9%87%8C%E7%9A%84%E6%80%BB%E5%B7%A5%E4%BD%9C%E5%8F%B0.md)
- [`11-next-abort-与中间件洋葱模型.md`](./11-next-abort-%E4%B8%8E%E4%B8%AD%E9%97%B4%E4%BB%B6%E6%B4%8B%E8%91%B1%E6%A8%A1%E5%9E%8B.md)
- [`13-render-输出系统-json-html-file-是怎么统一的.md`](./13-render-%E8%BE%93%E5%87%BA%E7%B3%BB%E7%BB%9F-json-html-file-%E6%98%AF%E6%80%8E%E4%B9%88%E7%BB%9F%E4%B8%80%E7%9A%84.md)
- [`14-binding-输入系统-请求数据怎么进结构体.md`](./14-binding-%E8%BE%93%E5%85%A5%E7%B3%BB%E7%BB%9F-%E8%AF%B7%E6%B1%82%E6%95%B0%E6%8D%AE%E6%80%8E%E4%B9%88%E8%BF%9B%E7%BB%93%E6%9E%84%E4%BD%93.md)
- [`17-内建中间件-logger-recovery-auth.md`](./17-%E5%86%85%E5%BB%BA%E4%B8%AD%E9%97%B4%E4%BB%B6-logger-recovery-auth.md)

本章主要对应这些源码：

- [`context.go`](../../context.go)
- [`errors.go`](../../errors.go)
- [`logger.go`](../../logger.go)
- [`recovery.go`](../../recovery.go)
- [`response_writer.go`](../../response_writer.go)

## 先记住一句总纲

Gin 的 `Errors` 机制可以概括成一句话：

**在请求处理过程中收集错误，把错误挂到 `Context` 上，最后由中间件决定要不要过滤、序列化、记录或返回给客户端。**

也就是说它分成两段：

```text
错误产生
  -> 挂到 c.Errors
  -> 后续中间件消费 c.Errors
```

所以 `Errors` 不是自动异常响应系统，而是一个“错误总线”。

## 第一层：错误挂在哪里

在 [`context.go`](../../context.go) 里，`Context` 有这样一个字段：

```go
// Errors is a list of errors attached to all the handlers/middlewares who used this context.
Errors errorMsgs
```

这行很重要，因为它说明：

- `Errors` 属于单个请求
- 它跟着 `Context` 走
- 所有 handler 和 middleware 都可以往里塞错误

而 `errorMsgs` 的真实定义在 [`errors.go`](../../errors.go)：

```go
type errorMsgs []*Error
```

也就是说，`Context.Errors` 不是 `[]error`，而是 `[]*gin.Error`。

这表示 Gin 不只是想保存“错误字符串”，它还想给错误加元信息。

## 第二层：`gin.Error` 这个结构到底是什么

在 [`errors.go`](../../errors.go) 里：

```go
type Error struct {
    Err  error
    Type ErrorType
    Meta any
}
```

这里三部分分别对应三件事：

- `Err`：真正的原始错误
- `Type`：错误分类标签
- `Meta`：附加上下文

这就是为什么 Gin 的错误系统不是简单 `append(err)`，而是要先包一层结构体。

### `ErrorType` 为什么是位标记

同一个文件里定义了：

```go
const (
    ErrorTypeBind    ErrorType = 1 << 63
    ErrorTypeRender  ErrorType = 1 << 62
    ErrorTypePrivate ErrorType = 1 << 0
    ErrorTypePublic  ErrorType = 1 << 1
    ErrorTypeAny     ErrorType = 1<<64 - 1
)
```

这意味着 `Type` 不是普通枚举，而是位掩码。  
配合 `ByType()` 过滤时，就能支持：

- 只拿 `Bind` 错误
- 只拿 `Public` 错误
- 或者拿多种组合

不过要注意一个细节：`SetType()` 是覆盖，不是追加。

```go
func (msg *Error) SetType(flags ErrorType) *Error {
    msg.Type = flags
    return msg
}
```

所以：

```go
c.AbortWithError(...).SetType(ErrorTypeBind)
```

会直接把类型设置成 `Bind`，而不是“默认 private 再加上 bind”。

如果你真的想多标签，就要自己传位或：

```go
SetType(ErrorTypeBind | ErrorTypePublic)
```

## 第三层：`c.Error(err)` 是整个机制的入口

`Context.Error()` 在 [`context.go`](../../context.go) 里是这样写的：

```go
func (c *Context) Error(err error) *Error {
    if err == nil {
        panic("err is nil")
    }

    var parsedError *Error
    ok := errors.As(err, &parsedError)
    if !ok {
        parsedError = &Error{
            Err:  err,
            Type: ErrorTypePrivate,
        }
    }

    c.Errors = append(c.Errors, parsedError)
    return parsedError
}
```

这一小段几乎把 `Errors` 的设计全部说明白了。

### 第一步：`nil` 错误不允许

如果传入 `nil`，直接 panic：

```go
if err == nil {
    panic("err is nil")
}
```

这说明 Gin 把 `c.Error(nil)` 视为调用方逻辑错误，而不是“无事发生”。

### 第二步：先尝试把传入错误解析成 `*gin.Error`

它不是简单判断：

```go
err.(*Error)
```

而是用了：

```go
errors.As(err, &parsedError)
```

这带来一个非常重要的效果：

即使你的 `*gin.Error` 又被别的 error 包了一层，只要能 `errors.As()` 出来，Gin 仍然会把里面那层 `*gin.Error` 取出来。

这说明 Gin 的错误机制和 Go 1.13 之后的 error wrapping 是兼容的。

### 第三步：普通错误自动包装成 `ErrorTypePrivate`

如果 `errors.As()` 失败，就说明这只是一个普通 `error`。  
Gin 会自动把它包装成：

```go
&Error{
    Err:  err,
    Type: ErrorTypePrivate,
}
```

这体现了 Gin 的默认态度：

**没有显式声明时，错误先按 private 处理。**

也就是说，它更倾向于先把错误留给框架内部或中间件处理，而不是默认对外公开。

### 第四步：append 到 `c.Errors`

最后：

```go
c.Errors = append(c.Errors, parsedError)
```

到这里为止，Gin 只是把错误“挂在请求上”，还没有决定：

- 要不要写响应
- 要不要记日志
- 要不要返回 JSON
- 要不要忽略

这些都留给后续中间件。

## 第四层：`AbortWithError()` 比 `Error()` 多做了什么

`AbortWithError()` 在 [`context.go`](../../context.go) 里：

```go
func (c *Context) AbortWithError(code int, err error) *Error {
    c.AbortWithStatus(code)
    return c.Error(err)
}
```

它本质上就是两步：

1. 先中断请求链并设置状态码
2. 再把错误加入 `c.Errors`

所以和 `c.Error()` 的差别非常清楚：

- `c.Error(err)`：只收集错误，不中断
- `c.AbortWithError(code, err)`：中断链路，同时收集错误

### 为什么 `AbortWithError()` 会让后面很难再改状态码

原因不在 `Errors`，而在响应写出机制。

`AbortWithError()` 先调用 `AbortWithStatus()`，而状态码最终会落到 `responseWriter` 上。  
在 [`response_writer.go`](../../response_writer.go) 中，Gin 会维护已写状态，如果后面 header 已经发出，再改状态码就会发出 warning。

这也是官方文档经常提醒：

**用了 `Bind*` 这类自动 abort 的方法后，再改状态码可能太晚了。**

## 第五层：数据绑定错误是怎样自动进入 `c.Errors` 的

很多人第一次用 Gin，会发现：

- `ShouldBindJSON()` 失败时只是返回 error
- `BindJSON()` 失败时，框架已经帮你中断请求了

核心原因就在 [`context.go`](../../context.go)：

```go
func (c *Context) MustBindWith(obj any, b binding.Binding) error {
    err := c.ShouldBindWith(obj, b)
    if err != nil {
        switch {
        case errors.As(err, &maxBytesErr):
            c.AbortWithError(http.StatusRequestEntityTooLarge, err).SetType(ErrorTypeBind)
        default:
            c.AbortWithError(http.StatusBadRequest, err).SetType(ErrorTypeBind)
        }
        return err
    }
    return nil
}

func (c *Context) ShouldBindWith(obj any, b binding.Binding) error {
    return b.Bind(c.Request, obj)
}
```

这里能看出非常清楚的两层分工：

- `ShouldBindWith()`：只做绑定，失败就返回错误
- `MustBindWith()`：在 `ShouldBindWith()` 的基础上，加上 Gin 的默认错误处理策略

这个默认策略就是：

```text
绑定失败
  -> AbortWithError(400/413, err)
  -> SetType(ErrorTypeBind)
```

所以 `Bind*` 家族不是“另一个绑定器”，只是多包了一层默认错误处理。

### 为什么 `413` 也是绑定错误的一部分

源码里专门识别了：

```go
var maxBytesErr *http.MaxBytesError
```

如果错误属于 body 过大，Gin 会走：

```go
http.StatusRequestEntityTooLarge
```

而不是统一返回 400。  
这说明 Gin 的绑定错误处理不只是“失败就 bad request”，而是已经考虑到了请求体大小这种更细的 HTTP 语义。

## 第六层：渲染失败也会进 `c.Errors`

在 [`context.go`](../../context.go) 的 `Render()` 里：

```go
func (c *Context) Render(code int, r render.Render) {
    c.Status(code)

    if !bodyAllowedForStatus(code) {
        r.WriteContentType(c.Writer)
        c.Writer.WriteHeaderNow()
        return
    }

    if err := r.Render(c.Writer); err != nil {
        _ = c.Error(err)
        c.Abort()
    }
}
```

这段代码说明：

- 渲染失败时，Gin 会记录错误
- 同时中断链路
- 但这里并没有自动 `SetType(ErrorTypeRender)`

这点非常值得记住，因为很多人看到 `errors.go` 里有 `ErrorTypeRender`，会下意识以为 `Render()` 出错后一定会打上这个标签。

实际上当前源码没有这么做。  
所以如果你依赖 `ByType(ErrorTypeRender)` 过滤渲染错误，默认可能拿不到结果，除非你自己额外设置类型。

## 第七层：`errorMsgs` 是怎样被过滤和序列化的

`errorMsgs` 在 [`errors.go`](../../errors.go) 里有几组关键方法。

### `ByType()`

```go
func (a errorMsgs) ByType(typ ErrorType) errorMsgs {
    if len(a) == 0 {
        return nil
    }
    if typ == ErrorTypeAny {
        return a
    }
    var result errorMsgs
    for _, msg := range a {
        if msg.IsType(typ) {
            result = append(result, msg)
        }
    }
    return result
}
```

这就是错误过滤的核心。  
它不是判断“完全等于”，而是用位运算匹配。

### `JSON()`

```go
func (a errorMsgs) JSON() any {
    switch length := len(a); length {
    case 0:
        return nil
    case 1:
        return a.Last().JSON()
    default:
        jsonData := make([]any, length)
        for i, err := range a {
            jsonData[i] = err.JSON()
        }
        return jsonData
    }
}
```

这段会带来一个很实际的行为差异：

- 只有 1 个错误时，返回的是单个对象
- 多个错误时，返回的是数组

也就是说，错误响应结构并不是固定的：

```json
{"error":"xxx"}
```

和：

```json
[{"error":"a"},{"error":"b"}]
```

都可能出现。

这就是为什么很多业务项目不会直接裸用 `ErrorLogger()`，而是会自己做一层统一错误响应格式。

### `Error.JSON()`

单个错误的 JSON 序列化逻辑也很有意思：

```go
func (msg *Error) JSON() any {
    jsonData := H{}
    if msg.Meta != nil {
        value := reflect.ValueOf(msg.Meta)
        switch value.Kind() {
        case reflect.Struct:
            return msg.Meta
        case reflect.Map:
            for _, key := range value.MapKeys() {
                jsonData[key.String()] = value.MapIndex(key).Interface()
            }
        default:
            jsonData["meta"] = msg.Meta
        }
    }
    if _, ok := jsonData["error"]; !ok {
        jsonData["error"] = msg.Error()
    }
    return jsonData
}
```

它体现出三种行为：

1. `Meta` 是普通值时，挂到 `"meta"`
2. `Meta` 是 map 时，直接 merge 到响应里
3. `Meta` 是 struct 时，直接返回这个 struct，自带的 `"error"` 字段都可能没有

所以 `Meta` 不只是“附加信息”，它甚至能改变最终 JSON 的结构。

## 第八层：谁来消费 `c.Errors`

Gin 自带了一个最直接的消费者：[`logger.go`](../../logger.go) 里的 `ErrorLoggerT()`。

```go
func ErrorLoggerT(typ ErrorType) HandlerFunc {
    return func(c *Context) {
        c.Next()
        errors := c.Errors.ByType(typ)
        if len(errors) > 0 {
            c.JSON(-1, errors)
        }
    }
}
```

这里的执行时机特别重要：

它不是“先写错误，再执行后续 handler”，而是：

1. 先 `c.Next()`
2. 等后续链路跑完
3. 再统一检查 `c.Errors`
4. 如果有错误，序列化后写响应

这正是 Gin 中间件洋葱模型的典型收口点。

### 为什么这里用的是 `c.JSON(-1, errors)`

这个 `-1` 是个非常有意思的小细节。  
它的意图不是改状态码，而是沿用已有状态码，只补错误 body。

所以典型效果是：

```text
前面 AbortWithError(401, err)
后面 ErrorLogger() 收尾
最终得到 401 + JSON 错误体
```

这就把 `AbortWithError()` 和 `ErrorLogger()` 串成了一条完整链路：

```text
业务逻辑
  -> 记录错误并中断
  -> ErrorLogger 在外层收尾
  -> 把 c.Errors 输出给客户端
```

## 第九层：`Recovery()` 和 `Errors` 不是同一套机制

很多人会把“错误处理”和“panic 恢复”混成一件事，但源码其实分得很清楚。

[`recovery.go`](../../recovery.go) 里的核心逻辑是：

```go
func CustomRecoveryWithWriter(out io.Writer, handle RecoveryFunc) HandlerFunc {
    return func(c *Context) {
        defer func() {
            if rec := recover(); rec != nil {
                if isBrokenPipe {
                    c.Error(err)
                    c.Abort()
                } else {
                    handle(c, rec)
                }
            }
        }()
        c.Next()
    }
}

func defaultHandleRecovery(c *Context, _ any) {
    c.AbortWithStatus(http.StatusInternalServerError)
}
```

从这里可以看出：

- 普通业务错误：走 `c.Error()` / `AbortWithError()` / `Bind` / `Render` 这条线
- panic：走 `recover()` 这条线

只有在 broken pipe、connection reset 这种特殊情况下，`Recovery()` 才会调用：

```go
c.Error(err)
```

而普通 panic 默认只是：

```go
c.AbortWithStatus(500)
```

也就是说：

**`Recovery()` 主要负责保命，不负责统一把 panic 变成 `c.Errors`。**

这是很多人读源码时最容易混淆的点。

## 把整条链路串起来

现在可以把整个 `Errors` 机制收束成一张图：

```text
请求进入
   |
   v
middleware / handler 执行
   |
   +--> 手动 c.Error(err)
   |       |
   |       +--> nil 直接 panic
   |       +--> 如果 err 能 errors.As 成 *gin.Error，保留原 Type/Meta
   |       +--> 否则包装成 Type=ErrorTypePrivate
   |       +--> append 到 c.Errors
   |
   +--> c.AbortWithError(code, err)
   |       |
   |       +--> AbortWithStatus(code)
   |       +--> c.Error(err)
   |
   +--> Bind* / MustBind* 失败
   |       |
   |       +--> c.AbortWithError(400 或 413, err)
   |       +--> SetType(ErrorTypeBind)
   |
   +--> Render() 失败
   |       |
   |       +--> c.Error(err)
   |       +--> c.Abort()
   |
   +--> panic
           |
           +--> Recovery recover
                   |
                   +--> broken pipe: c.Error(err) + c.Abort()
                   +--> 普通 panic: AbortWithStatus(500)
   |
   v
外层中间件收尾
   |
   +--> ErrorLoggerT(...)
   |       |
   |       +--> c.Next() 返回后读取 c.Errors
   |       +--> ByType(...) 过滤
   |       +--> c.JSON(-1, errors)
   |
   +--> 或你自己的统一错误处理中间件
           |
           +--> 日志 / DB / trace / 统一 JSON 响应
   |
   v
响应返回客户端
```

## 用一句话重新理解每个组件

到这里，每个方法的定位应该都很清晰了：

- `c.Error(err)`：把错误挂到当前请求
- `c.AbortWithError(code, err)`：挂错并中断
- `Bind* / MustBind*`：绑定失败时自动挂错并中断
- `Render()`：渲染失败时挂错并中断
- `ErrorLogger()`：消费 `c.Errors`
- `Recovery()`：处理 panic，不等于 `Errors`

## 最后给你一个阅读源码时的正确心智模型

请不要把 Gin 的 `Errors` 理解成：

```text
抛出异常
  -> 框架自动兜底
  -> 自动统一返回
```

它更接近：

```text
错误发生
  -> 记录到 Context.Errors
  -> 由上层中间件决定怎么处理
```

这就是 Gin 这套设计最核心的特点：

**它提供的是“错误收集能力”，不是强绑定的“统一错误响应策略”。**

所以对业务项目来说，最推荐的做法通常是：

1. 业务里用 `c.Error()` / `AbortWithError()` 挂错
2. 在最外层写自己的统一错误处理中间件
3. 统一把 `c.Errors` 转成你项目定义的错误响应格式

这样既能利用 Gin 的机制，又不会被它默认的错误输出格式限制住。

## 本章小结

这一章你真正应该带走的是 5 句话：

1. `Context.Errors` 是请求级错误列表，不是全局异常系统。
2. `c.Error(err)` 只是收集错误，本身不负责输出。
3. `AbortWithError()` 是“中断 + 收集”的组合。
4. `Bind*` 和 `Render()` 只是把自己的失败路径接进了 `c.Errors`。
5. `ErrorLogger()` 才是消费端，而 `Recovery()` 是另一条 panic 兜底线。

如果你能把这张图和源码一一对应上，这套机制就算真正读透了。
