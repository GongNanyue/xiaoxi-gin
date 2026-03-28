# 第 04 章：Engine 的诞生，`New()` 与 `Default()`

## 本章目标

这一章只做一件事：读懂 Gin 引擎是怎么出生的。  
核心源码在 [`gin.go`](../../gin.go)。

## `Engine` 为什么是核心类型

很多人使用 Gin 时感受到的 API 是：

```go
r := gin.Default()
r.GET("/ping", handler)
r.Run()
```

这里的 `r` 就是 `*gin.Engine`。  
所以如果说 `Context` 是请求期的核心对象，那么 `Engine` 就是启动期的核心对象。

你几乎可以把整个框架理解成：“围绕 `Engine` 组织的一套 HTTP 处理系统”。

## `New()` 做了哪些关键初始化

源码入口在 [`gin.go`](../../gin.go) 的 `func New(opts ...OptionFunc) *Engine`。

它主要做了这几类事情。

### 1. 初始化根路由组

`Engine` 内嵌了 `RouterGroup`，并在创建时把它设成根组：

- `basePath` 是 `/`
- `root` 是 `true`

这意味着后面所有 `Group()` 都是从这个根组长出来的。

### 2. 设置默认行为

比如：

- `RedirectTrailingSlash: true`
- `ForwardedByClientIP: true`
- `MaxMultipartMemory: 32MB`
- `UseRawPath: false`
- `UnescapePathValues: true`

这些默认值不是随便填的，而是 Gin 对“常见 Web 开发场景”的默认判断。

### 3. 初始化路由树容器

`trees: make(methodTrees, 0, 9)`

这个细节很重要，它暗示 Gin 会：

- 按 HTTP 方法分树
- 在运行前就准备好保存多棵树的容器

### 4. 设置模板相关默认值

- 默认分隔符 `{{` / `}}`
- 默认 `FuncMap`
- 默认 `secureJSONPrefix`

这说明 Gin 不只是路由器，它从一开始就把“模板渲染”和“安全 JSON 前缀”考虑进了引擎配置。

### 5. 准备 `sync.Pool`

最值得重视的一行是：

```go
engine.pool.New = func() any {
    return engine.allocateContext(engine.maxParams)
}
```

这意味着 Gin 的 `Context` 不是按请求即时分配，而是通过对象池复用。

这是性能优化中的关键设计。

## `Default()` 比 `New()` 多了什么

`Default()` 非常短：

```go
engine := New()
engine.Use(Logger(), Recovery())
```

也就是说它本质上就是：

- 先造一个空引擎
- 再挂上日志和恢复中间件

这能帮你理解一个常见误区：

**`Default()` 不是另一个完全不同的框架模式，它只是一个带默认中间件的快捷入口。**

## 为什么 `Engine` 里嵌了 `RouterGroup`

这是一种很实用的 Go 设计。

因为 `Engine` 内嵌 `RouterGroup`，所以你可以直接写：

```go
r.GET(...)
r.POST(...)
r.Group(...)
r.Use(...)
```

而不需要：

```go
r.RouterGroup.GET(...)
```

这属于 API 设计层面的便利性优化。  
对读源码的人来说，意味着：

- `Engine` 既是“总控对象”
- 又天然拥有“根路由组能力”

## `Engine` 里最值得先记住的字段

第一次读不需要把所有字段都记住，但下面这些值得先建立印象。

### 路由相关

- `trees`
- `maxParams`
- `maxSections`

它们决定了路由如何存、参数如何预分配。

### 中间件与兜底相关

- `RouterGroup`
- `allNoRoute`
- `allNoMethod`
- `noRoute`
- `noMethod`

它们决定普通路由和 404/405 路由会执行哪些 handler。

### 模板与输出相关

- `HTMLRender`
- `FuncMap`
- `secureJSONPrefix`

### 代理与客户端 IP 相关

- `ForwardedByClientIP`
- `RemoteIPHeaders`
- `TrustedPlatform`
- `trustedProxies`
- `trustedCIDRs`

### 运行性能相关

- `pool`
- `routeTreesUpdated`

## `With(opts ...OptionFunc)` 说明了什么

Gin 的 `New()` 和 `Default()` 都支持传 `OptionFunc`。

这表明 `Engine` 配置有两层：

1. 先用 Gin 的默认值初始化。
2. 再用外部 option 精调。

这是一个很标准的 Go 风格：

- 默认可用
- 有需要时再定制

## `Handler()` 和 `UseH2C`

`Engine.Handler()` 返回的是一个 `http.Handler`。  
默认返回 `engine` 本身；如果开启了 `UseH2C`，则包一层 `h2c.NewHandler(...)`。

这一点很重要，因为它说明：

**Gin 最终并没有脱离标准库 HTTP 模型，它只是实现了 `http.Handler`。**

这也是为什么 Gin 能自然接进 `http.Server`。

## 运行模式怎么影响引擎行为

这部分源码主要在 [`mode.go`](../../mode.go) 和 [`debug.go`](../../debug.go)，但在理解 `Engine` 时要提前知道：

- `debug` 模式会打印更多调试信息
- `LoadHTMLGlob()` 等函数在 debug 模式会使用不同的模板加载策略
- `Default()` / `New()` 会打印对应 warning

也就是说，模式不只是“日志级别不同”，它会影响某些实际行为。

## 本章小结

这一章最重要的结论有四个：

1. `Engine` 是 Gin 的核心实例。
2. `New()` 负责造一个空但可运行的框架骨架。
3. `Default()` 只是 `New()` 加上 `Logger()` 和 `Recovery()`。
4. `sync.Pool` 的 `Context` 复用机制，是 Gin 性能设计里的第一块基石。

下一章我们就顺着这个引擎，去看路由和中间件是怎么注册进去的。

## 把关键源码直接贴出来

下面这段就是本章最值得你对着看的源码。第一次读不要怕长，先看结构，再看细节：

```go
func New(opts ...OptionFunc) *Engine {
    debugPrintWARNINGNew()
    engine := &Engine{
        RouterGroup: RouterGroup{
            Handlers: nil,
            basePath: "/",
            root:     true,
        },
        FuncMap:                template.FuncMap{},
        RedirectTrailingSlash:  true,
        RedirectFixedPath:      false,
        HandleMethodNotAllowed: false,
        ForwardedByClientIP:    true,
        RemoteIPHeaders:        []string{"X-Forwarded-For", "X-Real-IP"},
        TrustedPlatform:        defaultPlatform,
        UseRawPath:             false,
        UseEscapedPath:         false,
        RemoveExtraSlash:       false,
        UnescapePathValues:     true,
        MaxMultipartMemory:     defaultMultipartMemory,
        trees:                  make(methodTrees, 0, 9),
        delims:                 render.Delims{Left: "{{", Right: "}}"},
        secureJSONPrefix:       "while(1);",
        trustedProxies:         []string{"0.0.0.0/0", "::/0"},
        trustedCIDRs:           defaultTrustedCIDRs,
    }
    engine.engine = engine
    engine.pool.New = func() any {
        return engine.allocateContext(engine.maxParams)
    }
    return engine.With(opts...)
}

func Default(opts ...OptionFunc) *Engine {
    debugPrintWARNINGDefault()
    engine := New()
    engine.Use(Logger(), Recovery())
    return engine.With(opts...)
}
```

## 逐段翻译成人话

### 先别管那么多字段，先看最关键的 5 行

如果你现在只想抓主线，那就盯住下面这 5 个点：

1. `RouterGroup: RouterGroup{basePath: "/", root: true}`
2. `trees: make(methodTrees, 0, 9)`
3. `engine.engine = engine`
4. `engine.pool.New = func() any { ... }`
5. `engine.Use(Logger(), Recovery())`

它们分别对应：

- 创建根路由组
- 准备“按 HTTP 方法分开的多棵路由树”
- 让根组反过来指回这个引擎
- 为每个请求准备可复用的 `Context`
- 给 `Default()` 自动挂上两个常用中间件

### 第一段：为什么 `Engine` 里要内嵌 `RouterGroup`

先看这一小段：

```go
RouterGroup: RouterGroup{
    Handlers: nil,
    basePath: "/",
    root:     true,
},
```

这段代码做的事很像“先造一个总公司，再把前台大厅一起造出来”。

- `basePath: "/"` 表示它是根组
- `root: true` 表示它不是普通子组
- 后面你写的 `r.GET(...)`、`r.Use(...)`，其实都是在用这个根组的能力

所以 `Engine` 不是“纯服务器对象”，它天生就带着“根路由组”的身份。

### 第二段：`trees` 为什么一开始就创建

```go
trees: make(methodTrees, 0, 9),
```

这句不是随手一写，它在告诉你 Gin 的一个核心设计：

**Gin 不是把所有路由塞进一棵总树，而是准备一个“按 HTTP 方法分开的树集合”。**

比如：

- `GET /users` 放进 GET 树
- `POST /users` 放进 POST 树
- `DELETE /users/:id` 放进 DELETE 树

这样请求来了以后，第一步先按方法分流，匹配范围会小很多。

### 第三段：为什么要 `engine.engine = engine`

```go
engine.engine = engine
```

这一行第一次看很像“自己给自己赋值”，其实不是废话。

它的真实含义是：

- `Engine` 里内嵌了一个 `RouterGroup`
- 这个 `RouterGroup` 需要知道“自己属于哪个引擎”
- 所以要把 `group.engine` 指回当前 `engine`

这样后面根组在注册路由时，才能一路走到 `engine.addRoute()`。

### 第四段：为什么 `pool.New` 这么重要

```go
engine.pool.New = func() any {
    return engine.allocateContext(engine.maxParams)
}
```

这句代码是 Gin 高性能设计的第一块基石。

它表达的不是“如何创建 `Context`”，而是：

**Gin 不想每来一个请求就 `new(Context)`，而是要把 `Context` 放进对象池里反复复用。**

这会带来两个直接结果：

1. 请求期减少分配
2. `Context` 必须支持彻底 `reset()`

所以你后面读到 [`context.go`](../../context.go) 的 `reset()` 时，不要把它当成孤立细节，要知道它是在配合这里的池化设计。

### 第五段：`Default()` 到底比 `New()` 多了什么

```go
engine := New()
engine.Use(Logger(), Recovery())
```

真的就这两行。

也就是说：

- `New()` 给你的是一个“空但完整”的骨架
- `Default()` 给你的是“骨架 + 默认日志 + panic 恢复”

它不是两套不同框架，更不是“开发模式”和“生产模式”的区别。

## 用一个具体例子串起来

先看我们平时最熟悉的写法：

```go
r := gin.Default()
r.GET("/ping", func(c *gin.Context) {
    c.JSON(200, gin.H{"message": "pong"})
})
r.Run()
```

你可以把它在脑子里翻译成下面这条时间线：

### 启动阶段

1. `gin.Default()` 调 `New()`
2. `New()` 创建 `Engine`
3. `New()` 把根 `RouterGroup` 准备好
4. `New()` 把 `Context` 对象池准备好
5. `Default()` 再额外挂上 `Logger()` 和 `Recovery()`
6. `GET("/ping", ...)` 通过根组把路由注册进树里

### 请求阶段

1. HTTP 请求打到 `Engine.ServeHTTP()`
2. 从池里取一个 `Context`
3. 匹配路由
4. 执行 `Logger -> Recovery -> 你的 handler`
5. 把响应写回去
6. `Context` 放回池里

你会发现：本章讲的所有初始化，其实都是在为后面“请求来了以后要快”做准备。

## 再举一个例子：`New()` 更适合什么时候

如果你不想默认打印访问日志，也不想默认做 panic 恢复，可以自己写：

```go
r := gin.New()
r.Use(myLogger)
r.GET("/health", func(c *gin.Context) {
    c.String(200, "ok")
})
```

这时候：

- 引擎还是那个引擎
- 路由树、对象池、模板配置还是会创建
- 只是中间件链由你自己决定

所以要记住：

**`New()` 和 `Default()` 的差别，主要在“默认挂什么中间件”，不在“底层引擎是不是同一个东西”。**

## 读源码时最容易误解的 3 个点

### 误解一：`Default()` 是某种特殊模式

不是。  
它本质上只是：

```go
New() + Logger() + Recovery()
```

### 误解二：`Engine` 只是一个 HTTP Server 包装

也不是。  
它同时承担：

- 根路由组
- 路由树容器
- 中间件容器
- HTML 渲染配置
- `Context` 对象池

### 误解三：对象池只是小优化

也不是。  
在 Gin 里，对象池会直接影响：

- `Context` 的创建方式
- `Context.reset()` 的必要性
- 路由参数预分配策略

## 这一章读完以后，你应该能复述这句话

> `New()` 负责造出一个完整但空的 Gin 引擎：根路由组、默认配置、路由树容器、模板设置、对象池都在这里准备好；`Default()` 只是基于这个引擎，再自动挂上 `Logger()` 和 `Recovery()` 两个中间件。
