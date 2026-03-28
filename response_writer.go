// Copyright 2014 Manu Martinez-Almeida. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package gin

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
)

const (
	noWritten     = -1            // 哨兵值：size 的初始状态，表示 body 尚未写入任何字节
	defaultStatus = http.StatusOK // status 的初始值，在 WriteHeaderNow 调用前的默认状态码
)

var errHijackAlreadyWritten = errors.New("gin: response body already written")

// ResponseWriter ...
type ResponseWriter interface {
	http.ResponseWriter
	http.Hijacker
	http.Flusher
	http.CloseNotifier

	// Status returns the HTTP response status code of the current request.
	Status() int

	// Size returns the number of bytes already written into the response http body.
	// See Written()
	Size() int

	// WriteString writes the string into the response body.
	WriteString(string) (int, error)

	// Written returns true if the response body was already written.
	Written() bool

	// WriteHeaderNow forces to write the http header (status code + headers).
	WriteHeaderNow()

	// Pusher get the http.Pusher for server push
	Pusher() http.Pusher
}

type responseWriter struct {
	http.ResponseWriter        // 嵌入原始 writer（组合而非继承），未显式实现的方法自动委托给它
	size   int                 // 已写入 body 的字节数；-1(noWritten) 表示尚未写入
	status int                 // 计划写入的状态码；调用 WriteHeaderNow 后才真正提交给底层
}

// 编译期断言：确保 *responseWriter 完整实现 ResponseWriter 接口；
// 漏实现任何方法都会在编译时立即报错，而不是等到运行时 panic。
var _ ResponseWriter = (*responseWriter)(nil)

// Unwrap 返回被包装的原始 http.ResponseWriter。
// 类比 errors.Unwrap，让外部工具（测试框架、APM 中间件）可以剥开 Gin 的包装层，
// 拿到底层真实的 ResponseWriter。Go 1.20+ 的 http.ResponseController 依赖此约定。
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// reset 将 responseWriter 归零，配合 sync.Pool 对象复用使用。
// 每次新请求开始前执行，防止上一个请求的状态污染当前请求。
func (w *responseWriter) reset(writer http.ResponseWriter) {
	w.ResponseWriter = writer
	w.size = noWritten // 重置为"未写入"状态
	w.status = defaultStatus
}

// WriteHeader 只将状态码记录到 w.status，不立即提交给底层——"延迟提交"策略。
// handler 可以在第一次 Write 之前随意修改状态码；
// 一旦 body 开始写入（Written() == true），再修改则无效并输出警告日志。
func (w *responseWriter) WriteHeader(code int) {
	if code > 0 && w.status != code {
		if w.Written() {
			debugPrint("[WARNING] Headers were already written. Wanted to override status code %d with %d", w.status, code)
			return
		}
		w.status = code
	}
}

// WriteHeaderNow 将状态码真正提交给底层 ResponseWriter（幂等，多次调用安全）。
// size 从 -1 变为 0，标志"头已提交，body 尚未写入"。
// Write 在写 body 前会自动调用此函数，确保头部先于 body 发出。
func (w *responseWriter) WriteHeaderNow() {
	if !w.Written() {
		w.size = 0                             // noWritten(-1) -> 0：头已提交
		w.ResponseWriter.WriteHeader(w.status) // 真正提交给底层，状态码此后无法再变更
	}
}

// Write 在写入 body 前先确保头部已提交（WriteHeaderNow 幂等），
// 再委托给底层，并将写入字节数累加到 w.size，供 Size() / Written() 使用。
func (w *responseWriter) Write(data []byte) (n int, err error) {
	w.WriteHeaderNow()                    // 隐式提交头部（幂等）
	n, err = w.ResponseWriter.Write(data) // 委托给底层
	w.size += n                           // 累加已写字节数
	return
}

func (w *responseWriter) WriteString(s string) (n int, err error) {
	w.WriteHeaderNow()
	n, err = io.WriteString(w.ResponseWriter, s)
	w.size += n
	return
}

func (w *responseWriter) Status() int {
	return w.status
}

func (w *responseWriter) Size() int {
	return w.size
}

// Written 报告 body 是否已开始写入（即头部是否已提交）。
// 判断依据：size != -1(noWritten)。
// 跨中间件场景下常用于"兜底中间件"：若 handler 未响应则补写默认响应。
func (w *responseWriter) Written() bool {
	return w.size != noWritten
}

// Hijack implements the http.Hijacker interface.
// Hijack 实现 http.Hijacker 接口，用于 WebSocket 等协议升级场景。
// 三种状态下的行为：
//   size == -1（头、body 均未写）-> 允许，size 置 0
//   size == 0 （头已写，body 未写）-> 允许
//   size >  0 （body 已写）        -> 拒绝，返回 errHijackAlreadyWritten
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	// Allow hijacking before any data is written (size == -1) or after headers are written (size == 0),
	// but not after body data is written (size > 0). For compatibility with websocket libraries (e.g., github.com/coder/websocket)
	if w.size > 0 {
		return nil, nil, errHijackAlreadyWritten
	}
	if w.size < 0 {
		w.size = 0
	}
	return w.ResponseWriter.(http.Hijacker).Hijack()
}

// CloseNotify implements the http.CloseNotifier interface.
func (w *responseWriter) CloseNotify() <-chan bool {
	return w.ResponseWriter.(http.CloseNotifier).CloseNotify()
}

// Flush implements the http.Flusher interface.
// Flush 实现 http.Flusher 接口，用于 SSE 或流式响应场景。
// 先提交头部，再通过类型断言检查底层是否支持 Flusher；不支持则静默忽略（安全降级）。
func (w *responseWriter) Flush() {
	w.WriteHeaderNow()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Pusher 返回 HTTP/2 Server Push 推送器。
// 底层不支持 Push（HTTP/1.1 或无 Push 的 HTTP/2）时返回 nil（安全降级）。
// 调用方应在使用前判断返回值是否为 nil。
func (w *responseWriter) Pusher() (pusher http.Pusher) {
	if pusher, ok := w.ResponseWriter.(http.Pusher); ok {
		return pusher
	}
	return nil
}
