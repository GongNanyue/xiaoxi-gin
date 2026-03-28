# `addRoute` 工作过程说明

本文说明 `tree.go` 中 `func (n *node) addRoute(path string, handlers HandlersChain)` 是怎样把一条路由插入 Gin 路由树的。

## 先看它维护的节点结构

`addRoute` 操作的不是普通树，而是一个压缩前缀树。

`node` 里和插入最相关的字段有：

- `path`：当前节点持有的路径片段，不一定是完整路径。
- `indices`：当前节点所有静态子节点的首字符集合，用来快速分支。
- `children`：子节点列表。
- `wildChild`：是否存在通配子节点，通配子节点总是放在 `children` 的最后。
- `nType`：节点类型，可能是 `static`、`root`、`param`、`catchAll`。
- `handlers`：该节点是否已经对应一个完整路由。
- `priority`：命中次数权重，插入时会递增，用于把更常用分支排到前面。
- `fullPath`：完整注册路径，主要用于报错和命中后返回。

## `addRoute` 的总体目标

它做的事情可以概括成 4 步：

1. 找到当前路径和现有节点路径的最长公共前缀。
2. 必要时把当前节点拆开。
3. 决定继续走已有子节点，还是创建新子节点。
4. 在合适的位置挂上 `handlers`。

这意味着它不是简单地“从上到下追加”，而是会在中间拆节点、重排子节点、校验冲突。

## 具体执行流程

### 1. 空树直接初始化

如果当前树还是空的：

- `n.path` 为空
- `n.children` 为空

那么直接调用 `insertChild(path, fullPath, handlers)` 完成整条路径的插入，然后把当前节点标记为 `root`。

## 2. 进入循环，比较公共前缀

核心逻辑在一个 `for` 循环里，每轮都会执行：

- `i := longestCommonPrefix(path, n.path)`

这个 `i` 表示：

- 新路径 `path`
- 当前节点路径 `n.path`

从开头开始有多少字符相同。

例如：

- 当前节点 `n.path = "/user"`
- 新路径 `path = "/usage"`

最长公共前缀是 `"/us"`，也就是 `i == 3`。

### 3. 如果公共前缀比当前节点短，要先拆节点

当 `i < len(n.path)` 时，说明当前节点的 `path` 太长了，必须拆成两层。

例如原来节点是：

- 当前节点 `path = "/users"`

现在要插入：

- `"/user/:id"`

公共前缀是 `"/user"`，那么当前节点会被改造成：

- 父节点：`path = "/user"`
- 子节点：`path = "s"`

原节点原本的：

- `children`
- `handlers`
- `indices`
- `priority`
- `fullPath`

都会被搬到新建出来的子节点里。

这样做的目的，是让树始终以“公共前缀”为节点边界。

### 4. 如果新路径还有剩余，继续往下插

如果 `i < len(path)`，说明新路径还没有插完，接下来取剩余路径的第一个字符：

- `c := path[0]`

然后分几种情况处理。

### 5. 当前节点是参数节点，且后面紧跟 `/`

特殊逻辑：

- `n.nType == param`
- `c == '/'`
- `len(n.children) == 1`

这表示当前在 `:id` 这种参数节点上，而后面还有下一级静态路径。此时会直接跳到它唯一的子节点继续处理。

你可以把它理解成：

- `:id` 本身只吃掉一个路径段
- 后面的 `/profile` 之类内容应该继续往下走

### 6. 优先匹配已有静态子节点

如果当前剩余路径首字符 `c` 已经存在于 `n.indices` 中，说明有同首字符的静态分支：

- 会先给对应子节点增加 `priority`
- `incrementChildPrio` 可能会把这个子节点往前移动
- 然后进入该子节点继续循环

这里体现了一个很重要的策略：

- 能走静态分支，先走静态分支
- 只有静态不匹配时，才考虑通配分支

### 7. 没有现成子节点时，创建静态子节点

如果首字符不是 `:`、`*`，并且当前节点不是 `catchAll`，说明这是普通静态路径：

- 把首字符追加到 `n.indices`
- 创建一个空子节点
- 用 `addChild` 挂到 `children`
- 再进入这个新子节点

注意 `addChild` 会保证：

- 如果当前节点已经有通配子节点
- 那么新静态子节点会插到通配子节点前面

这也是为了保持“静态优先，通配靠后”。

### 8. 如果遇到通配子节点，要先检查冲突

如果当前节点已经有 `wildChild`，说明这层已经存在 `:param` 或 `*any` 分支。

这时不会直接新建节点，而是先进入已有通配节点做兼容性检查。

允许继续向下走的条件大致是：

- 新路径前缀和已有通配节点一致
- 不是在 `catchAll` 上继续加子节点
- 不会形成更长但同前缀的通配名冲突

例如：

- 已有：`/user/:name`
- 再插：`/user/:name/profile`

这是可继续处理的。

但下面这种会冲突：

- 已有：`/user/:name`
- 再插：`/user/:names`

因为同一个位置不能同时存在两个不同含义的参数段。

冲突时会直接 `panic`。

### 9. 需要新建通配结构时，交给 `insertChild`

当当前层没有可复用分支时，`addRoute` 会调用：

- `n.insertChild(path, fullPath, handlers)`

这个函数负责真正处理：

- 普通静态后缀
- `:param`
- `*catchAll`

也就是说：

- `addRoute` 负责“找到插入位置”
- `insertChild` 负责“从这个位置把剩余路径建出来”

## `insertChild` 做了什么

`insertChild` 会先用 `findWildcard(path)` 找剩余路径里的第一个通配符。

### 没有通配符

最简单：

- 直接把 `n.path = path`
- `n.handlers = handlers`
- `n.fullPath = fullPath`

当前节点就是最终叶子节点。

### 遇到 `:param`

例如插入：

- `/user/:id/profile`

处理方式是：

1. 先把前面的静态部分 `/user/` 放进当前节点。
2. 创建一个 `param` 节点，`path = ":id"`。
3. 把它标记成当前节点的 `wildChild`。
4. 如果后面还有 `/profile`，再继续创建下一级静态子节点。

最终大致会形成：

```text
/user/
  :id
    /profile
```

### 遇到 `*catchAll`

例如：

- `/static/*filepath`

它只能出现在路径最后，否则直接 `panic`。

处理时会创建两层：

1. 一个空的 `catchAll` 过渡节点。
2. 一个真正保存 `*filepath` 和 `handlers` 的子节点。

这样查找时就能把后续整段路径都吞掉。

## `addRoute` 里的几类关键约束

这个函数除了插入，还负责保证路由树合法。

### 1. 同一路径不能重复注册

如果最终走到某个节点时发现：

- `n.handlers != nil`

说明这个路径已经注册过了，直接 `panic`。

### 2. 一个路径段里只能有一个通配符

例如：

- `/:a:b`
- `/:a*rest`

这种在 `findWildcard` / `insertChild` 阶段会被判定非法。

### 3. 通配符必须有名字

例如：

- `/user/:`
- `/static/*`

会直接 `panic`。

### 4. `*catchAll` 只能放最后

例如：

- `/static/*filepath/x`

不允许。

### 5. 静态段和通配段不能形成歧义冲突

例如同一层如果已经有：

- `/user/:name`

再来一个会与之冲突的模式，就会被拒绝。

## 一个完整例子

假设现在依次注册下面两条路由：

```text
/user/list
/user/:id
```

### 第一次插入 `/user/list`

空树，直接插入，树近似为：

```text
/user/list
```

### 第二次插入 `/user/:id`

1. 与现有节点 `/user/list` 比较公共前缀，得到 `/user/`。
2. 现有节点被拆分成：

```text
/user/
  list
```

3. 新路径剩余部分是 `:id`，属于参数节点。
4. 创建 `param` 子节点：

```text
/user/
  list
  :id
```

而且内部顺序会保证：

- 静态子节点 `list` 优先
- 参数子节点 `:id` 放后面

所以后续匹配 `/user/list` 时，会优先命中静态路由，不会被 `:id` 抢走。

## 可以怎么理解这个函数

如果只保留一句话，可以把 `addRoute` 理解为：

“把一条新路由按最长公共前缀不断切分，优先复用已有静态分支，在必要时创建参数或 catch-all 分支，同时主动拒绝一切会导致匹配歧义的注册方式。”

## 对照代码时建议重点看这几个函数

- `addRoute`：决定插入位置和节点拆分。
- `insertChild`：真正创建剩余路径节点。
- `findWildcard`：扫描 `:param` / `*catchAll`。
- `addChild`：保证通配子节点永远排在最后。
- `incrementChildPrio`：根据优先级调整子节点顺序。
