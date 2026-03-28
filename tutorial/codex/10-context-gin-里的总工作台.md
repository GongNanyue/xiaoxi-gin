# 第 10 章：`Context`，Gin 里的总工作台

## 为什么 `Context` 是最值得反复读的文件

路由树决定“请求去哪里”，但真正处理请求时，你手上拿到的是 `*gin.Context`。  
所以如果说 [`tree.go`](../../tree.go) 是性能核心，那么 [`context.go`](../../context.go) 就是使用核心。

几乎所有业务代码都围着 `Context` 打转：

- 读参数
- 读 body
- 读 header
- 中断流程
- 记录错误
- 回 JSON
- 回 HTML

## `Context` 里最关键的字段

第一次读不要试图一口气记全，只先抓主干。

### `Request`

原始 `*http.Request`，一切请求输入的底层来源。

### `Writer`

Gin 包装过的响应写入器，不只是标准库 writer。

### `Params`

路由匹配阶段提取出的路径参数。

### `handlers`

当前请求将要执行的 handler 链。

### `index`

当前执行到 handler 链的哪个位置。  
`Next()` 和 `Abort()` 的控制核心都在这里。

### `Keys`

中间件和 handler 之间共享的临时数据仓库。

### `Errors`

挂在这次请求上的错误集合。

## 为什么说 `Context` 是“请求现场”

你可以把 `Context` 想成一个随请求一起流动的工作台。  
当请求刚进入 Gin 时，它被塞进：

- 请求对象
- 路由参数
- handler 链

执行过程中又不断往里面加：

- 自定义 `Keys`
- 错误信息
- body 缓存
- Accept 信息

最后响应再通过它的 `Writer` 写出去。

也就是说，它不是某个单一功能对象，而是“这次请求的全部现场状态总和”。

## 路径参数、Query、Form 为什么都挂在 `Context` 上

这是一种 API 设计上的聚合。

你可以直接用：

- `Param()`
- `Query()`
- `DefaultQuery()`
- `PostForm()`
- `DefaultPostForm()`

原因不是它们底层都一样，而是站在 handler 视角看，它们都属于：

**这次请求的输入数据。**

Gin 把它们统一收口到 `Context`，让开发者不用到处切换对象。

## `Set/Get/MustGet` 的真实意义

这组 API 经常用于：

- 登录态信息
- 请求追踪信息
- 数据库事务对象
- 当前用户
- 中间件处理结果

它们让中间件之间可以通过同一个 `Context` 传递信息。

这其实是 Gin 中间件模型能顺畅工作的基础之一。

## `Errors` 为什么不是一个单独返回值

在 Web 请求处理中，错误往往不是单点产生的：

- 一个中间件可能记录鉴权错误
- 一个 binder 可能记录绑定错误
- 一个 render 可能记录输出错误

如果每一层都强制返回 error，会让 handler 链的形态非常僵。  
Gin 选择的方式是：

- 允许你把错误挂到 `Context`
- 最后再由专门中间件决定怎么汇总、记录或输出

这就是 [`errors.go`](../../errors.go) 和 `Context.Error()` 的价值。

## `Copy()` 为什么存在

因为 `Context` 会被对象池复用。

这意味着：

- 当前请求结束后，原始 `Context` 很可能会被清空并给下一个请求使用

如果你把它直接丢进 goroutine，后果就可能非常危险。  
所以 Gin 提供了 `Copy()`，用于创建一个适合在请求作用域之外使用的副本。

这不是“锦上添花”，而是复用架构下的必要安全出口。

## `ClientIP()` 为什么比看起来复杂

很多人以为客户端 IP 不就是 `RemoteAddr` 吗？  
但实际 Web 环境里常常有：

- 反向代理
- 负载均衡
- CDN
- 网关

所以 `ClientIP()` 要综合考虑：

- `TrustedPlatform`
- `ForwardedByClientIP`
- `RemoteIPHeaders`
- `trustedCIDRs`

这说明 Gin 的 `Context` 并不只是“方便函数集合”，而是把实际生产环境问题也包进来了。

## `Context` 还偷偷兼容了 `context.Context`

在 [`context.go`](../../context.go) 里还能看到：

- `Deadline()`
- `Done()`
- `Err()`
- `Value()`

配合 `engine.ContextWithFallback`，Gin 可以在必要时回退到底层 `Request.Context()`。

这让 Gin 能更自然地融入 Go 标准库上下文生态。

## 阅读 `Context` 时最推荐的顺序

建议按下面顺序读：

1. `reset()`
2. `Next()` / `Abort()`
3. `Set()` / `Get()`
4. `Param()` / `Query()` / `PostForm()`
5. `Bind*()` / `ShouldBind*()`
6. `Render()` / `JSON()` / `HTML()`
7. `ClientIP()`
8. `Copy()`

这个顺序比按文件从上到下硬读更容易建立结构感。

## 配合这章最好一起看的测试

最推荐的是 [`context_test.go`](../../context_test.go)。  
它几乎像一份超长的 `Context` 功能说明书，能验证：

- 绑定
- 渲染
- 文件
- Cookie
- 流式输出
- IP 解析

很多你在正文里觉得“这大概是这个意思吧”的地方，测试都会把行为钉死。

## 本章小结

这一章最重要的理解是：

**`Context` 不是 Gin 的一个普通参数对象，而是一次请求从进入、匹配、执行到返回的总工作台。**

后面我们会专门拆开它最重要的两个能力：

- 中间件调度：见下一章
- 输入输出能力：见后面的 `binding` 和 `render`

## 把关键源码直接贴出来

这一章如果你只看概念，容易觉得 `Context` 是“很多工具函数的集合”。  
最好直接对着下面几段源码看：

```go
func (c *Context) reset() {
    c.Writer = &c.writermem
    c.Params = c.Params[:0]
    c.handlers = nil
    c.index = -1

    c.fullPath = ""
    c.Keys = nil
    c.Errors = c.Errors[:0]
    c.Accepted = nil
    c.queryCache = nil
    c.formCache = nil
    c.sameSite = 0
    *c.params = (*c.params)[:0]
    *c.skippedNodes = (*c.skippedNodes)[:0]
}
```

```go
func (c *Context) Copy() *Context {
    cp := Context{
        writermem: c.writermem,
        Request:   c.Request,
        engine:    c.engine,
    }
    cp.writermem.ResponseWriter = nil
    cp.Writer = &cp.writermem
    cp.index = abortIndex
    cp.handlers = nil
    cp.fullPath = c.fullPath
    cp.Keys = maps.Clone(c.Keys)
    cp.Params = make([]Param, len(c.Params))
    copy(cp.Params, c.Params)
    return &cp
}
```

```go
func (c *Context) Set(key any, value any) {
    c.mu.Lock()
    defer c.mu.Unlock()
    if c.Keys == nil {
        c.Keys = make(map[any]any)
    }
    c.Keys[key] = value
}

func (c *Context) Get(key any) (value any, exists bool) {
    c.mu.RLock()
    defer c.mu.RUnlock()
    value, exists = c.Keys[key]
    return
}
```

## 先用一句最通俗的话概括

`Context` 不是“参数对象”，也不是“工具箱”，它更像：

**这次请求从进门到出门一直随身带着的工作台。**

工作台上会不断摆上这些东西：

- 原始请求
- 路由参数
- 中间件链
- 临时共享数据
- 错误集合
- 响应 writer

所以你看到它方法多，不是因为设计散，而是因为请求期很多动作本来就会汇聚到它身上。

## 先看 `reset()`，你就会明白它为什么能被复用

这段代码第一次读非常重要：

```go
c.Params = c.Params[:0]
c.handlers = nil
c.index = -1
c.Keys = nil
c.Errors = c.Errors[:0]
c.queryCache = nil
c.formCache = nil
```

通俗翻译就是：

- 路由参数清空
- handler 链清空
- 执行进度归零
- 中间件共享数据清空
- 错误列表清空
- Query/Form 缓存清空

这就是为什么 Gin 敢把 `Context` 放进对象池里反复用。  
它不是“粗暴复用”，而是“每次复用前都会洗干净”。

## 用一个完整例子看 `Context` 到底装了什么

假设你有下面这段代码：

```go
r := gin.New()
r.Use(func(c *gin.Context) {
    c.Set("current_user", "alice")
    c.Next()
})

r.GET("/users/:id", func(c *gin.Context) {
    id := c.Param("id")
    verbose := c.Query("verbose")
    user, _ := c.Get("current_user")
    c.JSON(200, gin.H{
        "id":      id,
        "verbose": verbose,
        "user":    user,
    })
})
```

如果请求是：

```text
GET /users/42?verbose=1
```

那这次请求里的 `Context` 会逐步装进这些数据：

### 路由匹配后

- `Params` 里有 `id=42`
- `handlers` 里有“中间件 + 最终 handler”

### 中间件执行后

- `Keys["current_user"] = "alice"`

### handler 读取输入时

- `Param("id")` 从 `Params` 里拿值
- `Query("verbose")` 从 `Request.URL.Query()` 相关缓存里拿值

### handler 输出时

- `Writer` 会记录状态码和 body 大小

你会发现：  
`Context` 真的像一个“请求现场总工作台”，几乎所有东西都在它身上流转。

## `Set/Get` 为什么是中间件协作的关键

很多新手第一次学 Gin，只把 `Set/Get` 当成“小技巧”。  
其实它对中间件模型非常关键。

比如认证中间件里常见这种写法：

```go
c.Set("user_id", 1001)
c.Next()
```

后面的 handler 再读：

```go
uid, _ := c.Get("user_id")
```

这背后的意义是：

- Gin 没有强制你定义一套复杂上下文对象
- 但提供了一个请求内共享数据仓库

这让很多横切逻辑都能自然接进来，比如：

- 当前用户
- trace id
- 数据库事务
- 权限信息

## `Copy()` 为什么一定要认真看

很多人第一次看到 `Copy()`，会以为它只是“方便复制一下数据”。

其实它是在帮你绕开对象池复用的坑。

举个例子：

### 危险写法

```go
go func() {
    log.Println(c.Param("id"))
}()
```

如果当前请求很快结束，原来的 `c` 可能已经被 reset 并放回池子了。  
这时 goroutine 里再用它，就可能读到混乱数据。

### 安全写法

```go
cp := c.Copy()
go func() {
    log.Println(cp.Param("id"))
}()
```

所以 `Copy()` 不是锦上添花，而是在池化架构下的安全出口。

## 再举一个经常被忽略的例子：`Errors`

`Context` 里有个字段：

```go
Errors errorMsgs
```

它的意义不是“把 error 存起来好看”，而是让请求链里的不同位置都能把错误挂上去，最后统一处理。

比如：

- 绑定失败时挂一个 bind error
- 恢复 panic 时挂一个 error
- 业务中间件里再挂一个 private/public error

最后日志中间件或者统一错误处理中间件再决定怎么输出。

## 这一章最容易误解的 3 个点

### 误解一：`Context` 只是读取请求数据的地方

不对。  
它同时还负责：

- 流程控制
- 响应输出
- 错误收集
- 中间件共享数据

### 误解二：`Context` 可以随便跨 goroutine 用

不对。  
因为它会被对象池复用，需要时要用 `Copy()`。

### 误解三：`Context` 方法很多，说明设计不收敛

恰恰相反。  
它的方法多，是因为 Gin 明确选择把“请求期行为”收敛到一个统一对象上。

## 这一章读完以后，你应该能复述这句话

> `Context` 是 Gin 请求期的总工作台：路由匹配结果、中间件链、请求输入、共享数据、错误集合和响应写出都围着它转；它之所以能被对象池复用，靠的是每次请求开始前都会 `reset()`，而跨 goroutine 的安全使用则依赖 `Copy()`。
