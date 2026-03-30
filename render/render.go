// Copyright 2014 Manu Martinez-Almeida. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package render

import "net/http"

// Render interface is to be implemented by JSON, XML, HTML, YAML and so on.
type Render interface {
	// Render writes data with custom ContentType.
	Render(http.ResponseWriter) error // 写入响应体
	// WriteContentType writes custom ContentType.
	WriteContentType(w http.ResponseWriter) // 写入 Content-Type 头
}

var (
	_ Render     = (*JSON)(nil)
	_ Render     = (*IndentedJSON)(nil)
	_ Render     = (*SecureJSON)(nil)
	_ Render     = (*JsonpJSON)(nil)
	_ Render     = (*XML)(nil)
	_ Render     = (*String)(nil)
	_ Render     = (*Redirect)(nil)
	_ Render     = (*Data)(nil)
	_ Render     = (*HTML)(nil)
	_ HTMLRender = (*HTMLDebug)(nil)
	_ HTMLRender = (*HTMLProduction)(nil)
	_ Render     = (*YAML)(nil)
	_ Render     = (*Reader)(nil)
	_ Render     = (*AsciiJSON)(nil)
	_ Render     = (*ProtoBuf)(nil)
	_ Render     = (*TOML)(nil)
	_ Render     = (*PDF)(nil)
)

/*
这是一种"写一次"保护：渲染器自动设置 Content-Type，但如果你在调用渲染前手动设置了它，渲染器不会覆盖你的设置。
例如
```go
// 你手动设置
c.Header("Content-Type", "application/json; charset=gbk")
// 然后调用 JSON 渲染
c.JSON(200, obj)
// → writeContentType 检测到已有值 → 跳过 → 最终用的是你设置的 gbk 编码
```
*/
func writeContentType(w http.ResponseWriter, value []string) {
	header := w.Header()
	if val := header["Content-Type"]; len(val) == 0 {
		header["Content-Type"] = value // 已存在则不覆盖
	}
}
