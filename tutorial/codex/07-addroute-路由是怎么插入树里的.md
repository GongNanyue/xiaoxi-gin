# 第 07 章：`addRoute()`，路由是怎么插入树里的

## 本章目标

这一章正式进入 [`tree.go`](../../tree.go) 的核心注册逻辑：

- `addRoute()`
- `insertChild()`
- `findWildcard()`

读懂这部分，你就能明白 Gin 为什么能：

- 正确处理静态路由和参数路由共存；
- 在启动时拒绝歧义路由；
- 为后续匹配准备一个高效结构。

建议同时打开 [`docs/addRoute.md`](../../docs/addRoute.md) 一起看。

## 外层入口：`Engine.addRoute()`

在 [`gin.go`](../../gin.go) 里，`Engine.addRoute()` 主要做四件事：

1. 检查 path、method、handlers 是否合法。
2. 找到当前 HTTP 方法对应的树根。
3. 调用根节点的 `addRoute(path, handlers)`。
4. 更新 `maxParams` 和 `maxSections`。

所以从框架视角看，真正难的事情都留给了树节点自身处理。

## `node.addRoute()` 的总体思路

这段函数可以浓缩成一句话：

**不断寻找最长公共前缀，能复用就复用，不能复用就拆节点或建新节点。**

这个过程并不是简单的“从上到下 append 子节点”，而是会动态调整树结构。

## 第一步：空树直接初始化

如果当前树还没有内容：

- `n.path` 为空
- `n.children` 为空

那么 `addRoute()` 会直接调用 `insertChild()`，一次性把剩余路径建完。

这是最简单的情况，相当于第一条路由直接成为整棵树的初始骨架。

## 第二步：找最长公共前缀

核心函数是 `longestCommonPrefix(a, b)`。

它会比较：

- 新路由剩余路径
- 当前节点已有 `path`

求出它们前面有多长是一致的。

这是整套插入逻辑的中心，因为压缩前缀树的结构边界就是靠“公共前缀”决定的。

## 第三步：必要时拆分节点

如果公共前缀比当前节点的 `path` 短，说明当前节点太“粗”了，必须拆开。

举例：

当前已有节点：

```text
/users
```

现在要插入：

```text
/user/:id
```

公共前缀只有 `/user`，那原来的 `/users` 节点就必须拆成：

```text
/user
  s
```

然后再继续挂新路径。

这一步是很多人第一次读源码时最卡的地方，但你只要记住一句话就行：

**节点边界永远要退到“公共前缀”这个级别。**

## 第四步：优先尝试已有静态子节点

如果当前路径还有剩余，Gin 会看下一个字符是否已经在 `indices` 里出现过。

如果出现过，就说明：

- 当前层已经有同首字符的静态子节点
- 可以优先走这个分支继续尝试复用

这里有两个重要意义：

1. 注册阶段尽量复用已有结构
2. 静态路径天然拥有更高优先级

## 第五步：没有静态分支时，再考虑创建新节点

如果下一个字符：

- 不是 `:` 和 `*`
- 当前节点也不是 `catchAll`

那么说明这是普通静态路径，可以新建静态子节点。

这时候 Gin 会：

- 更新 `indices`
- 创建空子节点
- 把它插入 `children`

注意这里的插入并不是完全随意的，后面还要照顾通配子节点顺序。

## 第六步：如果碰到通配路由，要先做冲突检测

这部分体现了 Gin 的“启动阶段严格校验”风格。

例如已经有：

```text
/user/:name
```

再插入一个跟它冲突的模式时，Gin 不会尝试模糊兼容，而是直接 panic。

为什么？

因为如果同一层允许歧义匹配，运行时就会出现：

- 到底该走哪条路由？
- 参数名应该取哪个？

这种问题最好的处理方式，不是拖到线上，而是在启动时就炸出来。

## `insertChild()` 真正负责“从某个位置把剩余路径建完”

`addRoute()` 更像总调度，负责找到插入位置。  
真正把剩余路径一段段建成节点的是 `insertChild()`。

它首先调用 `findWildcard(path)` 扫描剩余路径中第一个通配符。

然后分三种情况处理。

### 情况一：没有通配符

最简单，直接把：

- `n.path`
- `n.handlers`
- `n.fullPath`

设好，当前节点就是终点。

### 情况二：遇到 `:param`

例如：

```text
/user/:id/profile
```

处理方式是：

1. 先把前面的静态部分 `/user/` 留在当前节点。
2. 创建一个 `param` 节点，`path = ":id"`。
3. 如果后面还有 `/profile`，再继续创建下一级节点。

这样查找时就可以把 `:id` 这一段单独拿出来作为参数。

### 情况三：遇到 `*catchAll`

例如：

```text
/static/*filepath
```

Gin 要求它必须出现在路径最后，否则直接 panic。

原因很简单：

`*catchAll` 的语义就是“把后面全吃掉”，  
如果后面还有其他路径段，匹配逻辑就会非常混乱。

## `findWildcard()` 为什么也值得看

这个函数不长，但承担了路由合法性校验的前置工作。

它负责：

- 找出 `:` 或 `*` 起始位置
- 判断一个路径段里是否出现多个通配符
- 配合 `insertChild()` 一起验证名字是否合法

所以你看到很多 panic，其实是 `findWildcard()` 和 `insertChild()` 共同配合出来的。

## Gin 为什么喜欢在注册阶段 panic

这是一个非常值得学习的框架设计理念。

对于这类错误：

- 重复注册
- 路由歧义
- 非法通配符
- `catchAll` 位置错误

Gin 选择的策略不是返回 error 让你层层传递，而是直接 panic。

这么做不是粗暴，而是因为这些问题本质上属于：

## 把关键源码直接贴出来

这一章第一次看，最建议对着下面三段源码一起读：

```go
func (engine *Engine) addRoute(method, path string, handlers HandlersChain) {
    assert1(path[0] == '/', "path must begin with '/'")
    assert1(method != "", "HTTP method can not be empty")
    assert1(len(handlers) > 0, "there must be at least one handler")

    root := engine.trees.get(method)
    if root == nil {
        root = new(node)
        root.fullPath = "/"
        engine.trees = append(engine.trees, methodTree{method: method, root: root})
    }
    root.addRoute(path, handlers)

    if paramsCount := countParams(path); paramsCount > engine.maxParams {
        engine.maxParams = paramsCount
    }
    if sectionsCount := countSections(path); sectionsCount > engine.maxSections {
        engine.maxSections = sectionsCount
    }
}
```

```go
func (n *node) addRoute(path string, handlers HandlersChain) {
    fullPath := path
    n.priority++

    if len(n.path) == 0 && len(n.children) == 0 {
        n.insertChild(path, fullPath, handlers)
        n.nType = root
        return
    }

walk:
    for {
        i := longestCommonPrefix(path, n.path)

        if i < len(n.path) {
            child := node{
                path:      n.path[i:],
                wildChild: n.wildChild,
                nType:     static,
                indices:   n.indices,
                children:  n.children,
                handlers:  n.handlers,
                priority:  n.priority - 1,
                fullPath:  n.fullPath,
            }
            n.children = []*node{&child}
            n.indices = bytesconv.BytesToString([]byte{n.path[i]})
            n.path = path[:i]
            n.handlers = nil
            n.wildChild = false
            n.fullPath = fullPath[:i]
        }
        // 后面继续尝试复用已有分支，或者转去 insertChild
    }
}
```

```go
func (n *node) insertChild(path string, fullPath string, handlers HandlersChain) {
    for {
        wildcard, i, valid := findWildcard(path)
        if i < 0 {
            break
        }
        if !valid {
            panic("only one wildcard per path segment is allowed ...")
        }
        if len(wildcard) < 2 {
            panic("wildcards must be named ...")
        }
        // 这里开始分别处理 :param 和 *catchAll
    }

    n.path = path
    n.handlers = handlers
    n.fullPath = fullPath
}
```

## 先把这套逻辑翻译成人话

`addRoute()` 本质上在做 3 件事：

1. 找公共前缀
2. 能复用就复用
3. 不能复用就拆节点或新建节点

你不要把它理解成“简单往树里 append 一个孩子”。  
Gin 的树不是静态结构，它在注册过程中会不断自我调整。

## 用一个最容易看懂的例子：先注册 `/users/list`，再注册 `/users/:id`

### 第一步：先注册 `/users/list`

这时树还是空的，所以会走：

```go
if len(n.path) == 0 && len(n.children) == 0 {
    n.insertChild(path, fullPath, handlers)
    n.nType = root
    return
}
```

结果可以粗略理解成：

```text
/users/list
```

### 第二步：再注册 `/users/:id`

这时 `addRoute()` 会先算最长公共前缀。

- 旧节点：`/users/list`
- 新路径：`/users/:id`
- 公共前缀：`/users/`

这说明旧节点太“胖”了，必须拆开。

于是 Gin 会把原节点拆成：

```text
/users/
  list
```

然后再把新的 `:id` 分支挂进去：

```text
/users/
  list
  :id
```

这就是“压缩前缀树会在注册时动态拆边”的直观例子。

## 为什么“拆节点”其实很好理解

第一次看这段代码最容易被吓到的是：

```go
if i < len(n.path) {
    child := node{ ... }
    n.children = []*node{&child}
    n.path = path[:i]
    ...
}
```

你可以把它想成：

- 原来一个节点拿着太长的一串路径
- 现在发现公共部分只有前半段
- 那就把“后半段”切出来，降成它的孩子

通俗比喻就是：

- 原来一个文件夹叫“用户列表”
- 后来发现“用户”下面不止“列表”一种东西
- 那就得先建一个“用户”文件夹，再把“列表”挪进去

## `insertChild()` 真正负责什么

`addRoute()` 更像“找插入位置 + 决定需不需要拆结构”。  
真正把剩余路径一段段落成节点的，是 `insertChild()`。

可以把它理解成：

- `addRoute()` 负责找施工现场
- `insertChild()` 负责把现场的砖一块块砌起来

## 再举一个参数例子：`/user/:id/profile`

当 `insertChild()` 扫到第一个通配符时：

```go
wildcard, i, valid := findWildcard(path)
```

如果看到的是 `:id`，Gin 会做这几件事：

1. 先把前面的静态部分 `/user/` 留在当前节点
2. 创建一个 `param` 节点，`path = ":id"`
3. 发现后面还有 `/profile`
4. 再创建下一层静态节点 `/profile`

最后结构大致像：

```text
/user/
  :id
    /profile
```

所以 `:id` 不是“某种特殊字符串规则”，而是在树里拥有自己节点类型的分支。

## 再举一个 catch-all 例子：`/static/*filepath`

如果碰到 `*filepath`，Gin 的态度非常明确：

- 你可以用
- 但必须放在最后

为什么？

因为它的语义就是“后面全吃掉”。

比如：

```text
/static/js/app.js
```

一旦匹配到 `*filepath`，后面的 `/js/app.js` 都会被整段吞进去。  
如果你还允许它后面继续接别的静态段，匹配就会彻底混乱。

所以像这种写法：

```text
/static/*filepath/more
```

Gin 会在注册阶段直接 `panic`。

## 为什么 Gin 宁可 panic 也不模糊兼容

来看几种典型会炸的情况：

- 一个路径段里出现多个通配符
- 通配符没有名字，比如只有 `:`
- `*catchAll` 不在末尾
- 和已有通配路由产生语义冲突

框架作者在这里做了一个很明确的取舍：

**宁可你在启动时就改错，也不要把歧义留到线上请求阶段。**

这是一种很“框架作者视角”的设计：

- 对开发者更严格
- 但对线上行为更稳定

## `Engine.addRoute()` 最后更新 `maxParams` / `maxSections` 是为了什么

很多人第一次看会忽略这段：

```go
if paramsCount := countParams(path); paramsCount > engine.maxParams {
    engine.maxParams = paramsCount
}
if sectionsCount := countSections(path); sectionsCount > engine.maxSections {
    engine.maxSections = sectionsCount
}
```

它不是统计着玩。

它的意义是：

- 提前知道“最复杂的路径最多有几个参数”
- 提前知道“最复杂的路径最多有几段”
- 这样后面创建 `Context` 时，可以更合理地预分配切片容量

这又是 Gin 经典的思路：

**注册阶段顺手做统计，请求阶段少分配一点。**

## 这一章读源码时最容易卡住的点

### 卡点一：为什么不是直接一路向下创建节点

因为旧路由和新路由可能共享长前缀，必须动态拆节点。

### 卡点二：为什么参数节点要单独处理

因为它不是按固定字符命中的，后面匹配时提取参数也要依赖节点类型。

### 卡点三：为什么某些冲突不能兼容

因为一旦兼容，运行时就会出现“这条请求到底该落哪条路由”的歧义。

## 这一章读完以后，你应该能复述这句话

> `addRoute()` 的核心不是“插进去”，而是“在最长公共前缀的基础上重组树结构”：能复用就复用，不能复用就拆边或建节点；通配路由由 `insertChild()` 单独处理；一切会造成歧义的路径都在注册阶段直接拒绝。

**程序启动配置错误，而不是运行期业务错误。**

既然程序本来就不该成功启动，直接炸掉反而更明确。

## 这部分源码最值得重点观察的三个设计

### 1. 复用优先

能走已有节点就不新建，避免树膨胀。

### 2. 公共前缀驱动结构

节点边界由最长公共前缀决定，而不是由路径段长度死板决定。

### 3. 提前拒绝歧义

把不确定性压缩到启动阶段，而不是留给请求期。

## 本章小结

如果你读完这一章，只记住一句话，请记这句：

**`addRoute()` 的本质，就是把新路由不断按最长公共前缀切开、复用、拆分和挂接，同时主动拒绝任何会让匹配变模糊的注册方式。**

下一章我们就从“注册阶段”切到“请求阶段”，去看请求真正来到 Gin 之后，整个引擎是怎么接手它的。
