// Package httpx 是一个很小的路由器和响应工具，路径写法和 Zadig（gin）一致：/openapi/environments/:name/service/:svc/pods。
// 错误响应也沿用 Zadig 的格式 {code, message, description, type}，这样前端和 BFF 不需要区分后端。
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// APIError 是返回给客户端的错误。
type APIError struct {
	Status      int    // HTTP 状态码
	Code        int    // Zadig 风格的业务码
	Message     string // 给用户看的简短说明
	Description string // 详细原因
}

func (e *APIError) Error() string { return e.Message + ": " + e.Description }

func BadRequest(format string, a ...any) *APIError {
	return &APIError{Status: 400, Code: 400, Message: "Bad Request", Description: fmt.Sprintf(format, a...)}
}
func NotFound(format string, a ...any) *APIError {
	return &APIError{Status: 404, Code: 404, Message: "Not Found", Description: fmt.Sprintf(format, a...)}
}
func Conflict(format string, a ...any) *APIError {
	return &APIError{Status: 400, Code: 409, Message: "Conflict", Description: fmt.Sprintf(format, a...)}
}
func Internal(err error) *APIError {
	return &APIError{Status: 500, Code: 500, Message: "Internal Error: ", Description: err.Error()}
}
func Unauthorized(msg string) *APIError {
	return &APIError{Status: 401, Code: 401, Message: "Unauthorized", Description: msg}
}

// Ctx 是一次请求的上下文。
type Ctx struct {
	W      http.ResponseWriter
	R      *http.Request
	Params map[string]string
	User   string
}

func (c *Ctx) Param(k string) string { return c.Params[k] }
func (c *Ctx) Query(k string) string { return c.R.URL.Query().Get(k) }
func (c *Ctx) QueryDefault(k, def string) string {
	if v := c.Query(k); v != "" {
		return v
	}
	return def
}
func (c *Ctx) QueryInt(k string, def int) int {
	if n, err := strconv.Atoi(c.Query(k)); err == nil {
		return n
	}
	return def
}
func (c *Ctx) QueryBool(k string) bool { b, _ := strconv.ParseBool(c.Query(k)); return b }

// Bind 把请求体按 JSON 解析进 v；空请求体不算错误。
func (c *Ctx) Bind(v any) error {
	b, err := io.ReadAll(io.LimitReader(c.R.Body, 8<<20))
	if err != nil {
		return BadRequest("read body: %v", err)
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return BadRequest("invalid json: %v", err)
	}
	return nil
}

func (c *Ctx) JSON(status int, v any) {
	c.W.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.W.WriteHeader(status)
	_ = json.NewEncoder(c.W).Encode(v)
}
func (c *Ctx) OK(v any) error { c.JSON(200, v); return nil }
func (c *Ctx) Success() error { c.JSON(200, map[string]string{"message": "success"}); return nil }
func (c *Ctx) Text(status int, s string) {
	c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.W.WriteHeader(status)
	_, _ = io.WriteString(c.W, s)
}

type HandlerFunc func(*Ctx) error

type route struct {
	method string
	parts  []string
	h      HandlerFunc
}

// Router 按注册顺序匹配（和 gin 不同的是允许字面量路由与参数路由并存，先注册的优先）。
type Router struct {
	routes []route
	Auth   func(*Ctx) error // 返回非 nil 表示拒绝
	Public func(method, path string) bool
}

func (r *Router) Handle(method, pattern string, h HandlerFunc) {
	r.routes = append(r.routes, route{method: method, parts: split(pattern), h: h})
}
func (r *Router) GET(p string, h HandlerFunc)    { r.Handle("GET", p, h) }
func (r *Router) POST(p string, h HandlerFunc)   { r.Handle("POST", p, h) }
func (r *Router) PUT(p string, h HandlerFunc)    { r.Handle("PUT", p, h) }
func (r *Router) DELETE(p string, h HandlerFunc) { r.Handle("DELETE", p, h) }

func split(p string) []string { return strings.Split(strings.Trim(p, "/"), "/") }

func match(parts, segs []string) (map[string]string, bool) {
	if len(parts) != len(segs) {
		return nil, false
	}
	var params map[string]string
	for i, p := range parts {
		if strings.HasPrefix(p, ":") {
			if params == nil {
				params = map[string]string{}
			}
			params[p[1:]] = segs[i]
		} else if p != segs[i] {
			return nil, false
		}
	}
	if params == nil {
		params = map[string]string{}
	}
	return params, true
}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	segs := split(req.URL.Path)
	for i := range segs { // 路径参数里可能有 URL 编码（如视图名里的中文）
		if u, err := urlDecode(segs[i]); err == nil {
			segs[i] = u
		}
	}
	pathExists := false
	for _, rt := range r.routes {
		params, ok := match(rt.parts, segs)
		if !ok {
			continue
		}
		pathExists = true
		if rt.method != req.Method {
			continue
		}
		c := &Ctx{W: w, R: req, Params: params}
		if r.Auth != nil && !(r.Public != nil && r.Public(req.Method, req.URL.Path)) {
			if err := r.Auth(c); err != nil {
				writeErr(c, err)
				return
			}
		}
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic in %s %s: %v", req.Method, req.URL.Path, rec)
				writeErr(c, Internal(fmt.Errorf("panic: %v", rec)))
			}
		}()
		if err := rt.h(c); err != nil {
			writeErr(c, err)
		}
		return
	}
	c := &Ctx{W: w, R: req}
	if pathExists {
		writeErr(c, &APIError{Status: 405, Code: 405, Message: "Method Not Allowed", Description: req.Method + " " + req.URL.Path})
		return
	}
	writeErr(c, NotFound("Invalid path: %s", req.URL.Path))
}

func writeErr(c *Ctx, err error) {
	var ae *APIError
	if !errors.As(err, &ae) {
		ae = Internal(err)
	}
	if ae.Status >= 500 {
		log.Printf("ERROR %s %s: %s", c.R.Method, c.R.URL.Path, ae.Description)
	}
	c.JSON(ae.Status, map[string]any{"code": ae.Code, "message": ae.Message, "description": ae.Description, "type": "error", "extra": map[string]any{}})
}
