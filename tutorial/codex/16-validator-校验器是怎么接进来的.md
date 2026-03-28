# 第 16 章：`validator`，校验器是怎么接进来的

## 本章目标

这一章补上输入系统的最后一块：绑定之后的校验。  
核心源码在：

- [`binding/default_validator.go`](../../binding/default_validator.go)
- [`binding/binding.go`](../../binding/binding.go)

## 为什么校验属于绑定流程的一部分

在很多 Web 框架里，请求处理通常不只需要“把数据读进来”，还要立刻判断：

- 必填字段有没有缺失
- 格式对不对
- 长度对不对

从工程角度看，绑定和校验是紧挨着的两个动作。  
所以 Gin 的设计是：

- binder 负责把数据装进结构体
- 然后统一调用 `validate(obj)`

这样对业务开发者来说，就能把“输入合法性检查”提前到进入 handler 的最前面。

## `binding.Validator` 是一个可替换入口

在 [`binding/binding.go`](../../binding/binding.go) 里：

```go
var Validator StructValidator = &defaultValidator{}
```

这意味着 Gin 提供了默认实现，但没有把接口封死。  
只要你愿意，就可以：

- 替换默认 validator
- 接自己的校验体系

这又体现了 Gin 的一个典型风格：

**默认给你一套能用的，但不阻止你换掉。**

## `StructValidator` 接口为什么这么设计

接口要求并不多，核心是：

- `ValidateStruct(any) error`
- `Engine() any`

这种设计说明 Gin 在意两件事：

1. 框架层只关心“能不能校验”
2. 但也允许高级用户拿到底层具体引擎做扩展

所以这是一个兼顾抽象与扩展性的接口。

## `defaultValidator` 本身长什么样

在 [`binding/default_validator.go`](../../binding/default_validator.go) 里，结构体只有两个字段：

- `once`
- `validate`

这表明它的设计重点不在复杂封装，而在：

- 惰性初始化
- 线程安全

## 为什么要用 `sync.Once`

因为默认 validator 并不需要在 Gin 启动时立刻初始化。  
只有真正发生第一次绑定校验时，才需要它。

这样做的好处是：

- 启动更轻
- 没用到校验的程序不承担无谓初始化

这又符合 Gin 一贯的思路：  
**按需做事，不提前浪费。**

## `ValidateStruct()` 为什么要区分指针、结构体、切片

这个函数最值得看的地方在于，它并不是只接受“单个结构体”。

它会根据传入值类型做不同处理：

- 指针：解开再判断
- 结构体：直接校验
- 切片 / 数组：逐个元素校验
- 其他类型：直接跳过

这说明 Gin 的默认校验器不是“随便调一下库函数”，而是专门适配了 Web 请求常见数据形态。

## 为什么 tag 名叫 `binding`

`defaultValidator.lazyinit()` 会调用：

```go
v.validate.SetTagName("binding")
```

也就是说，Gin 默认把：

```go
binding:"required,max=32"
```

当作 validator 的规则来源。

这样做的好处是：

- 开发者只需要记住一个 tag 入口
- “绑定配置”和“校验配置”自然放在同一处

对业务来说体验更统一。

## 切片校验为什么单独值得注意

如果请求绑定成的是切片，例如：

```go
[]ItemReq
```

Gin 不会只校验整个切片容器，而是会逐个元素校验。  
并且如果多个元素失败，会返回 `SliceValidationError`。

这说明它考虑到了批量请求数据的使用场景。

## 自定义校验规则接在哪里

如果你需要更复杂的校验规则，最常见做法就是：

- 通过 `binding.Validator.Engine()` 拿到底层 validator 引擎
- 注册自定义 tag 或 struct level validation

这也是为什么接口里专门暴露了 `Engine()`。

## 校验器在整条调用链中的位置

把前面几章连起来，你会得到这样一条链：

```text
Context.ShouldBindJSON()
  -> binding.JSON.Bind()
  -> decodeJSON()
  -> validate(obj)
  -> defaultValidator.ValidateStruct(obj)
```

所以 validator 是输入系统的最后一道门。  
只有通过它，数据才算真正“干净地进入业务代码”。

## 本章小结

这一章最值得记住的点有三个：

1. Gin 的默认校验器是绑定流程的一部分，而不是额外外挂。
2. 它用 `sync.Once` 惰性初始化，体现了按需启动的思路。
3. `binding.Validator` 和 `Engine()` 暴露了明确扩展口。

到这里，Gin 的输入系统就算完整读通了。

## 把关键源码直接贴出来

这一章第一次读，最建议你直接盯住下面这份默认校验器实现：

```go
type defaultValidator struct {
    once     sync.Once
    validate *validator.Validate
}

func (v *defaultValidator) ValidateStruct(obj any) error {
    if obj == nil {
        return nil
    }

    value := reflect.ValueOf(obj)
    switch value.Kind() {
    case reflect.Ptr:
        if value.Elem().Kind() != reflect.Struct {
            return v.ValidateStruct(value.Elem().Interface())
        }
        return v.validateStruct(obj)
    case reflect.Struct:
        return v.validateStruct(obj)
    case reflect.Slice, reflect.Array:
        count := value.Len()
        validateRet := make(SliceValidationError, 0)
        for i := range count {
            if err := v.ValidateStruct(value.Index(i).Interface()); err != nil {
                validateRet = append(validateRet, err)
            }
        }
        if len(validateRet) == 0 {
            return nil
        }
        return validateRet
    default:
        return nil
    }
}

func (v *defaultValidator) lazyinit() {
    v.once.Do(func() {
        v.validate = validator.New()
        v.validate.SetTagName("binding")
    })
}
```

## 先用一句最通俗的话概括

Gin 的默认校验器做的事情其实很简单：

**只要绑定目标是结构体，就按 `binding` tag 去校验；如果是结构体切片，就一个个校验。**

难点不在“逻辑多复杂”，而在于它要把各种输入形态都稳稳接住。

## 用一个最常见的例子走一遍

结构体：

```go
type LoginReq struct {
    Username string `json:"username" binding:"required,min=3"`
    Password string `json:"password" binding:"required,min=6"`
}
```

handler：

```go
var req LoginReq
if err := c.ShouldBindJSON(&req); err != nil {
    c.JSON(400, gin.H{"error": err.Error()})
    return
}
```

这条链真正发生的是：

```text
ShouldBindJSON()
  -> binding.JSON.Bind()
  -> decode JSON 到 req
  -> validate(req)
  -> defaultValidator.ValidateStruct(req)
```

所以校验不是业务层“额外调用的一步”，而是默认 binder 流程里的最后一关。

## 为什么 `binding.Validator` 要做成包级变量

源码里是这样写的：

```go
var Validator StructValidator = &defaultValidator{}
```

它的含义是：

- Gin 默认给你一套实现
- 但不把接口封死
- 你需要时可以替换掉它

这是一种很实用的框架策略：

- 默认开箱即用
- 高级用户仍然有替换口

## `ValidateStruct()` 为什么要分这么多分支

第一次看这段 `switch`，很多人会觉得“是不是写复杂了”。  
其实每个分支都对应真实场景：

### `reflect.Struct`

最普通的情况，直接校验结构体。

### `reflect.Ptr`

很多 handler 里传的本来就是 `&req`，所以要先解引用。

### `reflect.Slice` / `reflect.Array`

有些请求会一次提交一批对象，比如：

```json
[
  {"name":"a"},
  {"name":"b"}
]
```

这时候 Gin 不能只校验外层容器，而要把里面每个元素都校验一遍。

### 默认分支

如果根本不是结构体，比如你传了一个 `int`，那就没什么可校验的，直接跳过。

## 再举一个切片校验例子

结构体：

```go
type Item struct {
    Name string `json:"name" binding:"required"`
}
```

请求体：

```json
[
  {"name":"ok"},
  {"name":""}
]
```

这时默认校验器不会说“外层是个切片，我不管”。  
它会逐个元素检查，最终返回 `SliceValidationError`。

所以你会看到类似：

```text
[1]: Key: 'Item.Name' Error:Field validation for 'Name' failed on the 'required' tag
```

这说明 Gin 已经认真考虑过“批量输入”的场景。

## 为什么要用 `sync.Once`

这段代码要单独拿出来看：

```go
v.once.Do(func() {
    v.validate = validator.New()
    v.validate.SetTagName("binding")
})
```

它表达的是：

- 默认 validator 不急着在程序启动时就初始化
- 只有第一次真正需要校验时才创建
- 并且不管并发多少次，只初始化一遍

这和 Gin 一贯的风格很一致：

**默认可用，但尽量按需付出成本。**

## 为什么 tag 名叫 `binding`

这一句：

```go
v.validate.SetTagName("binding")
```

决定了你平时写的是：

```go
binding:"required,max=32"
```

而不是别的 tag。

这会带来一个很好的体验：

- 绑定相关配置集中在一个 tag 入口
- 开发者不用在“绑定 tag”和“校验 tag”之间来回切

## 自定义校验怎么接进来

Gin 留的扩展口就是：

```go
binding.Validator.Engine()
```

最常见做法是：

1. 拿到底层 validator 引擎
2. 注册自定义 tag
3. 让后续绑定自动使用它

比如你可以注册一个 `mobile` 规则，然后在结构体里写：

```go
binding:"required,mobile"
```

这样对业务层来说仍然很自然。

## 这一章最容易误解的 3 个点

### 误解一：校验是 handler 自己额外做的

默认情况下不是。  
它已经接在 binder 流程里了。

### 误解二：默认校验器只支持单个结构体

也不是。  
切片和数组它也会递归校验。

### 误解三：Gin 的校验系统是封死的

不是。  
`binding.Validator` 和 `Engine()` 明确留了替换和扩展入口。

## 这一章读完以后，你应该能复述这句话

> Gin 的默认校验器本质上是绑定流程的最后一道门：只要目标是结构体，就按 `binding` tag 校验；如果是结构体切片，就逐个元素校验；而 `sync.Once` 和 `Engine()` 则分别保证了它的按需初始化和可扩展性。
