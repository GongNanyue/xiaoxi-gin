# 第 12 章：`responseWriter` 与响应写出机制

## 本章目标

这一章聚焦一个很小但很关键的文件：[`response_writer.go`](../../response_writer.go)。

它回答的是：

- Gin 为什么不直接用标准库 `http.ResponseWriter`？
- 状态码和响应大小是怎么记录的？
- 为什么日志中间件能拿到最终状态码？

## 为什么 Gin 要自己包一层 writer

标准库的 `http.ResponseWriter` 能写响应，但它有一个问题：

**它不帮你记录“最终写了什么”。**

例如：

- 当前状态码是多少？
- 响应 body 已经写了多少字节？
- header 是否已经真正发出去了？

这些信息对框架层非常重要，但标准接口并不直接提供。

所以 Gin 自己包了一层 `responseWriter`。

## 这个封装层额外保存了什么

最关键的两个字段是：

- `status`
- `size`

其中：

- `status` 表示当前准备写出的状态码
- `size` 表示已经写出的 body 字节数

再加上 `Written()` 的判断，就构成了 Gin 对响应状态的完整感知能力。

## `WriteHeader()` 和 `WriteHeaderNow()` 的区别

这是这个文件里最值得弄懂的地方。

### `WriteHeader(code)`

它主要做的是：

- 记录要写的状态码

并不一定马上把 header 真正发给底层连接。

### `WriteHeaderNow()`

它才是：

- 真正把状态码和 header 发出去

所以你可以理解为：

- `WriteHeader()` 是“记账”
- `WriteHeaderNow()` 是“真正付款”

## 为什么要延迟真正写出 header

因为这样框架和中间件有更大操作空间。

例如某个中间件先设置了状态码 200，但后面的 handler 发现出错，想改成 400。  
只要 header 还没真正写出，这件事就还有机会。

一旦底层 header 已经发出，再想改就会变得很尴尬。  
Gin 用这一层封装，尽可能把“真正写出”的时机控制在更靠后的位置。

## `Write()` 和 `WriteString()` 为什么会触发 `WriteHeaderNow()`

因为一旦开始写 body，按照 HTTP 语义，响应头也必须已经确定。  
所以：

- `Write()`
- `WriteString()`
- `Flush()`

都会在需要时先调用 `WriteHeaderNow()`。

这保证了：

- 你不必手动每次都先写 header
- 框架又能保持状态一致性

## `Written()` 为什么对中间件很重要

`Written()` 的意义是：

- 当前响应是否已经真正开始发出

这对很多逻辑都很关键，例如：

- 避免重复写头
- 判断是否还能改状态码
- 错误兜底时决定还能不能补默认响应

在 [`gin.go`](../../gin.go) 的 `serveError()` 里，你就能看到这层判断被实际用上。

## 为什么日志中间件能拿到最终状态码和 body 大小

原因就在这里。

[`logger.go`](../../logger.go) 在 `c.Next()` 之后读取：

- `c.Writer.Status()`
- `c.Writer.Size()`

如果 Gin 没有包一层 writer，日志中间件就很难稳定地拿到这些信息。

所以 `responseWriter` 虽小，却直接支撑了日志体系、错误处理体系和渲染体系。

## `Hijack()`、`Flush()`、`Pusher()` 说明了什么

Gin 这层封装并没有把标准库能力关掉，而是尽量透传和兼容：

- `Hijack()`：支持 WebSocket 等场景
- `Flush()`：支持流式响应
- `Pusher()`：支持 HTTP/2 server push

这说明一个很好的框架设计原则：

**增强，不是替代。**

Gin 在包一层的同时，仍然尽量保持和标准库 writer 语义兼容。

## `Hijack()` 里的一个细节很有工程味

源码里会阻止“已经写了 body 后再 hijack”。  
这个约束不是任性，而是因为：

- 一旦 body 已经开始发出
- 再切换到底层连接控制，会让状态非常混乱

所以这里的保护，本质上是在保护协议阶段的一致性。

## 这个文件为什么和 `Context.Render()` 要一起理解

因为响应真正写出去的完整链路通常是：

```text
Context.JSON()
  -> Context.Render()
  -> render.JSON.Render()
  -> Writer.Write()
  -> responseWriter.WriteHeaderNow()
```

也就是说，`render` 决定“写什么”，`responseWriter` 决定“怎么稳妥地写出去”。

## 本章小结

请记住下面三点：

1. Gin 自己包一层 writer，是为了记录状态码、大小和写出状态。
2. `WriteHeader()` 主要是记录，`WriteHeaderNow()` 才是真正发出。
3. 这层封装直接支撑了日志、错误兜底、流式输出和渲染体系。

有了这章的基础，下一章看 `render/` 会更容易理解。

## 把关键源码直接贴出来

这一章建议你先把下面这段代码吃透：

```go
type responseWriter struct {
    http.ResponseWriter
    size   int
    status int
}

func (w *responseWriter) reset(writer http.ResponseWriter) {
    w.ResponseWriter = writer
    w.size = noWritten
    w.status = defaultStatus
}

func (w *responseWriter) WriteHeader(code int) {
    if code > 0 && w.status != code {
        if w.Written() {
            return
        }
        w.status = code
    }
}

func (w *responseWriter) WriteHeaderNow() {
    if !w.Written() {
        w.size = 0
        w.ResponseWriter.WriteHeader(w.status)
    }
}

func (w *responseWriter) Write(data []byte) (n int, err error) {
    w.WriteHeaderNow()
    n, err = w.ResponseWriter.Write(data)
    w.size += n
    return
}
```

## 先用一句最通俗的话概括

Gin 这层 `responseWriter` 干的事情就是：

**在标准库 writer 外面再套一个“记账本”。**

这个记账本至少记两件事：

- 最终状态码是多少
- 一共写出了多少字节

如果没有这层记账，后面的日志、错误兜底、渲染系统都会很难做得漂亮。

## 为什么说 `WriteHeader()` 和 `WriteHeaderNow()` 要分开理解

第一次看源码，最容易混淆的就是这两个函数。

### `WriteHeader(code)` 更像“先记下来”

它的职责是：

- 更新当前准备使用的状态码
- 但暂时不一定真的往底层连接发

所以你可以把它理解成“先记账，不着急出账单”。

### `WriteHeaderNow()` 才是“真的发出去”

它会检查：

- 之前是不是还没真正写过响应

如果还没写，就把当前状态码和 header 真正发到客户端。

所以：

- `WriteHeader()` 是“设置”
- `WriteHeaderNow()` 是“提交”

## 用一个很常见的例子理解“延迟写出”

假设你的 handler 里写：

```go
c.Status(201)
c.JSON(201, gin.H{"ok": true})
```

这时不是第一行一执行，header 就已经飞出去了。  
真正更贴近源码的过程是：

1. 先把状态码记成 201
2. `JSON()` 最后会走到 `Writer.Write(...)`
3. `Write()` 先调用 `WriteHeaderNow()`
4. header 被真正发出
5. body 再被写出
6. `size` 顺手累计

这就是为什么 Gin 能兼顾：

- 让业务代码写起来简单
- 同时在框架层掌控“什么时候真的发出去”

## 再举一个例子：为什么 Logger 能拿到最终状态码

上一章我们讲过 `Logger` 中间件会在 `c.Next()` 之后读取：

- `c.Writer.Status()`
- `c.Writer.Size()`

它之所以拿得到，正是因为 `responseWriter` 自己记住了：

- 当前最终状态码
- 最终 body 大小

如果 Gin 直接裸用标准库 `http.ResponseWriter`，很多时候日志中间件就只能“猜”，没法这么稳定地拿结果。

## 为什么 `Write()` 会先触发 `WriteHeaderNow()`

这符合 HTTP 语义。

一旦你开始写 body，就说明：

- 状态码已经定了
- header 不能再拖了

所以源码里会直接先做：

```go
w.WriteHeaderNow()
```

然后再真正写 body。

通俗说就是：

- 菜一上桌
- 账单信息就不能再悬着不发了

## 再举一个特殊例子：只写状态码，不写 body

比如：

```go
c.Status(204)
```

如果这个请求后面没有写 body，会怎样？

Gin 在收尾阶段仍然可能调用 `WriteHeaderNow()`，保证“虽然没有 body，但状态码和 header 还是得发出去”。

所以别把 `WriteHeaderNow()` 理解成“只有写 body 才会触发”，它也是框架收尾时保证响应正确发出的最后保险。

## 这层封装和 `render` 的关系是什么

把输出链路压缩成一句话，大概是：

```text
Context.JSON()
  -> Context.Render()
  -> render.JSON.Render()
  -> Writer.Write()
  -> responseWriter.WriteHeaderNow()
```

这里分工非常清楚：

- `render` 决定“写什么”
- `responseWriter` 决定“怎么安全、可追踪地写出去”

## 这一章最容易误解的 3 个点

### 误解一：`WriteHeader()` 一调用就立刻把响应头发出去了

不一定。  
Gin 专门包了一层，就是为了把“记录状态码”和“真正发出 header”拆开。

### 误解二：这个文件只是为了日志

不止。  
它同时还服务于：

- 错误兜底
- 渲染系统
- 流式输出
- header 写出时机控制

### 误解三：Gin 包装 writer 就是在替代标准库

也不是。  
它是“增强而不是替代”，所以才会继续兼容：

- `Hijack()`
- `Flush()`
- `Pusher()`

## 这一章读完以后，你应该能复述这句话

> Gin 包装 `http.ResponseWriter` 的核心目的，是在不破坏标准库语义的前提下，额外记录状态码、响应大小和写出状态；`WriteHeader()` 负责先记录，`WriteHeaderNow()` 负责真正写出，这层设计直接支撑了日志、渲染和错误处理。
