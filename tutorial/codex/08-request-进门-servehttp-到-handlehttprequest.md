# 第 08 章：请求进门，`ServeHTTP()` 到 `handleHTTPRequest()`

## 本章目标

前面几章都在讲“启动时怎么把规则准备好”，这一章正式切到“请求真的来了之后发生什么”。  
核心源码在 [`gin.go`](../../gin.go)：

- `ServeHTTP()`
- `HandleContext()`
- `handleHTTPRequest()`

## `ServeHTTP()` 为什么是 Gin 的总入口

Gin 能接到标准库 HTTP 请求，根本原因只有一个：

**`Engine` 实现了 `http.Handler` 接口。**

而这个接口只要求一个方法：

```go
ServeHTTP(http.ResponseWriter, *http.Request)
```

这意味着无论你是：

- `engine.Run()`
- 自己创建 `http.Server`
- 把 Gin 作为别的 HTTP 组件的一部分

最终进入 Gin 的入口，都是 `ServeHTTP()`。

## `ServeHTTP()` 的流程很短，但非常关键

源码虽然不长，但每一步都意义明确。

### 1. `routeTreesUpdated.Do(updateRouteTrees)`

这一步做的是把转义冒号之类的路径细节统一处理到路由树里。  
而且它通过 `sync.Once` 保证只做一次。

这说明 Gin 的思路依然是：

- 能提前做的，就提前做；
- 不要每个请求都重复处理同样的初始化动作。

### 2. 从 `pool` 取出 `Context`

这一点非常重要：

```text
engine.pool.Get().(*Context)
```

它再次印证了前面说过的设计：

**Gin 的 `Context` 是复用对象。**

请求不是 new 一个全新 `Context`，而是从池子里借一个，再清洗后使用。

### 3. 重置 writer 和请求对象

`c.writermem.reset(w)`  
`c.Request = req`  
`c.reset()`

这里是“借来的周转箱先洗干净再装新包裹”的过程。

### 4. 调用 `handleHTTPRequest(c)`

到这一步，真正的请求调度逻辑才开始。

### 5. 请求结束后放回池子

`engine.pool.Put(c)`

这一步很朴素，但对高并发下的内存分配成本非常关键。

## `Context.reset()` 为什么是必须的

因为 `Context` 会复用，所以它里面所有跟上一次请求有关的状态都必须清掉。

比如：

- `Params`
- `handlers`
- `Keys`
- `Errors`
- `Accepted`
- query/form cache

如果不清，就会出现最可怕的一类框架 bug：

**上一个请求的数据泄漏到下一个请求。**

也正因如此，`Context` 复用机制一定要和严格重置配套看。

## `handleHTTPRequest()` 是真正的调度中心

如果说 `ServeHTTP()` 是门口保安，那么 `handleHTTPRequest()` 就是总调度台。

它负责：

1. 取请求方法
2. 取请求路径
3. 根据配置处理 `Path` / `RawPath` / `EscapedPath()`
4. 必要时清洗多余斜杠
5. 找对应 HTTP 方法的树
6. 调 `getValue()` 匹配路由
7. 命中后执行 handler 链
8. 未命中时处理重定向、405、404

## 请求路径在进入树匹配前会先做哪些处理

### 1. 选择使用哪个路径版本

Gin 会看：

- `UseEscapedPath`
- `UseRawPath`
- `UnescapePathValues`

这些配置决定是拿：

- `Request.URL.Path`
- `Request.URL.RawPath`
- `Request.URL.EscapedPath()`

哪一个去做匹配。

这部分设计是为了兼容不同 URL 编码场景。

### 2. `RemoveExtraSlash`

如果开启这个选项，Gin 会调用 [`path.go`](../../path.go) 里的 `cleanPath()`，把多余斜杠和一些路径噪声清掉。

例如：

```text
/api//v1///users
```

可能会被规整成更标准的形式。

## 按 HTTP 方法选树是第一层分流

很多人第一次看 `handleHTTPRequest()`，会忽略这段外层循环的意义。  
它其实是在做：

```text
先找 method 对应的树
再在这棵树里匹配 path
```

这说明 Gin 的请求匹配有两层：

1. 方法级分流
2. 路径级匹配

这比“所有方法和所有路径都混在一个巨型结构里”要清晰得多。

## 命中路由后到底发生了什么

如果 `getValue()` 返回了有效结果：

- `c.Params` 被设置
- `c.handlers` 被设置
- `c.fullPath` 被设置

随后调用：

```go
c.Next()
c.writermem.WriteHeaderNow()
```

这里有两个关键点。

### 第一，真正执行业务的是 `c.Next()`

Gin 并不会在 `handleHTTPRequest()` 里直接调最终 handler，  
而是统一交给中间件链调度机制处理。

### 第二，最后统一强制写 header

哪怕 handler 自己没显式写 header，Gin 在收尾阶段也会确保响应头被正确写出去。

## 未命中时 Gin 不会立刻 404

这是新手特别容易忽略的一点。

`handleHTTPRequest()` 在没找到 handlers 时，还会继续检查：

### 1. 是否可以做尾斜杠重定向

例如：

- 已注册 `/foo`
- 请求 `/foo/`

或者反过来。

### 2. 是否可以做固定路径修正

例如大小写修正、路径清洗之后有机会找到正确目标。

### 3. 是否应该返回 405

如果同一路径在别的 HTTP 方法树中存在，那么就不是“路由不存在”，而是“方法不允许”。

这时 Gin 会：

- 组装 `Allow` 头
- 执行 `NoMethod` handler 链
- 返回 405

### 4. 最后才是 404

如果以上都不成立，才进入 `NoRoute` 逻辑。

## `serveError()` 很值得看

它说明 Gin 处理错误兜底时仍然保持统一风格：

- 先设默认状态码
- 执行对应 handler 链
- 如果 handler 已经自己写出响应，就尊重它
- 否则再写默认纯文本错误信息

这让 404/405 不只是一个固定字符串，而仍然能被中间件和自定义 handler 参与。

## `HandleContext()` 是什么场景用的

这个函数给“重写路径后重新走一遍 Gin 调度流程”提供入口。  
它常见于某些内部重写场景，但平时业务代码较少直接用到。

你可以把它理解成：

**已经有一个 `Context` 了，但想拿它再进一次路由匹配流程。**

## 本章小结

这一章最重要的链路是：

```text
ServeHTTP()
  -> 从 pool 拿 Context
  -> reset
  -> handleHTTPRequest()
  -> 找方法树
  -> getValue()
  -> c.Next()
  -> WriteHeaderNow()
```

下一章我们就深入这条链里最关键的算法点：`getValue()` 到底是怎么在树里把路由匹配出来的。

## 把关键源码直接贴出来

这一章建议你至少对着下面这两段源码看一遍：

```go
func (engine *Engine) ServeHTTP(w http.ResponseWriter, req *http.Request) {
    engine.routeTreesUpdated.Do(func() {
        engine.updateRouteTrees()
    })

    c := engine.pool.Get().(*Context)
    c.writermem.reset(w)
    c.Request = req
    c.reset()

    engine.handleHTTPRequest(c)

    engine.pool.Put(c)
}
```

```go
func (engine *Engine) handleHTTPRequest(c *Context) {
    httpMethod := c.Request.Method
    rPath := c.Request.URL.Path
    unescape := false

    if engine.UseEscapedPath {
        rPath = c.Request.URL.EscapedPath()
        unescape = engine.UnescapePathValues
    } else if engine.UseRawPath && len(c.Request.URL.RawPath) > 0 {
        rPath = c.Request.URL.RawPath
        unescape = engine.UnescapePathValues
    }

    if engine.RemoveExtraSlash {
        rPath = cleanPath(rPath)
    }

    for i, tl := 0, len(engine.trees); i < tl; i++ {
        if engine.trees[i].method != httpMethod {
            continue
        }
        root := engine.trees[i].root
        value := root.getValue(rPath, c.params, c.skippedNodes, unescape)
        if value.params != nil {
            c.Params = *value.params
        }
        if value.handlers != nil {
            c.handlers = value.handlers
            c.fullPath = value.fullPath
            c.Next()
            c.writermem.WriteHeaderNow()
            return
        }
        break
    }

    c.handlers = engine.allNoRoute
    serveError(c, http.StatusNotFound, default404Body)
}
```

## 先用一句大白话概括

`ServeHTTP()` 做的事非常像饭店门口的分诊台：

1. 先拿一个干净托盘
2. 把这次请求放上去
3. 交给后台总调度
4. 用完托盘再放回去

这里的“托盘”就是 `Context`。

## 对着 `ServeHTTP()` 逐行讲

### 第一步：`routeTreesUpdated.Do(...)`

这行第一次看最容易被忽略：

```go
engine.routeTreesUpdated.Do(func() {
    engine.updateRouteTrees()
})
```

它做的事情是：

- 把注册阶段路由里的转义冒号之类的细节统一修正一下
- 用 `sync.Once` 保证这件事只做一次

所以它不是每个请求都在做复杂初始化，而是在第一次真正处理请求时把最后一点收尾动作补掉。

### 第二步：从对象池里拿一个 `Context`

```go
c := engine.pool.Get().(*Context)
```

这行代码再次印证了我们前面讲的：

**Gin 不想每次请求都重新创建 `Context`。**

它更想做的是：

- 借一个旧的
- 洗干净
- 装进新的请求
- 用完再放回去

### 第三步：把旧 `Context` 洗干净

```go
c.writermem.reset(w)
c.Request = req
c.reset()
```

这 3 行建议连在一起看：

- `writermem.reset(w)`：把这次请求的底层 writer 接上来
- `c.Request = req`：换成新的 `*http.Request`
- `c.reset()`：把上次请求留下的参数、错误、缓存、keys 全清空

很多人第一次学 Gin 会问：

> 为什么 `Context` 这么多字段还敢复用？

答案就在这里：  
因为每次拿出来都会彻底重置。

## 用一个完整例子走一遍

假设你注册了：

```go
r := gin.Default()
r.GET("/users/:id", func(c *gin.Context) {
    c.JSON(200, gin.H{"id": c.Param("id")})
})
```

然后浏览器发来：

```text
GET /users/42
```

那进入 Gin 后，顺序大致是这样：

1. 先进入 `ServeHTTP()`
2. 从池里取一个 `Context`
3. 清空旧状态
4. 进入 `handleHTTPRequest()`
5. 发现方法是 `GET`
6. 在 GET 树里用 `/users/42` 做匹配
7. `getValue()` 找到 `/users/:id`
8. 把 `id=42` 填进 `c.Params`
9. 把命中的 handler 链塞进 `c.handlers`
10. 调 `c.Next()` 执行中间件和 handler
11. 最后 `WriteHeaderNow()` 确保响应头真的发出
12. 请求结束，`Context` 放回池里

所以这章不是在讲“HTTP 请求怎么进 Go 程序”，而是在讲“请求进了 Gin 以后第一站发生什么”。

## `handleHTTPRequest()` 真正像一个总调度器

这段函数虽然不像 `tree.go` 那么难，但位置非常关键，因为它把前后两段世界接起来了：

- 前半段：路径预处理、方法分流
- 中间：路由树匹配
- 后半段：中间件链执行、404/405/重定向兜底

你可以把它理解成：

**它自己不做最难的匹配算法，但它决定了什么时候去找树、找到了以后怎么执行、找不到又怎么兜底。**

## 为什么路径在匹配前还要先处理

这一段代码很值得注意：

```go
if engine.UseEscapedPath { ... }
else if engine.UseRawPath && len(c.Request.URL.RawPath) > 0 { ... }

if engine.RemoveExtraSlash {
    rPath = cleanPath(rPath)
}
```

它说明 Gin 匹配的不是单纯“原始字符串”，还要先考虑：

- 用哪一个路径版本做匹配
- 要不要保留转义
- 要不要清理多余斜杠

举个例子：

如果请求是：

```text
/api//v1///users
```

并且你开启了 `RemoveExtraSlash`，那么真正喂给路由树去匹配的，可能已经是整理过的路径了。

## `c.Next()` 为什么会出现在这里

很多新手会以为：  
路由匹配到了，`handleHTTPRequest()` 应该直接调用最终业务 handler。

但 Gin 没这么做。

它做的是：

```go
c.handlers = value.handlers
c.fullPath = value.fullPath
c.Next()
```

意思就是：

- 不直接执行某个单独函数
- 而是把整条 handler 链交给 `Context` 的调度系统去跑

这样一来，中间件模型、日志、恢复、鉴权、业务 handler 都能统一走一套骨架。

## 再举一个没命中的例子

假设你只注册了：

```text
GET /users/:id
```

现在来了：

```text
POST /users/42
```

那 `handleHTTPRequest()` 处理时会先发现：

- 路径也许是有的
- 但当前方法的树里没有命中

如果开启了 `HandleMethodNotAllowed`，它还会去别的方法树里再看一眼，判断是不是应该返回 405 而不是 404。

这就是为什么 Gin 的 404/405 不是简单常量，而是和路由树状态直接相关。

## 这一章最容易误解的 3 个点

### 误解一：`ServeHTTP()` 本身很简单，所以不重要

恰恰相反。  
它虽然短，但它决定了：

- 什么时候取 `Context`
- 什么时候 reset
- 什么时候进入总调度
- 什么时候归还对象池

### 误解二：请求一到就直接执行业务 handler

不是。  
中间必须先经过：

- 路径处理
- 方法分流
- 路由树匹配
- handler 链挂载

### 误解三：404 就是“没路由”

不完全对。  
Gin 还会在返回 404 前考虑：

- 尾斜杠重定向
- 固定路径修正
- 是否其实应该返回 405

## 这一章读完以后，你应该能复述这句话

> `ServeHTTP()` 是 Gin 的总入口，它负责从对象池里取出并重置 `Context`；`handleHTTPRequest()` 则负责把请求路径整理好，按方法找到对应路由树，匹配到 handler 链后交给 `c.Next()` 执行，匹配不到再处理重定向、405 和 404 这些兜底逻辑。
