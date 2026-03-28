# 第 11 章：`Next()`、`Abort()` 与中间件洋葱模型

## 本章目标

这一章专门讲 Gin 的中间件执行模型。  
核心源码仍然在 [`context.go`](../../context.go)，但焦点收缩到：

- `Next()`
- `Abort()`
- handler 链顺序

## 为什么 `Next()` 值得单独讲

`Next()` 的实现非常短，短到很多人第一眼会觉得“就这？”  
但它决定了 Gin 中间件为什么能写出这种经典结构：

```go
func middleware(c *gin.Context) {
    before()
    c.Next()
    after()
}
```

能写出这种结构，本身就是框架设计能力的体现。

## `Next()` 的本质是什么

`Next()` 会让当前 `Context` 继续执行 handler 链中“还没执行过”的部分。

也就是说，它不是“调用下一个函数”这么简单，而是：

**接着当前位置，把剩余 handler 全部跑完。**

这也是为什么一个中间件里只要调用一次 `Next()`，后面的链就会全部展开。

## 洋葱模型怎么理解

假设链是：

```text
m1 -> m2 -> finalHandler
```

如果 `m1` 和 `m2` 都写成：

```go
before
c.Next()
after
```

那么顺序就是：

```text
m1 before
  m2 before
    finalHandler
  m2 after
m1 after
```

这就像洋葱一层层剥进去，再一层层退出来。

这也是为什么日志、耗时统计、事务、panic 恢复，都特别适合这种模型。

## 为什么说 handler 链在注册阶段就已经拼好了

中间件模型能这么自然，前提是前面章节讲过的那件事成立：

**Gin 在注册阶段已经把整条链拼好了。**

所以运行时：

- `Context` 里直接就有完整 `handlers`
- `Next()` 只负责顺序调度

而不需要临时向上追祖先组、父组、全局组。

这再次体现了 Gin 的设计哲学：

- 启动时多做一点
- 请求时少做一点

## `Abort()` 真正做了什么

`Abort()` 并不会强制停止当前函数，它只是把 `Context.index` 设到一个特殊的 `abortIndex`。

这会导致：

- 后续待执行的 handlers 不再进入

但当前 handler 里已经写在 `Abort()` 后面的代码，除非你自己 `return`，否则仍然会继续跑。

所以这两种写法效果不同：

```go
c.AbortWithStatus(401)
doSomething()
```

和：

```go
c.AbortWithStatus(401)
return
```

后者才是大多数鉴权中间件真正想要的行为。

## `AbortWithStatus()`、`AbortWithError()` 为什么常见

因为很多中间件场景不只是要“拦住”，还要：

- 写状态码
- 挂错误
- 尽快结束链

于是 `Context` 提供了：

- `AbortWithStatus()`
- `AbortWithStatusJSON()`
- `AbortWithError()`

这些 API 本质上都是把“写响应”和“切断后续 handler”打包成快捷动作。

## 什么叫“前置中间件”和“后置中间件”

严格来说，Gin 里的中间件并没有类型区别，只有写法区别。

### 只做前置

```go
func(c *gin.Context) {
    check()
    c.Next()
}
```

### 前后都做

```go
func(c *gin.Context) {
    start := time.Now()
    c.Next()
    log.Println(time.Since(start))
}
```

### 纯拦截型

```go
func(c *gin.Context) {
    if !ok {
        c.AbortWithStatus(403)
        return
    }
    c.Next()
}
```

所以所谓“中间件模型”，其实就是在同一套 `Next()/Abort()` 机制上写出不同形态。

## 为什么 `Logger` 和 `Recovery` 都是中间件

你平时可能会觉得：

- 记录日志和业务 handler 不是一回事
- panic 恢复和业务 handler 也不是一回事

但在 Gin 里，它们都能作为中间件接入，原因就是洋葱模型足够通用：

- `Logger` 适合在 `Next()` 前记时间，后读状态码
- `Recovery` 适合在 `defer` 中包住 `Next()`

这说明：

**中间件链不是“额外功能”，而是 Gin 的执行骨架本身。**

## `index` 为什么能支撑整套调度

`Context.index` 表示当前执行进度。  
看起来只是个小字段，但它承担了：

- 正常顺序推进
- Abort 截断
- 判断是否已中止

等一整套流程控制职责。

这是一个很典型的框架设计技巧：

用一个简单状态变量，驱动整条执行流水线。

## 理解中间件最好的源码样板

推荐对照这几份一起读：

- [`logger.go`](../../logger.go)
- [`recovery.go`](../../recovery.go)
- [`auth.go`](../../auth.go)

它们分别展示了：

- 前后包裹型
- `defer + recover` 型
- 条件拦截型

基本覆盖了大多数业务自定义中间件的写法模板。

## 本章小结

这一章最需要记住的是：

1. `Next()` 负责把剩余 handler 链继续跑完。
2. `Abort()` 只会阻止后续 handler，不会自动停止当前函数。
3. Gin 中间件之所以强大，是因为“前置逻辑 + `Next()` + 后置逻辑”这个洋葱模型足够通用。

理解了这套模型，后面你再看 `Logger()`、`Recovery()` 就会非常顺。

## 把关键源码直接贴出来

这章最值得你直接盯住的，不是概念图，而是下面这几段源码：

```go
func (c *Context) Next() {
    c.index++
    for c.index < safeInt8(len(c.handlers)) {
        if c.handlers[c.index] != nil {
            c.handlers[c.index](c)
        }
        c.index++
    }
}
```

```go
func (c *Context) Abort() {
    c.index = abortIndex
}

func (c *Context) AbortWithStatus(code int) {
    c.Status(code)
    c.Writer.WriteHeaderNow()
    c.Abort()
}
```

```go
func (c *Context) AbortWithError(code int, err error) *Error {
    c.AbortWithStatus(code)
    return c.Error(err)
}
```

## 先把 `Next()` 翻译成大白话

`Next()` 不是“只调下一个函数”，而是：

**从当前位置继续，把后面还没执行过的 handler 依次跑完。**

所以一个中间件里只要写了：

```go
c.Next()
```

后面的整条链就会展开，不只是“紧挨着的下一个 handler”。

## 用最经典的例子把洋葱模型走一遍

假设链条是：

```text
m1 -> m2 -> h
```

代码写成：

```go
func m1(c *gin.Context) {
    fmt.Println("m1 before")
    c.Next()
    fmt.Println("m1 after")
}

func m2(c *gin.Context) {
    fmt.Println("m2 before")
    c.Next()
    fmt.Println("m2 after")
}

func h(c *gin.Context) {
    fmt.Println("handler")
}
```

真实执行顺序是：

```text
m1 before
  m2 before
    handler
  m2 after
m1 after
```

这就是“洋葱模型”最具体的样子。

你要记住的不是比喻本身，而是：

- 进入时一层层往里包
- 退出时一层层往外退

## 为什么 `Next()` 这么短，却能撑起整个中间件系统

再看源码：

```go
c.index++
for c.index < safeInt8(len(c.handlers)) {
    c.handlers[c.index](c)
    c.index++
}
```

它能撑起整个系统的原因是：

1. `handlers` 在注册阶段已经拼好了
2. `index` 记录当前执行进度
3. 每个中间件自己决定要不要 `Next()`

也就是说，中间件模型的灵活性，不是靠复杂调度器换来的，而是靠：

- 一条有序的 handler 链
- 一个简单的执行下标

## `Abort()` 真正做了什么

很多人第一次读会误以为：

```go
c.Abort()
```

等于：

```go
return
```

其实完全不是一回事。

`Abort()` 做的只有一件事：

```go
c.index = abortIndex
```

意思是：

- 后面未执行的 handlers 不要再进来了
- 但当前函数剩下的代码，除非你自己 `return`，否则还会继续跑

## 用一个拦截例子看清楚这个差别

### 容易踩坑的写法

```go
func Auth(c *gin.Context) {
    if !ok {
        c.AbortWithStatus(401)
    }
    fmt.Println("still running")
}
```

如果鉴权失败，`still running` 这行仍然会执行。

### 更符合预期的写法

```go
func Auth(c *gin.Context) {
    if !ok {
        c.AbortWithStatus(401)
        return
    }
    c.Next()
}
```

所以要记住：

**`Abort()` 负责截断后续链，不负责结束当前函数。**

## `AbortWithStatus()` 为什么要先写 header 再 abort

看源码：

```go
c.Status(code)
c.Writer.WriteHeaderNow()
c.Abort()
```

这 3 步顺序不能乱。

它的含义是：

1. 先把状态码设置好
2. 立刻把 header 真正发出去
3. 再阻止后续 handlers

这样像 401、403、404 这种“明确要拦截并尽快返回”的场景就会非常自然。

## 再举 3 种最常见中间件写法

### 1. 纯前置校验型

```go
func Auth(c *gin.Context) {
    if !ok {
        c.AbortWithStatus(403)
        return
    }
    c.Next()
}
```

### 2. 前后包裹型

```go
func Cost(c *gin.Context) {
    start := time.Now()
    c.Next()
    log.Println(time.Since(start))
}
```

### 3. 前置打点 + 后置采集型

```go
func Trace(c *gin.Context) {
    traceID := newTraceID()
    c.Set("trace_id", traceID)
    c.Next()
    log.Println("trace end", traceID)
}
```

你会发现它们底层都没变，变的只是“在 `Next()` 前后放了什么逻辑”。

## 这一章最容易误解的 3 个点

### 误解一：`Next()` 只执行一个后续 handler

不是。  
它会从当前位置继续把剩余链全部跑完。

### 误解二：`Abort()` 会帮你结束当前函数

不是。  
它只会阻止后续 handler，不会替你 `return`。

### 误解三：中间件模型很神秘

一点也不神秘。  
本质上就是：

- 一条预先拼好的 handler 链
- 一个执行下标
- 每个 handler 自己决定要不要把控制权继续往后传

## 这一章读完以后，你应该能复述这句话

> Gin 的中间件系统是由 `Context.handlers + Context.index + Next()/Abort()` 共同驱动的：`Next()` 负责继续执行剩余链，`Abort()` 负责截断后续链，而“洋葱模型”只是这种机制在前后包裹型中间件上的自然表现。
