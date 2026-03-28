# 第四章：Context 上下文 - Gin 的灵魂

## 为什么说 Context 是灵魂?

看看这个函数签名:

```go
type HandlerFunc func(*Context)
```

Gin 中所有的 handler 和中间件，参数都只有一个: `*Context`。
它是唯一贯穿整个请求处理流程的对象，承担了六大职责:

```
                        Context
                     ┌─────────────┐
          请求数据 ──>│  读取输入    │──> Param/Query/PostForm/Bind
                     │  流程控制    │──> Next/Abort/IsAborted
                     │  数据传递    │──> Set/Get (中间件之间共享数据)
                     │  响应输出    │──> JSON/HTML/XML/String/File
                     │  错误管理    │──> Error/Errors
                     │  元信息      │──> ClientIP/ContentType/FullPath
                     └─────────────┘
```

## Context 的结构

```go
// context.go:61
type Context struct {
    // --- 请求与响应 ---
    writermem responseWriter      // 响应写入器（内嵌的值，避免指针逃逸）
    Request   *http.Request       // 原始 HTTP 请求
    Writer    ResponseWriter      // 包装后的响应写入器

    // --- 路由信息 ---
    Params   Params               // URL 路径参数 [{Key:"id", Value:"42"}]
    handlers HandlersChain        // 当前路由的中间件链
    index    int8                 // 当前执行到第几个中间件
    fullPath string               // 匹配的路由模板 "/users/:id"

    // --- 引擎引用 ---
    engine       *Engine
    params       *Params          // 预分配的参数切片（性能优化）
    skippedNodes *[]skippedNode   // 路由回溯用的跳过节点

    // --- 数据共享 ---
    mu   sync.RWMutex             // 保护 Keys 的读写锁
    Keys map[any]any              // 在中间件之间传递数据

    // --- 错误收集 ---
    Errors errorMsgs              // 请求处理过程中的错误列表

    // --- 缓存 ---
    queryCache url.Values         // Query 参数缓存
    formCache  url.Values         // 表单参数缓存

    // --- Cookie ---
    sameSite http.SameSite
}
```

接下来按六大职责逐一解析。

---

## 一、读取输入数据

Context 提供了丰富的方法来读取请求数据:

### 1.1 路径参数 - Param

```go
// 路由: /users/:id
// 请求: /users/42

id := c.Param("id")  // → "42"
```

内部实现就是遍历 `c.Params` 切片（`context.go:503`）:

```go
func (c *Context) Param(key string) string {
    return c.Params.ByName(key)
}

func (ps Params) ByName(name string) string {
    for _, entry := range ps {
        if entry.Key == name {
            return entry.Value
        }
    }
    return ""
}
```

### 1.2 查询参数 - Query

```go
// 请求: /search?q=gin&page=2

q := c.Query("q")                    // → "gin"
page := c.DefaultQuery("page", "1")  // → "2"
missing := c.Query("missing")        // → ""
```

内部使用了**懒加载缓存**（`context.go:568`）:

```go
func (c *Context) initQueryCache() {
    if c.queryCache == nil {          // 第一次访问时才解析
        c.queryCache = c.Request.URL.Query()
    }
}

func (c *Context) GetQuery(key string) (string, bool) {
    c.initQueryCache()                // 确保缓存已初始化
    values, ok := c.queryCache[key]
    if ok {
        return values[0], ok
    }
    return "", false
}
```

为什么用缓存? 因为 `URL.Query()` 每次调用都会解析整个 query string，
而一个请求可能多次调用 `c.Query()`，缓存避免了重复解析。

### 1.3 表单数据 - PostForm

```go
name := c.PostForm("name")
age := c.DefaultPostForm("age", "0")
```

同样有懒加载缓存机制。

### 1.4 文件上传

```go
file, _ := c.FormFile("avatar")
c.SaveUploadedFile(file, "/uploads/avatar.png")
```

---

## 二、流程控制

### 2.1 Next() - 继续执行

在中间件中调用 `c.Next()` 会暂停当前中间件，先执行后续的中间件，
等它们都执行完再回来继续（详见第三章）。

### 2.2 Abort() - 终止执行

```go
func (c *Context) Abort() {
    c.index = abortIndex  // 63
}

func (c *Context) AbortWithStatus(code int) {
    c.Status(code)
    c.Writer.WriteHeaderNow()
    c.Abort()
}

func (c *Context) AbortWithStatusJSON(code int, jsonObj any) {
    c.Abort()
    c.JSON(code, jsonObj)
}
```

三种 Abort 变体:
- `Abort()`: 只是停止链，不写响应
- `AbortWithStatus(401)`: 停止链 + 设置状态码
- `AbortWithStatusJSON(403, ...)`: 停止链 + 返回 JSON 响应

### 2.3 IsAborted() - 检查是否被中止

```go
func (c *Context) IsAborted() bool {
    return c.index >= abortIndex  // index >= 63?
}
```

---

## 三、数据传递 - Set/Get

中间件之间经常需要共享数据。比如认证中间件验证 token 后，
需要把用户信息传给后续的业务 handler。

```go
// 认证中间件
func Auth() gin.HandlerFunc {
    return func(c *gin.Context) {
        user := validateToken(c.GetHeader("Authorization"))
        c.Set("currentUser", user)  // 存入 Context
        c.Next()
    }
}

// 业务 handler
func GetProfile(c *gin.Context) {
    user := c.MustGet("currentUser").(User)  // 从 Context 取出
    c.JSON(200, user)
}
```

实现很简单，就是一个带读写锁的 map（`context.go:276`）:

```go
func (c *Context) Set(key any, value any) {
    c.mu.Lock()
    defer c.mu.Unlock()
    if c.Keys == nil {
        c.Keys = make(map[any]any)  // 懒初始化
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

**为什么要加锁?** 因为 Context 可以通过 `c.Copy()` 传递给 goroutine，
多个 goroutine 可能同时读写 Keys。

**为什么 Keys 是懒初始化的?** 不是每个请求都需要 Set/Get，
如果每次创建 Context 都初始化 map，浪费内存和 CPU。

Gin 还提供了类型安全的 Get 方法:

```go
func (c *Context) GetString(key any) string {
    return getTyped[string](c, key)      // Go 泛型!
}

func getTyped[T any](c *Context, key any) (res T) {
    if val, ok := c.Get(key); ok && val != nil {
        res, _ = val.(T)                 // 类型断言
    }
    return
}
```

---

## 四、响应输出

Context 提供了多种响应方式:

```go
// JSON 响应
c.JSON(200, gin.H{"message": "hello"})

// XML 响应
c.XML(200, data)

// HTML 模板渲染
c.HTML(200, "index.html", gin.H{"title": "Home"})

// 纯文本
c.String(200, "Hello %s", name)

// 文件下载
c.File("/path/to/file.pdf")

// 重定向
c.Redirect(302, "/login")

// Server-Sent Events (SSE)
c.SSEvent("message", data)
```

所有响应方式都汇聚到同一个方法 -- `c.Render()`（`context.go:1152`）:

```go
func (c *Context) Render(code int, r render.Render) {
    c.Status(code)                      // 设置状态码

    if !bodyAllowedForStatus(code) {    // 204/304 等不能有响应体
        r.WriteContentType(c.Writer)
        c.Writer.WriteHeaderNow()
        return
    }

    if err := r.Render(c.Writer); err != nil {  // 调用具体的渲染器
        _ = c.Error(err)
        c.Abort()
    }
}
```

比如 `c.JSON(200, data)` 实际上是:

```go
func (c *Context) JSON(code int, obj any) {
    c.Render(code, render.JSON{Data: obj})
    // render.JSON 会:
    // 1. 设置 Content-Type: application/json
    // 2. 把 obj 序列化为 JSON
    // 3. 写入 ResponseWriter
}
```

---

## 五、错误管理

```go
// 在 handler 中收集错误
func GetUser(c *gin.Context) {
    user, err := db.FindUser(id)
    if err != nil {
        c.Error(err)  // 不会立即返回，只是收集
    }
    // ... 可以继续收集更多错误

    if len(c.Errors) > 0 {
        c.JSON(500, c.Errors)
    }
}
```

`c.Error()` 的实现（`context.go:252`）:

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
            Type: ErrorTypePrivate,  // 默认是私有错误
        }
    }
    c.Errors = append(c.Errors, parsedError)
    return parsedError
}
```

错误分为两种类型:
- `ErrorTypePrivate`: 内部错误，不应暴露给客户端
- `ErrorTypePublic`: 可以安全返回给客户端的错误

---

## 六、Context 的安全复制

如果你需要在 goroutine 中使用 Context（比如异步任务），**必须使用 Copy()**:

```go
func AsyncHandler(c *gin.Context) {
    cp := c.Copy()  // 必须复制!
    go func() {
        // 在 goroutine 中使用 cp 而不是 c
        log.Println(cp.Request.URL.Path)
    }()
    c.JSON(200, gin.H{"status": "processing"})
}
```

为什么? 因为原始 Context 在请求结束后会被 `pool.Put()` 放回对象池，
下一个请求会复用它。如果 goroutine 还在用原始 Context，数据就会错乱!

`Copy()` 的实现（`context.go:122`）:

```go
func (c *Context) Copy() *Context {
    cp := Context{
        writermem: c.writermem,
        Request:   c.Request,
        engine:    c.engine,
    }
    cp.writermem.ResponseWriter = nil  // 不能在异步中写响应!
    cp.Writer = &cp.writermem
    cp.index = abortIndex              // 防止调用 Next()
    cp.handlers = nil
    cp.Keys = maps.Clone(c.Keys)      // 深拷贝 Keys
    cp.Params = make([]Param, len(c.Params))
    copy(cp.Params, c.Params)          // 深拷贝 Params
    return &cp
}
```

注意:
- `ResponseWriter` 被设为 nil → 异步中不能写响应
- `index` 被设为 abortIndex → 不能调用 `Next()`
- `Keys` 和 `Params` 都做了深拷贝 → 互不干扰

---

## 小结: Context 能力全览

| 能力分类 | 方法 | 说明 |
|---------|------|------|
| 路径参数 | `Param(key)` | 获取 URL 路径参数 |
| 查询参数 | `Query(key)` `DefaultQuery(key, default)` | 获取 URL 查询参数 |
| 表单数据 | `PostForm(key)` `FormFile(name)` | 获取 POST 表单/文件 |
| 数据绑定 | `ShouldBindJSON(&obj)` `Bind(&obj)` | 自动解析请求到结构体 |
| 流程控制 | `Next()` `Abort()` `IsAborted()` | 控制中间件执行流程 |
| 数据传递 | `Set(k,v)` `Get(k)` `MustGet(k)` | 中间件间传递数据 |
| JSON响应 | `JSON(code, obj)` `PureJSON()` | 返回 JSON |
| 其他响应 | `HTML()` `XML()` `String()` `File()` | 多种响应格式 |
| 错误管理 | `Error(err)` `Errors` | 收集和查询错误 |
| 请求信息 | `ClientIP()` `ContentType()` `FullPath()` | 请求元信息 |
| Cookie | `Cookie(name)` `SetCookie(...)` | Cookie 操作 |
| 安全复制 | `Copy()` | 用于 goroutine |

---

> 中间件机制是 Gin 最强大的特性之一，让我们深入了解它。
> 请继续阅读 [05-中间件机制](./05-中间件机制.md)
