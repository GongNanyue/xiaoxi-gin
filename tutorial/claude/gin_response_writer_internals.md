# Gin 源码解析：ResponseWriter 包装机制

> 源文件：`gin/response_writer.go`

---

## 一、为什么需要包装 `http.ResponseWriter`？

Go 标准库的 `http.ResponseWriter` 接口只提供了最基础的三个方法：

```go
type ResponseWriter interface {
    Header() http.Header
    Write([]byte) (int, error)
    WriteHeader(statusCode int)
}
```

这个极简设计存在几个典型痛点：

| 问题 | 原因 |
|------|------|
| 无法知道响应是否已写入 | 没有写入状态标志 |
| 无法获取已写入的字节数 | 没有 size 追踪 |
| 无法获取当前状态码 | `WriteHeader` 一调就提交，无法回读 |
| `WriteHeader` 与 `Write` 耦合混乱 | 先调 `Write` 会隐式触发状态码 200 |

**Gin 的解法**：用包装器（wrapper）在原始 `ResponseWriter` 外面加一层，拦截关键调用，补充缺失的状态追踪能力。

---

## 二、接口定义：`ResponseWriter`

```go
// gin/response_writer.go:22-47
type ResponseWriter interface {
    http.ResponseWriter   // 继承标准接口
    http.Hijacker         // WebSocket 连接劫持
    http.Flusher          // SSE / 流式响应刷新
    http.CloseNotifier    // 检测客户端断开（已废弃但保留）

    Status() int          // 读取当前状态码（写入前也可读）
    Size() int            // 已写入 body 的字节数
    WriteString(string) (int, error)
    Written() bool        // body 是否已经开始写入
    WriteHeaderNow()      // 强制立即提交响应头
    Pusher() http.Pusher  // HTTP/2 Server Push
}
```

**设计亮点**：`ResponseWriter` 是一个**聚合接口**，把标准库里分散在 4 个接口的能力（`ResponseWriter` / `Hijacker` / `Flusher` / `CloseNotifier`）以及 Gin 自己的扩展统一暴露给中间件层。

---

## 三、具体实现：`responseWriter` 结构体

```go
// gin/response_writer.go:49-53
type responseWriter struct {
    http.ResponseWriter   // 嵌入原始 writer（组合，非继承）
    size   int            // 已写字节数，-1 表示"尚未写入"
    status int            // 计划写入的状态码
}
```

### 3.1 两个关键哨兵值

```go
const (
    noWritten     = -1             // size 初始值，表示"body 未写"
    defaultStatus = http.StatusOK  // status 初始值 = 200
)
```

`size == -1` 是唯一的"未写入"标志，`Written()` 就靠它判断：

```go
// gin/response_writer.go:106-108
func (w *responseWriter) Written() bool {
    return w.size != noWritten
}
```

### 3.2 状态码的"延迟提交"策略

```go
// gin/response_writer.go:67-75
func (w *responseWriter) WriteHeader(code int) {
    if code > 0 && w.status != code {
        if w.Written() {
            debugPrint("[WARNING] Headers were already written. ...")
            return
        }
        w.status = code  // 只记录，不提交！
    }
}
```

```go
// gin/response_writer.go:77-82
func (w *responseWriter) WriteHeaderNow() {
    if !w.Written() {
        w.size = 0                              // 标记为"已写入头"
        w.ResponseWriter.WriteHeader(w.status) // 真正提交给底层
    }
}
```

**关键设计**：`WriteHeader` 只改 `w.status`，不立即调用底层；`WriteHeaderNow` 才真正提交。

这让 Gin 能够在 handler 的任意时间点随意修改状态码（例如先调 `c.Status(201)` 再调 `c.Status(404)`），直到第一次 `Write` 时才锁定。

### 3.3 `Write` 触发隐式提交

```go
// gin/response_writer.go:84-89
func (w *responseWriter) Write(data []byte) (n int, err error) {
    w.WriteHeaderNow()                       // 先确保头已提交
    n, err = w.ResponseWriter.Write(data)    // 委托给底层
    w.size += n                              // 累加已写字节数
    return
}
```

写 body 之前必须先提交头部，`WriteHeaderNow()` 保证幂等（多次调用安全）。

---

## 四、状态机视图

```
┌──────────────────────────────────────────────────────┐
│               responseWriter 状态机                   │
│                                                       │
│  初始状态:  size = -1 (noWritten),  status = 200      │
│                                                       │
│  c.Status(404)                                        │
│    └─► WriteHeader(404): status = 404                 │
│                       size 仍为 -1                    │
│                                                       │
│  c.JSON(200, data) / c.String(...) / Write(...)       │
│    └─► WriteHeaderNow(): size = 0,                    │
│                          底层 WriteHeader(status) 调用 │
│    └─► ResponseWriter.Write(data): size += n          │
│                                                       │
│  Written() == true  ──►  WriteHeader 再调警告并忽略   │
└──────────────────────────────────────────────────────┘
```

---

## 五、`reset` 与对象复用

```go
// gin/response_writer.go:61-65
func (w *responseWriter) reset(writer http.ResponseWriter) {
    w.ResponseWriter = writer
    w.size = noWritten     // 重置为"未写入"
    w.status = defaultStatus
}
```

Gin 使用 `sync.Pool` 复用 `Context`（及其内嵌的 `responseWriter`）。每次请求开始时，`reset` 把结构体归零，避免上一个请求的状态污染当前请求。

---

## 六、`Hijack`：WebSocket 支持

```go
// gin/response_writer.go:111-121
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
    // body 已有数据时，拒绝 Hijack
    if w.size > 0 {
        return nil, nil, errHijackAlreadyWritten
    }
    // 仅写了头（size == 0），允许 Hijack，但 size 归 0
    if w.size < 0 {
        w.size = 0
    }
    return w.ResponseWriter.(http.Hijacker).Hijack()
}
```

**三种状态下的 Hijack 行为**：

| `size` | 含义 | Hijack 结果 |
|--------|------|------------|
| `-1` | 头、body 都未写 | ✅ 允许（size 置 0） |
| `0` | 头已写，body 未写 | ✅ 允许 |
| `> 0` | body 已写 | ❌ 错误：already written |

---

## 七、`Flush` 与 `Pusher`：可选能力的安全降级

```go
// gin/response_writer.go:129-133
func (w *responseWriter) Flush() {
    w.WriteHeaderNow()  // 先提交头
    if f, ok := w.ResponseWriter.(http.Flusher); ok {
        f.Flush()       // 底层支持才调用，否则静默忽略
    }
}

// gin/response_writer.go:136-141
func (w *responseWriter) Pusher() (pusher http.Pusher) {
    if pusher, ok := w.ResponseWriter.(http.Pusher); ok {
        return pusher
    }
    return nil          // 不支持 HTTP/2 Push 时返回 nil
}
```

**模式**：先类型断言，失败就优雅降级，不 panic。这是 Go 接口组合的标准用法。

---

## 八、`Unwrap`：调试与中间件探测

```go
// gin/response_writer.go:57-59
func (w *responseWriter) Unwrap() http.ResponseWriter {
    return w.ResponseWriter
}
```

`Unwrap` 让外部工具（如测试框架、APM 中间件）能剥开 Gin 的包装，拿到底层的原始 `http.ResponseWriter`。

类比 `errors.Unwrap`，这正是**洋葱模型**中"透视内层"的标准惯用法（Go 1.20+ 的 `http.ResponseController` 就依赖该约定）。

---

## 九、接口合规性验证

```go
// gin/response_writer.go:55
var _ ResponseWriter = (*responseWriter)(nil)
```

这一行在**编译期**断言 `*responseWriter` 完整实现了 `ResponseWriter` 接口。如果漏实现任何方法，编译立即报错，而不是等到运行时 panic。

---

## 十、完整调用链示意

```
c.JSON(200, obj)
    │
    ▼
render.JSON.Render(c.Writer)           // c.Writer 是 gin.ResponseWriter
    │
    ├─► c.Writer.WriteHeader(200)      // 记录 status = 200（不提交）
    │
    └─► c.Writer.Write(jsonBytes)
            │
            ├─► WriteHeaderNow()       // 真正提交 HTTP 200 头
            │       └─► 底层 ResponseWriter.WriteHeader(200)
            │
            └─► 底层 ResponseWriter.Write(jsonBytes)
                    size += len(jsonBytes)
```

---

## 十一、小结

| 设计点 | 实现方式 |
|--------|---------|
| 状态码延迟提交 | `WriteHeader` 只存，`WriteHeaderNow` 才发 |
| 写入状态追踪 | `size = -1` 哨兵值 + `Written()` 方法 |
| 对象复用 | `reset()` 配合 `sync.Pool` |
| WebSocket 支持 | `Hijack` + 三段式状态检查 |
| 可选能力降级 | 类型断言 + 静默忽略 |
| 编译期安全 | `var _ ResponseWriter = (*responseWriter)(nil)` |
| 内层透视 | `Unwrap()` 方法 |
