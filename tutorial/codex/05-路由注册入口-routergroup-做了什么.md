# 第 05 章：路由注册入口，`RouterGroup` 做了什么

## 本章目标

这一章解释一件事：  
我们平时写的 `GET`、`POST`、`Group`、`Use`，最终到底落到了哪里。

核心源码在 [`routergroup.go`](../../routergroup.go)。

## 为什么 `RouterGroup` 这么重要

很多人以为路由注册主要在 `Engine`，其实不完全对。  
真正负责“拼路径、拼中间件、调用 addRoute”的主要角色是 `RouterGroup`。

`Engine` 更像总控，而 `RouterGroup` 更像施工队长。

## `RouterGroup` 里最关键的字段

`RouterGroup` 结构体并不复杂：

- `Handlers`
- `basePath`
- `engine`
- `root`

只要理解这四个字段，整个文件就顺了。

### `Handlers`

表示这个组已经挂上的中间件链。

### `basePath`

表示这个组的基础路径前缀，例如：

- 根组是 `/`
- `Group("/v1")` 后是 `/v1`
- 再 `Group("/users")` 后是 `/v1/users`

### `engine`

指回所属的 `Engine`。  
最终注册路由时，还是要交给 `engine.addRoute()`。

### `root`

用于区分这是不是根组，影响一些返回对象的行为。

## `Use()`：组级中间件是怎么挂上的

`Use()` 的实现非常直接：

```go
group.Handlers = append(group.Handlers, middleware...)
```

但要注意，这里只是把中间件先记在组上。  
真正把它和某条具体路由拼成完整链，是在注册那条路由时做的。

## `Group()`：为什么它不是“复制路由”，而是“生成子上下文”

调用：

```go
v1 := router.Group("/v1", m1)
```

会返回一个新的 `RouterGroup`，里面：

- `basePath` 变成父路径加当前相对路径
- `Handlers` 变成父组 handlers 加上传入 handlers
- `engine` 仍然指向同一个引擎

这意味着什么？

意味着路由分组不是“造出一套独立路由系统”，而是在同一个引擎里生成一个带前缀、带默认中间件的新视角。

## `GET/POST/...` 最后都去了哪里

所有这些快捷方法，最终都调用 `group.handle(...)`。

例如：

- `GET()` -> `handle(http.MethodGet, ...)`
- `POST()` -> `handle(http.MethodPost, ...)`

所以真正的注册核心是 `handle()`。

## `handle()` 干了哪三件关键事

### 1. 计算绝对路径

通过 `calculateAbsolutePath(relativePath)` 调用 `joinPaths(...)`。

例如：

- 父组 `/v1`
- 当前相对路径 `/users/:id`
- 最终路径 `/v1/users/:id`

### 2. 合并 handlers

通过 `combineHandlers(handlers)`，把：

- 组级中间件
- 当前路由中间件
- 最终业务 handler

拼成一条完整链。

### 3. 交给 `engine.addRoute()`

前两步只是准备数据，真正注册进路由树还得靠 `Engine`。

因此调用链是：

```text
group.GET()
  -> group.handle()
  -> calculateAbsolutePath()
  -> combineHandlers()
  -> engine.addRoute()
```

## 为什么说 Gin 在注册阶段就做了很多“提前计算”

最关键的提前计算，就是 `combineHandlers()`。

假设你有：

```go
router.Use(g1)
v1 := router.Group("/v1", g2)
v1.GET("/users", g3, h)
```

那么最终注册到路由树上的 handlers 已经是：

```text
g1 -> g2 -> g3 -> h
```

这条链在程序启动时就拼好了。  
请求真正到来时，Gin 只需要：

- 匹配路由
- 取出这条链
- 执行它

而不需要临时再去向上追溯父组和祖先组。

这就是一个非常典型的“空间换时间”设计。

## `combineHandlers()` 为什么值得多看一眼

这段函数做了两件重要的工程处理：

### 1. 检查 handler 数量上限

它会用 `assert1(finalSize < int(abortIndex), "too many handlers")` 做保护。

这不是形式主义，而是因为 `Context.index` 是 `int8`，链太长会把控制逻辑搞坏。

### 2. 明确区分组级 handlers 和路由级 handlers

先 copy 组级，再 copy 当前 handlers，顺序稳定，逻辑清楚。

也正是这个顺序，决定了中间件最终的执行层级。

## 静态文件路由也是通过 `RouterGroup` 注册的

比如：

- `Static()`
- `StaticFS()`
- `StaticFile()`
- `StaticFileFS()`

这些 API 不是特殊通道，它们最终还是回到普通路由注册，只不过内部帮你构造了适合静态文件的 handler。

这说明 Gin 的设计很统一：

**不是为每种能力单独造一套路由系统，而是尽量把各种能力都落到同一套路由注册机制上。**

## `Any()` 和 `Match()` 说明了什么

`Any()` 会循环注册多种 HTTP 方法，`Match()` 会按传入方法列表循环注册。  
这说明：

Gin 并没有把“多方法路由”设计成树里的特殊节点，  
而是简单直接地把它拆成多条普通方法路由。

这使得匹配阶段仍然保持“按方法先分树”的简单结构。

## 本章小结

这一章最重要的理解是：

1. `RouterGroup` 才是路由注册的实际操作层。
2. `Group()` 的本质是创建“带前缀、带默认 handlers 的新注册上下文”。
3. `handle()` 会先算绝对路径、再合并 handlers、最后交给 `engine.addRoute()`。
4. Gin 在注册阶段就把 handler 链拼好，这是后面高效执行的重要前提。

下一章开始，我们进入 Gin 最有代表性的部分：路由树。

## 把关键源码直接贴出来

这一章最值得盯住的，不是所有快捷方法，而是下面这几段：

```go
func (group *RouterGroup) Use(middleware ...HandlerFunc) IRoutes {
    group.Handlers = append(group.Handlers, middleware...)
    return group.returnObj()
}

func (group *RouterGroup) Group(relativePath string, handlers ...HandlerFunc) *RouterGroup {
    return &RouterGroup{
        Handlers: group.combineHandlers(handlers),
        basePath: group.calculateAbsolutePath(relativePath),
        engine:   group.engine,
    }
}

func (group *RouterGroup) handle(httpMethod, relativePath string, handlers HandlersChain) IRoutes {
    absolutePath := group.calculateAbsolutePath(relativePath)
    handlers = group.combineHandlers(handlers)
    group.engine.addRoute(httpMethod, absolutePath, handlers)
    return group.returnObj()
}

func (group *RouterGroup) combineHandlers(handlers HandlersChain) HandlersChain {
    finalSize := len(group.Handlers) + len(handlers)
    assert1(finalSize < int(abortIndex), "too many handlers")
    mergedHandlers := make(HandlersChain, finalSize)
    copy(mergedHandlers, group.Handlers)
    copy(mergedHandlers[len(group.Handlers):], handlers)
    return mergedHandlers
}
```

## 先用一句最通俗的话概括

`RouterGroup` 做的事情，其实就是：

**把“这条路由到底完整长什么样”提前算好，然后交给引擎注册。**

这里的“完整长什么样”包括两件事：

1. 完整路径是什么
2. 完整 handler 链是什么

## 对着代码逐段讲

### `Use()`：这里只是先记账，还没真正注册路由

```go
group.Handlers = append(group.Handlers, middleware...)
```

这句很容易看轻，但它背后的含义非常重要：

- 组级中间件先挂在 `group.Handlers` 上
- 这时候还没有具体到哪一条路由
- 真正和某条业务 handler 拼起来，是在 `handle()` 里做的

也就是说，`Use()` 不是“立刻生成一条完整链”，而是“先把公共配料放进篮子里”。

### `Group()`：不是复制整个路由系统，而是创建一个“带默认设置的新上下文”

```go
return &RouterGroup{
    Handlers: group.combineHandlers(handlers),
    basePath: group.calculateAbsolutePath(relativePath),
    engine:   group.engine,
}
```

这 3 行可以直接翻译成：

- 父组的中间件先继承下来
- 父路径和当前相对路径拼成新前缀
- 还是共用同一个 `Engine`

所以：

```go
api := r.Group("/api")
v1 := api.Group("/v1")
```

不是在内存里造了两套新框架，而是造了两个“注册视角”：

- `api` 视角默认前缀是 `/api`
- `v1` 视角默认前缀是 `/api/v1`

### `handle()`：这才是所有快捷方法真正汇合的地方

像这些：

- `GET()`
- `POST()`
- `DELETE()`
- `PATCH()`

最后都会落到 `handle()`。

这一点非常关键，因为它意味着 Gin 的路由注册核心并不分散，而是被收口到了一个统一入口。

## 用一个最常见的例子过一遍

假设你写：

```go
r := gin.New()
r.Use(g1)

v1 := r.Group("/v1", g2)
v1.GET("/users/:id", g3, h)
```

很多人看到这段代码，会以为 Gin 请求来了以后才临时去想：

- 根组有没有中间件？
- 父组有没有中间件？
- 当前路由有没有中间件？

其实不是。

真正发生的是下面这条链：

### 第一步：`r.Use(g1)`

- `g1` 被追加到根组的 `Handlers`

### 第二步：`r.Group("/v1", g2)`

- `basePath` 变成 `/v1`
- `Handlers` 变成 `g1 -> g2`

### 第三步：`v1.GET("/users/:id", g3, h)`

进入 `handle()` 后：

1. `calculateAbsolutePath("/users/:id")`
2. 得到完整路径 `/v1/users/:id`
3. `combineHandlers(g3, h)`
4. 得到完整链 `g1 -> g2 -> g3 -> h`
5. `engine.addRoute("GET", "/v1/users/:id", mergedHandlers)`

也就是说，请求还没来时，Gin 就已经把最终答案算好了。

## `combineHandlers()` 为什么是高频考点

很多人会把它当成一个普通拼切片函数，但它其实解释了 Gin 为什么请求期能快。

### 先看代码

```go
mergedHandlers := make(HandlersChain, finalSize)
copy(mergedHandlers, group.Handlers)
copy(mergedHandlers[len(group.Handlers):], handlers)
```

它做的事很朴素：

- 先把组级链拷贝进去
- 再把当前路由自己的 handlers 接到后面

最后得到一条稳定顺序的完整链。

### 再看结果

请求来了以后，Gin 根本不需要再去追溯“父组是谁、祖先组是谁”。  
它只要拿到这条已经拼好的链，直接执行就行。

这就是典型的：

**启动期多做一点，请求期少做一点。**

## 再举一个容易忽略的例子：静态文件路由

你写：

```go
r.Static("/assets", "./public")
```

别看这个 API 像“特殊能力”，它最后还是会回到 `RouterGroup` 这一套注册机制。

内部其实会走到：

- 生成一个适合静态文件的 handler
- 拼出类似 `/assets/*filepath` 这样的路由
- 再调用普通的 `GET` / `HEAD` 注册逻辑

这说明 Gin 的设计非常统一：

**不是“静态文件单开一条暗道”，而是尽量所有东西都走同一套路由注册骨架。**

## 为什么要检查 handler 数量上限

代码里有一句：

```go
assert1(finalSize < int(abortIndex), "too many handlers")
```

这不是多余保护。  
它是在防止一条 handler 链长到把 `Context.index` 的调度逻辑搞坏。

通俗点说就是：

- Gin 的链式调度不是无限长的
- 如果你真的把一条路由挂了过多中间件，框架宁可启动时就报错

## 这一章最容易误解的 3 件事

### 误解一：路由主要是在 `Engine` 里注册的

更准确的说法是：

- `Engine` 负责最终落树
- `RouterGroup` 负责把“路径 + handlers”准备完整

### 误解二：`Group()` 会复制一套路由数据

不是。  
它更像“创建一个带前缀、带默认中间件的注册上下文”。

### 误解三：请求来时才拼中间件链

也不是。  
真正拼链的时间点是注册期的 `combineHandlers()`。

## 这一章读完以后，你应该能复述这句话

> `RouterGroup` 是 Gin 路由注册的实际操作层。它负责把父组路径和当前路径拼成绝对路径，把父组中间件和当前路由 handlers 拼成完整链，再统一交给 `engine.addRoute()` 注册进路由树。
