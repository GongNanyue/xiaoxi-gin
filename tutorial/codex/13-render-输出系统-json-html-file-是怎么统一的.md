# 第 13 章：`render` 输出系统，Gin 的响应渲染源码是怎么工作的

## 本章目标

这一章不从“怎么用 `c.JSON()`”开始，而是直接回答三个源码层问题：

1. Gin 怎样把 JSON、HTML、XML、文本、二进制这些不同输出统一到一套模型里？
2. `render` 包只负责“格式化输出”，那响应头和状态码到底是谁控制的？
3. `w.Write(...)` 最终为什么会落到 Gin 自己的 `responseWriter.Write(...)`？

建议这一章和上一章 [`12-responsewriter-与响应写出机制.md`](./12-responsewriter-%E4%B8%8E%E5%93%8D%E5%BA%94%E5%86%99%E5%87%BA%E6%9C%BA%E5%88%B6.md) 连着看。

本章主要对应这些源码：

- [`context.go`](../../context.go)
- [`render/render.go`](../../render/render.go)
- [`render/json.go`](../../render/json.go)
- [`render/html.go`](../../render/html.go)
- [`render/data.go`](../../render/data.go)
- [`render/reader.go`](../../render/reader.go)
- [`response_writer.go`](../../response_writer.go)
- [`gin.go`](../../gin.go)

## 先记住一句总纲

Gin 的响应渲染可以概括成一句话：

**`Context` 负责统一入口和 HTTP 语义，`render` 包负责具体格式化输出，`responseWriter` 负责把结果稳妥地写到底层 `net/http`。**

拆开看就是三层：

```text
Context.*
  -> Context.Render(code, renderer)
  -> render.Render.Render(w)
  -> gin.responseWriter.Write(...)
  -> net/http.ResponseWriter.Write(...)
```

这三层的职责边界很清楚：

- `Context` 决定“这次响应应该怎样发”
- `render` 决定“这份数据应该怎么编码”
- `responseWriter` 决定“header 和 body 什么时候真正落下去”

## 第一层：`Context` 提供统一入口

在业务代码里你最常写的是这些方法：

```go
c.JSON(200, obj)
c.HTML(200, "index.tmpl", data)
c.XML(200, obj)
c.String(200, "ok")
```

这些方法看起来完全不同，但在 [`context.go`](../../context.go) 里会被统一收束。

例如：

- `JSON()` 会调用 `c.Render(code, render.JSON{Data: obj})`
- `IndentedJSON()` 会调用 `c.Render(code, render.IndentedJSON{Data: obj})`
- `SecureJSON()` 会调用 `c.Render(code, render.SecureJSON{Prefix: ..., Data: obj})`
- `XML()` 会调用 `c.Render(code, render.XML{Data: obj})`

这里最关键的是统一出口 [`Context.Render()`](../../context.go)：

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

这个函数只有一小段，但几乎把 Gin 渲染系统的骨架全定下来了。

### `Context.Render()` 实际做了什么

它固定做三件事：

1. 先记录状态码：`c.Status(code)`
2. 统一处理“不允许 body 的状态码”
3. 调具体 renderer 的 `Render(w)`

也就是说，Gin 没有把“状态码控制”和“数据编码”混在同一个对象里，而是分成：

- `Context` 处理 HTTP 协议层语义
- `render.*` 处理格式化输出

这是个很干净的分层。

### `bodyAllowedForStatus()` 为什么重要

在 [`context.go`](../../context.go) 里，Gin 自己复制了一份标准库的 `bodyAllowedForStatus()` 逻辑。

它会拦住这些状态码写 body：

- `1xx`
- `204 No Content`
- `304 Not Modified`

这说明一件很重要的事：

**Gin 的 render 层不是“无脑把东西写出去”，而是先由 `Context.Render()` 守住 HTTP 语义。**

如果状态码不允许 body，Gin 只会：

1. 让 renderer 写 `Content-Type`
2. 立即 `WriteHeaderNow()`
3. 不再调用 `r.Render(w)`

所以这个分支其实是在说：

**renderer 只负责“怎么写”，至于“该不该写 body”，框架入口先裁决。**

## 第二层：`render.Render` 是统一抽象

在 [`render/render.go`](../../render/render.go) 里，核心接口非常短：

```go
type Render interface {
    Render(http.ResponseWriter) error
    WriteContentType(w http.ResponseWriter)
}
```

这两个方法刚好对应响应输出里的两个动作：

1. 设置 `Content-Type`
2. 把具体内容写到 `http.ResponseWriter`

换句话说，Gin 认为“渲染响应”并不神秘，无非就是：

- 先告诉客户端这是什么内容
- 再把内容本身写出去

这个抽象很小，但收益非常大：

- `Context.Render()` 可以对所有格式一视同仁
- 每种具体输出格式都能独立实现自己的编码逻辑
- 扩展点非常自然，只要实现这个接口就能接入

### `writeContentType()` 这个小函数很有代表性

同一个文件里还有个不起眼但很关键的辅助函数：

```go
func writeContentType(w http.ResponseWriter, value []string) {
    header := w.Header()
    if val := header["Content-Type"]; len(val) == 0 {
        header["Content-Type"] = value
    }
}
```

它体现了 Gin 的一个设计偏好：

**如果调用方已经手动设置过 `Content-Type`，render 层默认不覆盖。**

所以 `WriteContentType()` 的职责更准确地说是：

- 保证有一个合理默认值
- 但尽量不抢夺上层已经明确设置的 header

## 第三层：不同 renderer 只是同一接口的不同实现

理解了接口以后，再看 `render/` 目录就会顺很多。

这些文件表面上很多，实际上都是同一个套路：

- 先写 `Content-Type`
- 再把数据编码到 `w`

### JSON：最典型的一组实现

[`render/json.go`](../../render/json.go) 是最值得精读的文件，因为它既展示了最常见路径，也展示了 Gin 怎样用一个抽象容纳多种变体。

#### 普通 `JSON`

```go
func (r JSON) Render(w http.ResponseWriter) error {
    return WriteJSON(w, r.Data)
}
```

真正干活的是 `WriteJSON()`：

```go
func WriteJSON(w http.ResponseWriter, obj any) error {
    writeContentType(w, jsonContentType)
    jsonBytes, err := json.API.Marshal(obj)
    if err != nil {
        return err
    }
    _, err = w.Write(jsonBytes)
    return err
}
```

这里要注意三件事：

1. JSON renderer 本身并不关心状态码
2. 它只负责 `Marshal`
3. 最后直接 `w.Write(jsonBytes)`

这也解释了为什么你在业务里调用的是 `c.JSON()`，但真正触发 `Write()` 的地方在 `render/json.go`。

#### `IndentedJSON`

和普通 JSON 唯一核心区别是改成了 `MarshalIndent()`。  
因此它的语义不是“另一套渲染系统”，而只是“同一抽象下的另一种编码策略”。

#### `SecureJSON`

它会先序列化，然后判断结果是不是数组：

- 如果是数组，就先写安全前缀
- 再写 JSON 内容

这说明 `Render(w)` 可以包含多段写出，而不要求一定是“一次 marshal，一次 write”。

#### `JsonpJSON`

它也是先 marshal 数据，再按：

```text
callback(json);
```

的形式拼装输出。  
这里还能看到 Gin 在 callback 上用了 `template.JSEscapeString()`，说明它不仅是在做字符串拼接，也在守基本安全边界。

#### `AsciiJSON`

它先 marshal 成 JSON，再把非 ASCII 字符转成 `\uXXXX`。  
这不是另一种协议，只是另一种“输出字节序列的变形方式”。

#### `PureJSON`

它不走 `Marshal()`，而是创建 encoder：

```go
encoder := json.API.NewEncoder(w)
encoder.SetEscapeHTML(false)
return encoder.Encode(r.Data)
```

这个实现最能说明一件事：

**`render.Render` 不要求所有 renderer 都先拿到完整字节切片。**  
只要最后能把数据写到 `w`，无论你是 `Marshal()`、`Encode()` 还是 `io.Copy()`，都符合这个抽象。

### HTML：单独多了一层 `HTMLRender`

HTML 是 `render` 里最特殊的一支，因为它除了“怎么渲染”，还涉及“模板从哪里来、何时加载”。

在 [`render/html.go`](../../render/html.go) 里，Gin 定义了另一个接口：

```go
type HTMLRender interface {
    Instance(string, any) Render
}
```

它不是直接渲染，而是先根据模板名和数据，生成一个实现了 `Render` 接口的实例。

这就是 `Context.HTML()` 的工作方式：

```go
func (c *Context) HTML(code int, name string, obj any) {
    instance := c.engine.HTMLRender.Instance(name, obj)
    c.Render(code, instance)
}
```

所以 HTML 的链路是：

```text
Context.HTML()
  -> engine.HTMLRender.Instance(name, data)
  -> Context.Render(code, instance)
  -> HTML.Render(w)
```

#### 为什么要拆成 `HTMLRender` 和 `HTML`

因为 HTML 场景里有两个阶段：

1. 准备模板对象
2. 执行模板写响应

Gin 把这两个阶段拆开以后，就能很自然地支持两种模式：

- `HTMLProduction`
- `HTMLDebug`

#### `HTMLProduction`

`HTMLProduction.Instance()` 只是把已经准备好的 `*template.Template` 包成一个 `HTML` renderer。

这意味着：

- 模板解析已经完成
- 请求阶段只做执行

这显然更适合生产环境。

#### `HTMLDebug`

`HTMLDebug.Instance()` 会先调用 `loadTemplate()`，再返回 `HTML` renderer。

而 `loadTemplate()` 每次都会重新：

- `ParseFiles`
- `ParseGlob`
- 或 `ParseFS`

这意味着：

- 改模板后不用重启就能生效
- 但每次请求都要重新解析模板

这就是开发体验和生产性能之间的典型取舍。

#### `Engine` 是怎么决定用哪种 HTML renderer 的

在 [`gin.go`](../../gin.go) 里：

- `LoadHTMLGlob()`
- `LoadHTMLFiles()`
- `LoadHTMLFS()`
- `SetHTMLTemplate()`

共同负责 HTML renderer 的配置。

关键逻辑是：

- 如果当前是 debug 模式，`Engine.HTMLRender` 被设置为 `render.HTMLDebug`
- 否则设置为 `render.HTMLProduction`

这就是为什么 Gin 的 HTML 渲染看起来只是一个 `c.HTML()`，但底层行为会随运行模式变化。

#### 真正执行模板的是 `HTML.Render()`

最后落地的地方依然是 `render.HTML.Render(w)`：

```go
func (r HTML) Render(w http.ResponseWriter) error {
    r.WriteContentType(w)

    if r.Name == "" {
        return r.Template.Execute(w, r.Data)
    }
    return r.Template.ExecuteTemplate(w, r.Name, r.Data)
}
```

注意这里没有显式调用 `w.Write(...)`，因为：

- `template.Execute()` 内部自己会往 `w` 写内容

所以 HTML 渲染和 JSON 渲染的差别不在主干，而在“最后由谁触发写操作”：

- JSON：renderer 自己调用 `w.Write(...)`
- HTML：模板执行过程中调用 `w.Write(...)`

但两者最终都会回到同一个 `responseWriter`。

### XML、String、Data、Reader：都很直白

理解了 JSON 和 HTML，剩下几个主要 renderer 就很好看了。

#### `XML`

[`render/xml.go`](../../render/xml.go)：

- 写 `application/xml; charset=utf-8`
- `xml.NewEncoder(w).Encode(r.Data)`

#### `String`

[`render/text.go`](../../render/text.go)：

- 写 `text/plain; charset=utf-8`
- 如果有参数，走 `fmt.Fprintf(w, format, data...)`
- 否则直接写原始字符串

这里说明 renderer 不一定只面向结构体序列化，它也可以只是一个“文本输出策略对象”。

#### `Data`

[`render/data.go`](../../render/data.go)：

- 写自定义 `Content-Type`
- 如果有数据，补 `Content-Length`
- 直接 `w.Write(r.Data)`

它是最朴素的“字节数组 renderer”。

#### `Reader`

[`render/reader.go`](../../render/reader.go)：

- 写 `Content-Type`
- 按需补 `Content-Length`
- 把自定义 header 合并进去
- 最后 `io.Copy(w, r.Reader)`

这个实现非常有代表性，因为它说明：

**Gin 的 render 抽象不仅支持“先组完整数据再输出”，也支持边读边写的流式路径。**

所以 `render` 包的统一性，不是“所有类型都长得一样”，而是“所有类型都服从同一个出口契约”。

## `w.Write(...)` 最终为什么会走到 Gin 自己的 `responseWriter.Write(...)`

这是很多人第一次看 Gin render 源码时最容易卡住的地方。

答案其实不复杂：

- `Context.Render()` 调用的是 `r.Render(c.Writer)`
- 这里传进去的不是裸的 `http.ResponseWriter`
- 而是 Gin 自己包装过的 `c.Writer`

这层包装定义在 [`response_writer.go`](../../response_writer.go)：

```go
type responseWriter struct {
    http.ResponseWriter
    size   int
    status int
}
```

所以当 JSON renderer 里执行：

```go
w.Write(jsonBytes)
```

实际进入的是 Gin 的：

```go
func (w *responseWriter) Write(data []byte) (n int, err error) {
    w.WriteHeaderNow()
    n, err = w.ResponseWriter.Write(data)
    w.size += n
    return
}
```

### 这意味着什么

这意味着 renderer 并没有绕过 Gin，而是始终经过 Gin 的响应写出控制层。

于是 Gin 就能统一做到这些事：

- 在第一次写 body 前先把 header 真正发出去
- 记录最终状态码
- 记录 body 大小
- 让日志、中间件、错误处理都能读到一致状态

所以更准确的理解应该是：

- `render` 决定写什么
- `responseWriter` 决定怎么安全、完整、可观测地写出去

### `WriteHeader()` 和 `WriteHeaderNow()` 在渲染链路里的位置

这条链路里还有一个非常关键的细节：

- `Context.Render()` 先调用 `c.Status(code)`
- `c.Status(code)` 最终会设置 writer 当前状态码
- 但这时 header 还没真正发出去

只有两种典型情况会真正下发 header：

1. `Context.Render()` 发现这个状态码不允许 body，于是显式 `WriteHeaderNow()`
2. renderer 在写 body 时触发 `responseWriter.Write()`，而它内部先调用 `WriteHeaderNow()`

因此，Gin 的渲染流程不是：

```text
先立刻写状态码，再写 body
```

而是：

```text
先记录状态码
  -> 在合适时机真正发 header
  -> 再写 body
```

这种延迟写头的设计，正是 Gin 能兼顾灵活性和一致性的原因之一。

## 从 `c.JSON()` 到网络写出的完整调用链

把前面的内容连起来，普通 JSON 响应的路径可以写成：

```text
handler
  -> c.JSON(200, data)
  -> c.Render(200, render.JSON{Data: data})
  -> c.Status(200)
  -> render.JSON.Render(c.Writer)
  -> WriteJSON(c.Writer, data)
  -> c.Writer.Write(jsonBytes)
  -> responseWriter.Write(jsonBytes)
  -> responseWriter.WriteHeaderNow()
  -> underlying net/http writer.WriteHeader(200)
  -> underlying net/http writer.Write(jsonBytes)
```

HTML 的链路则是：

```text
handler
  -> c.HTML(200, "index.tmpl", data)
  -> engine.HTMLRender.Instance("index.tmpl", data)
  -> c.Render(200, htmlRenderer)
  -> c.Status(200)
  -> htmlRenderer.Render(c.Writer)
  -> template.ExecuteTemplate(c.Writer, ...)
  -> c.Writer.Write(...)
  -> responseWriter.Write(...)
```

这两条链路说明，Gin 的 render 统一性并不是“所有格式的最后一行代码都一样”，而是：

**它们都通过 `Context.Render()` 进入，并都以 `c.Writer` 为最终写出口。**

## 为什么这个设计很适合框架

如果站在框架作者角度，这套设计有几个很实际的好处。

### 1. API 很丰富，但核心主干很短

对外可以提供很多快捷方法：

- `JSON`
- `PureJSON`
- `XML`
- `YAML`
- `HTML`
- `Data`
- `Reader`

但内部主干依然只有：

- `Context.Render()`
- `render.Render`

这让扩展能力和内部复杂度之间保持了很好的平衡。

### 2. HTTP 语义和数据编码被拆开了

`Context.Render()` 处理：

- 状态码
- body 允许性
- 错误记录

具体 renderer 处理：

- `Content-Type`
- 编码逻辑
- 写出策略

这让职责划分很清楚，也避免每个 renderer 都去重复处理 HTTP 细节。

### 3. 对 HTML 这种特殊场景也能自然扩展

普通 `Render` 接口已经够统一。  
但 HTML 需要模板装载策略，于是 Gin 额外加了 `HTMLRender` 做工厂层。

这不是把抽象搞复杂，而是把特殊性隔离在真正特殊的地方。

### 4. 所有输出路径都能接入统一 writer 观测层

无论最后是：

- `w.Write([]byte)`
- `encoder.Encode(obj)`
- `template.Execute(w, data)`
- `io.Copy(w, reader)`

只要写入目标是 `c.Writer`，Gin 就能统一感知：

- 是否已经写出
- 最终状态码
- body 大小

这对日志、中间件、错误处理都很关键。

## 看 `render_test.go` 时应该带着哪些问题

如果你读到这里已经理解主干，下一步建议对照 [`render/render_test.go`](../../render/render_test.go) 去验证行为。

尤其适合带着这些问题去看：

- `Content-Type` 什么时候设置，什么时候不会覆盖已有值？
- `SecureJSON` 什么时候加前缀？
- `PureJSON` 和 `JSON` 在输出上到底差在哪？
- HTML debug renderer 是否真的会重新加载模板？
- `Reader` 渲染器是否会补 `Content-Length` 和附加 headers？

测试文件的价值不是“再看一遍源码”，而是把行为边界钉死。

## 本章小结

请记住下面五句话：

1. `Context.Render()` 是 Gin 所有响应渲染的统一入口。
2. `render.Render` 只抽象两件事：写 `Content-Type`，写内容本身。
3. `Context` 负责 HTTP 语义，renderer 负责编码策略，`responseWriter` 负责真正写出。
4. HTML 之所以单独多一层 `HTMLRender`，是因为它同时涉及模板装载和模板执行。
5. 你在 `render/*.go` 里看到的 `w.Write(...)`，最终大多都会进入 Gin 的 `responseWriter.Write(...)`。

如果你能把下面这张图和源码一一对应起来，这一章就算真正读通了：

```text
Context.JSON / HTML / XML / String
  -> Context.Render(code, renderer)
      -> Status(code)
      -> bodyAllowedForStatus(code) ?
      -> renderer.Render(c.Writer)
          -> WriteContentType(w)
          -> encode / execute / io.Copy / w.Write(...)
              -> gin.responseWriter.Write(...)
                  -> WriteHeaderNow()
                  -> net/http.ResponseWriter.Write(...)
```

下一章进入输入侧：[`14-binding-输入系统-请求数据怎么进结构体.md`](./14-binding-%E8%BE%93%E5%85%A5%E7%B3%BB%E7%BB%9F-%E8%AF%B7%E6%B1%82%E6%95%B0%E6%8D%AE%E6%80%8E%E4%B9%88%E8%BF%9B%E7%BB%93%E6%9E%84%E4%BD%93.md)。
