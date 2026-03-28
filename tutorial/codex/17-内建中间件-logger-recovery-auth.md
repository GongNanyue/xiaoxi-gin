# 第 17 章：内建中间件，`Logger`、`Recovery`、`Auth`

## 本章目标

这一章不只是看“Gin 自带了什么中间件”，更重要的是把这些文件当成样板，学习：

- 一个标准 Gin 中间件该怎么写
- 它们分别解决什么问题
- 从中能学到哪些工程细节

核心源码：

- [`logger.go`](../../logger.go)
- [`recovery.go`](../../recovery.go)
- [`auth.go`](../../auth.go)

## `Logger()`：最标准的前后包裹型中间件

`Logger()` 的结构几乎就是 Gin 中间件模板：

1. 记录开始时间
2. `c.Next()`
3. 回来后读取状态码、耗时、路径、错误
4. 输出日志

它之所以经典，是因为它刚好展示了洋葱模型最自然的使用方式。

## 为什么 `Logger()` 一定要在 `c.Next()` 之后再读状态码

因为最终状态码和 body 大小，只有在后续 handler 执行完后才知道。  
这又和上一章的 `responseWriter` 设计连上了：

- `Logger` 依赖 `Writer.Status()`
- `Writer.Status()` 依赖 Gin 对 `http.ResponseWriter` 的封装

这说明源码阅读时，模块之间最好不要孤立看。

## `LoggerConfig` 体现了什么设计风格

`Logger` 没有被写死成一套输出格式，而是提供了：

- `Formatter`
- `Output`
- `SkipPaths`
- `SkipQueryString`
- `Skip`

这说明 Gin 对中间件的态度是：

- 默认好用
- 但常见定制点提前开放

这是很成熟的工程思维，不逼用户二次造轮子。

## `Recovery()`：框架级的保命中间件

`Recovery()` 的职责很明确：

- 捕获 handler 链中的 panic
- 记录日志
- 避免整个服务进程因为单个请求崩掉

从框架价值上讲，它是 Gin“开箱即用体验”的关键组成部分。

## `Recovery()` 为什么适合写成中间件

因为它天然符合：

- 在外层 `defer`
- 包裹 `c.Next()`
- 统一收口处理 panic

也就是说，洋葱模型不只是适合日志，天生也适合故障保护。

## `secureRequestDump()` 是个很值得记住的小细节

`Recovery()` 打日志时不会直接原样输出整个请求，而会把 `Authorization` 打码。  
这说明：

**即使是调试/错误日志，Gin 也尽量避免泄露敏感信息。**

这类细节往往最能体现框架的工程成熟度。

## broken pipe 为什么要特殊处理

如果客户端已经断开连接，比如：

- `EPIPE`
- `ECONNRESET`

那么此时再尝试正常写 500 响应是没有意义的。  
Gin 会识别这类情况，避免把它当成普通 panic 流程处理。

这说明 `Recovery()` 不只是“粗暴 recover 一下”，而是考虑了真实网络环境。

## `BasicAuth()`：一个很好的拦截型中间件样板

[`auth.go`](../../auth.go) 很适合拿来学“条件拦截型中间件”。

它的核心逻辑是：

1. 预处理账户信息
2. 请求到来时从 header 里取认证信息
3. 比较是否匹配
4. 不匹配则写 401 / 407 并 `Abort()`
5. 匹配则把用户信息塞进 `Context`

这几乎就是很多业务鉴权中间件的标准模板。

## 为什么 `BasicAuth()` 用常量时间比较

它用的是：

```go
subtle.ConstantTimeCompare(...)
```

这个细节表明：  
即使是一个轻量中间件，Gin 也尽量避免明显的时间侧信道问题。

对源码阅读者来说，这里很值得记住：

**安全性很多时候不是一个大模块，而是落在这种小细节里。**

## 三个中间件分别代表了哪三类常见写法

### `Logger`

前后包裹型。

### `Recovery`

`defer + recover` 型。

### `BasicAuth`

条件拦截型。

这三种形态已经覆盖了绝大多数业务自定义中间件的思路。

## 本章小结

看完这一章，你应该把这三个文件当成“模板库”：

1. `Logger` 教你怎么在 `Next()` 前后采集信息。
2. `Recovery` 教你怎么在 handler 链外围做统一保护。
3. `BasicAuth` 教你怎么做条件拦截并把结果写回 `Context`。

以后自己写中间件，直接拿这三类结构做起点，往往比从零想更稳。

## 把关键源码直接贴出来

这一章最值得你直接对着看的，是这三段：

```go
return func(c *Context) {
    start := time.Now()
    path := c.Request.URL.Path
    raw := c.Request.URL.RawQuery

    c.Next()

    param := LogFormatterParams{
        Request: c.Request,
        Keys:    c.Keys,
    }
    param.TimeStamp = time.Now()
    param.Latency = param.TimeStamp.Sub(start)
    param.ClientIP = c.ClientIP()
    param.Method = c.Request.Method
    param.StatusCode = c.Writer.Status()
    param.ErrorMessage = c.Errors.ByType(ErrorTypePrivate).String()
    param.BodySize = c.Writer.Size()
    if raw != "" && !conf.SkipQueryString {
        path = path + "?" + raw
    }
    param.Path = path
    fmt.Fprint(out, formatter(param))
}
```

```go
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
```

```go
return func(c *Context) {
    user, found := pairs.searchCredential(c.requestHeader("Authorization"))
    if !found {
        c.Header("WWW-Authenticate", realm)
        c.AbortWithStatus(http.StatusUnauthorized)
        return
    }
    c.Set(AuthUserKey, user)
}
```

## 先用一句最通俗的话概括

这三个内建中间件，其实就是 3 种最常见的中间件写法样板：

- `Logger`：前后包裹型
- `Recovery`：外层兜底保护型
- `BasicAuth`：条件拦截型

如果你把这三种结构看懂了，自己写业务中间件基本就有模板了。

## 先看 `Logger()`：它为什么一定要先记时间，再 `c.Next()`

源码的核心骨架是：

```go
start := time.Now()
c.Next()
param.Latency = time.Since(start)
param.StatusCode = c.Writer.Status()
param.BodySize = c.Writer.Size()
```

这很像你在快递站记账：

1. 包裹进站时先记个开始时间
2. 等整条流程跑完
3. 回来再看最终结果

如果不等 `c.Next()` 结束，你根本不知道：

- 最终状态码是什么
- body 写了多大
- 有没有错误挂进 `c.Errors`

所以 `Logger` 本质上是一个标准的“后置采集型中间件”。

## 用一个日志例子走一遍

假设你有：

```go
r := gin.New()
r.Use(gin.Logger())
r.GET("/ping", func(c *gin.Context) {
    c.String(200, "pong")
})
```

请求 `/ping` 时，`Logger` 的视角是：

### 进入前

- 记开始时间
- 先不知道状态码
- 先不知道 body 大小

### `c.Next()` 跑完后

- `Status()` 已经是 200
- `Size()` 已经知道写了多少字节
- `Latency` 也能算出来

这就是为什么 Gin 的访问日志天然适合写成中间件，而不是某个零散 helper。

## 再看 `Recovery()`：它为什么天然适合放在最外层

它的核心形状是：

```go
defer func() {
    if rec := recover(); rec != nil {
        ...
    }
}()
c.Next()
```

这意味着它像一个“安全壳”一样包在整条 handler 链外面。

好处是：

- 只要链里任何一个地方 panic
- 都会被外层的 `defer recover()` 接住

这正是中间件洋葱模型最适合做的事情之一。

## 再举一个 panic 例子

假设业务 handler 里有：

```go
panic("boom")
```

如果你用了 `gin.Recovery()`，那真正发生的是：

1. panic 冒出来
2. 外层 `Recovery` 的 `defer` 接住它
3. 记录日志
4. 默认返回 500

所以 `Recovery` 不是“业务逻辑的一部分”，但它又必须插在业务 handler 链外围，这就是中间件特别适合承载这类能力的原因。

## 为什么 `Recovery()` 会特别处理 broken pipe

因为有一种场景不是你的业务真错了，而是：

- 客户端先断开了连接
- 你再往它那边写数据

这时如果还按普通 panic 去打一堆 500 日志，反而会让问题判断失真。

所以 Gin 会识别：

- `EPIPE`
- `ECONNRESET`
- `http.ErrAbortHandler`

这些都说明它不是简单 `recover()` 一下，而是真的考虑了线上网络环境。

## `BasicAuth()` 为什么是拦截型中间件的好模板

它的骨架非常典型：

1. 先从 header 里取凭证
2. 判断凭证对不对
3. 不对就 `AbortWithStatus(401)` 并 `return`
4. 对了就把结果写进 `Context`
5. 让后续 handler 正常用

这和很多业务里的：

- 登录校验
- 权限校验
- 租户校验
- API key 校验

本质上是一类问题。

## 再举一个鉴权例子

如果你写：

```go
r.GET("/admin", gin.BasicAuth(gin.Accounts{
    "alice": "123456",
}), adminHandler)
```

那未携带正确认证头时，流程是：

1. `BasicAuth` 先执行
2. 找不到合法凭证
3. 写 `WWW-Authenticate`
4. `AbortWithStatus(401)`
5. `adminHandler` 根本不会执行

而认证成功时：

1. `BasicAuth` 把用户名放进 `Context`
2. 后面的 handler 可以通过 `c.MustGet(gin.AuthUserKey)` 读取

所以它不仅是“挡住错误请求”，还是“给后续 handler 注入已验证身份”。

## 这一章最容易误解的 3 个点

### 误解一：这些中间件只是“框架自带小功能”

更准确的理解是：  
它们还是最标准的源码样板。

### 误解二：`Logger`、`Recovery`、`BasicAuth` 三者写法完全不同

表面不同，底层都还是同一套 `HandlerFunc + Context + Next()/Abort()` 机制。

### 误解三：内建中间件和业务中间件思路差很多

其实差别没你想的大。  
大多数业务中间件都能在这 3 种模板里找到对应影子。

## 这一章读完以后，你应该能复述这句话

> Gin 内建中间件最值得学的，不只是“会不会用”，而是它们分别示范了 3 类典型结构：`Logger` 是前后包裹采集型，`Recovery` 是外层兜底保护型，`BasicAuth` 是条件拦截型；而三者都建立在同一套 `Context` 调度模型上。
