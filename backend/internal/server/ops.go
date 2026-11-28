package server

import (
	"fmt"
	"strings"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

// OpLog 是操作日志，字段与 Zadig 的 operation_logs 一致。
type OpLog struct {
	ID          string   `json:"id"`
	Username    string   `json:"username"`
	ProductName string   `json:"product_name"`
	Method      string   `json:"method"`
	Function    string   `json:"function"`
	Scene       string   `json:"scene"`
	Targets     []string `json:"targets"`
	Name        string   `json:"name"`
	NameEn      string   `json:"name_en"`
	RequestBody string   `json:"request_body"`
	BodyType    string   `json:"body_type"`
	Status      int      `json:"status"`
	CreatedAt   int64    `json:"created_at"`
}

// audit 记一条操作日志。target 是被操作的对象（环境操作时就是环境名，按它过滤环境的“变更记录”）。
func (s *Server) audit(c *httpx.Ctx, project, method, function, target, body string) {
	n, err := s.DB.Next("oplog")
	if err != nil {
		return
	}
	scene := "project"
	if strings.Contains(function, "环境") {
		scene = "environment"
	}
	user := c.User
	if strings.HasPrefix(c.R.URL.Path, "/openapi/") {
		user += "(OpenAPI)"
	}
	l := OpLog{ID: fmt.Sprintf("%024x", n), Username: user, ProductName: project, Method: method, Function: function, Scene: scene, Targets: []string{target}, Name: target, NameEn: target,
		RequestBody: body, BodyType: "json", Status: 200, CreatedAt: now()}
	_ = s.DB.Put("oplog", l.ID, project, n, l)
}

func (s *Server) routesOps(r *httpx.Router) {
	// 环境的变更记录（Zadig 前端用的内部接口）
	r.GET("/api/environment/operations", func(c *httpx.Ctx) error {
		project := c.Query("projectName")
		if project == "" {
			return httpx.BadRequest("projectName can't be nil")
		}
		logs, err := store.List[OpLog](s.DB, "oplog", project, true, 0, 0)
		if err != nil {
			return httpx.Internal(err)
		}
		env := c.Query("envName")
		filtered := []OpLog{}
		for _, l := range logs {
			if l.Scene != "environment" {
				continue
			}
			if env != "" && !contains(l.Targets, env) {
				continue
			}
			filtered = append(filtered, l)
		}
		page, size := c.QueryInt("page", 1), c.QueryInt("pageSize", 50)
		if page < 1 {
			page = 1
		}
		lo, hi := (page-1)*size, page*size
		if lo > len(filtered) {
			lo = len(filtered)
		}
		if hi > len(filtered) {
			hi = len(filtered)
		}
		c.W.Header().Set("X-Total", fmt.Sprint(len(filtered)))
		return c.OK(map[string]any{"operation_logs": filtered[lo:hi], "total": len(filtered), "i18n": map[string]any{}})
	})
}
