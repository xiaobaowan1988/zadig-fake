package server

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

// Workflow 是完整的工作流模型。用 map 保存是为了原样保留前端编辑器带来的、后端不认识的字段（run_policy、error_policy 等）。
type Workflow map[string]any

func (w Workflow) str(k string) string { s, _ := w[k].(string); return s }
func (w Workflow) num(k string) int64 {
	switch v := w[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}
func (w Workflow) key() string     { return w.str("name") }
func (w Workflow) project() string { return w.str("project") }

// stages 返回阶段列表，每个阶段是 map。
func (w Workflow) stages() []map[string]any {
	var out []map[string]any
	list, _ := w["stages"].([]any)
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func jobsOf(stage map[string]any) []map[string]any {
	var out []map[string]any
	list, _ := stage["jobs"].([]any)
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func jstr(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func jspec(job map[string]any) map[string]any {
	sp, _ := job["spec"].(map[string]any)
	if sp == nil {
		sp = map[string]any{}
		job["spec"] = sp
	}
	return sp
}

func deepCopy(w Workflow) Workflow {
	b, _ := json.Marshal(w)
	var out Workflow
	_ = json.Unmarshal(b, &out)
	return out
}

// supportedJobTypes 是 zadig-lite 能执行的任务类型。
var supportedJobTypes = map[string]bool{"zadig-build": true, "zadig-deploy": true, "freestyle": true, "notification": true}

var wfKeyRe = regexp.MustCompile(`^[a-z\d-]+$`)

func (s *Server) getWorkflow(name string) (Workflow, error) {
	var w Workflow
	ok, err := s.DB.Get("workflow", name, &w)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("workflow %q not found", name)
	}
	return w, nil
}

func (s *Server) workflowInProject(c *httpx.Ctx, name string) (Workflow, error) {
	k, err := s.requireProjectKey(c)
	if err != nil {
		return nil, err
	}
	w, err := s.getWorkflow(name)
	if err != nil {
		return nil, err
	}
	if w.project() != k {
		return nil, httpx.BadRequest("workflow does not belong to the specified project")
	}
	return w, nil
}

// validateWorkflow 校验并规范化请求里的工作流模型。
func (s *Server) validateWorkflow(w Workflow, creating bool) error {
	if !wfKeyRe.MatchString(w.key()) {
		return httpx.BadRequest("workflow name should match regex: ^[a-z-\\d]+$")
	}
	if w.str("display_name") == "" {
		w["display_name"] = w.key()
	}
	if _, err := s.project(w.project()); err != nil {
		return err
	}
	// 并发：-1 不限，1 串行，N>1 最多 N 个；缺省/0 按 1
	if lim := w.num("concurrency_limit"); lim == 0 || lim < -1 {
		w["concurrency_limit"] = 1
	}
	if w["params"] == nil {
		w["params"] = []any{}
	}
	stageNames, jobNames := map[string]bool{}, map[string]bool{}
	for i, st := range w.stages() {
		name := jstr(st, "name")
		if name == "" {
			return httpx.BadRequest("stage %d has no name", i+1)
		}
		if stageNames[name] {
			return httpx.BadRequest("duplicate stage name %q", name)
		}
		stageNames[name] = true
		for _, j := range jobsOf(st) {
			jn, jt := jstr(j, "name"), jstr(j, "type")
			if jn == "" {
				return httpx.BadRequest("a job in stage %q has no name", name)
			}
			if jobNames[jn] {
				return httpx.BadRequest("duplicate job name %q", jn)
			}
			jobNames[jn] = true
			if !supportedJobTypes[jt] {
				return httpx.BadRequest("job %q: type %q is not supported by zadig-lite (supported: zadig-build, zadig-deploy, freestyle, notification)", jn, jt)
			}
			if err := s.validateJobSpec(w.project(), j); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) validateJobSpec(project string, j map[string]any) error {
	jn, sp := jstr(j, "name"), jspec(j)
	switch jstr(j, "type") {
	case "zadig-build":
		for _, key := range []string{"service_and_builds_options", "service_and_builds", "default_service_and_builds"} {
			list, _ := sp[key].([]any)
			for _, x := range list {
				m, _ := x.(map[string]any)
				bn := jstr(m, "build_name")
				if bn == "" {
					return httpx.BadRequest("job %q: a service in %s has no build_name", jn, key)
				}
				if _, err := s.getBuild(project, bn); err != nil {
					return httpx.BadRequest("job %q: %v", jn, err)
				}
			}
		}
	case "freestyle":
		if jstr(sp, "script") == "" {
			if st := jstr(sp, "script_type"); st != "" && st != "shell" {
				return httpx.BadRequest("job %q: script type %q is not supported", jn, st)
			}
		}
	}
	return nil
}

/* ------------------------------ 路由 ------------------------------ */

func (s *Server) routesWorkflows(r *httpx.Router) {
	const wf = "/openapi/workflows"
	r.GET(wf, func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		ws, err := store.List[Workflow](s.DB, "workflow", k, false, 0, 0)
		if err != nil {
			return httpx.Internal(err)
		}
		allowed := map[string]bool{}
		if vn := c.Query("viewName"); vn != "" {
			var v View
			if ok, _ := s.DB.Get("view", k+"/"+vn, &v); ok {
				for _, x := range v.Workflows {
					allowed[x.Key] = true
				}
			}
		}
		type brief struct {
			Key        string `json:"workflow_key"`
			Name       string `json:"workflow_name"`
			UpdateBy   string `json:"update_by"`
			UpdateTime int64  `json:"update_time"`
			Type       string `json:"type"`
		}
		out := []brief{}
		for _, w := range ws {
			if len(allowed) > 0 && !allowed[w.key()] {
				continue
			}
			out = append(out, brief{w.key(), w.str("display_name"), w.str("updated_by"), w.num("update_time"), "custom"})
		}
		return c.OK(map[string]any{"workflows": out})
	})

	// 创建 / 更新 / 删除：请求体是内部的 WorkflowV4 模型（name/display_name/project/stages…）
	r.POST(wf+"/custom", func(c *httpx.Ctx) error {
		var w Workflow
		if err := c.Bind(&w); err != nil {
			return err
		}
		if w.project() == "" {
			w["project"] = c.Query("projectKey")
		}
		if err := s.validateWorkflow(w, true); err != nil {
			return err
		}
		var ex Workflow
		if ok, _ := s.DB.Get("workflow", w.key(), &ex); ok {
			return httpx.Conflict("workflow %q already exists", w.key())
		}
		t := now()
		w["created_by"], w["create_time"], w["updated_by"], w["update_time"] = c.User, t, c.User, t
		if err := s.DB.Put("workflow", w.key(), w.project(), t, w); err != nil {
			return httpx.Internal(err)
		}
		s.audit(c, w.project(), "新建", "自定义工作流", w.key(), "")
		return c.Success()
	})
	r.PUT(wf+"/custom/:name", func(c *httpx.Ctx) error {
		old, err := s.getWorkflow(c.Param("name"))
		if err != nil {
			return err
		}
		var w Workflow
		if err := c.Bind(&w); err != nil {
			return err
		}
		w["name"], w["project"] = old.key(), old.project() // 标识和所属项目不可改
		if err := s.validateWorkflow(w, false); err != nil {
			return err
		}
		w["created_by"], w["create_time"] = old.str("created_by"), old.num("create_time")
		w["updated_by"], w["update_time"] = c.User, now()
		if err := s.DB.Put("workflow", w.key(), w.project(), now(), w); err != nil {
			return httpx.Internal(err)
		}
		s.audit(c, w.project(), "更新", "自定义工作流", w.key(), "")
		return c.Success()
	})
	r.DELETE(wf+"/custom", func(c *httpx.Ctx) error {
		key := c.Query("workflowKey")
		if key == "" {
			return httpx.BadRequest("workflowKey is required")
		}
		w, err := s.workflowInProject(c, key)
		if err != nil {
			return err
		}
		if s.hasRunningTask(key) {
			return httpx.BadRequest("workflow %q has running tasks, cancel them first", key)
		}
		_ = s.DB.Delete("workflow", key)
		_ = s.DB.DeletePrefix("task", key+"#")
		_ = s.DB.DeletePrefix("taskspec", key+"#")
		// 视图里的引用一并去掉
		views, _ := store.List[View](s.DB, "view", w.project(), false, 0, 0)
		for _, v := range views {
			kept := v.Workflows[:0]
			for _, x := range v.Workflows {
				if x.Key != key {
					kept = append(kept, x)
				}
			}
			if len(kept) != len(v.Workflows) {
				v.Workflows = kept
				_ = s.DB.Put("view", v.Project+"/"+v.Name, v.Project, v.UpdateTime, v)
			}
		}
		s.audit(c, w.project(), "删除", "自定义工作流", key, "")
		return c.Success()
	})

	r.GET(wf+"/custom/:name/detail", func(c *httpx.Ctx) error {
		w, err := s.workflowInProject(c, c.Param("name"))
		if err != nil {
			return err
		}
		return c.OK(workflowDetail(w))
	})
	r.GET(wf+"/custom/:name/task/preset", func(c *httpx.Ctx) error {
		w, err := s.workflowInProject(c, c.Param("name"))
		if err != nil {
			return err
		}
		p, err := s.preset(c, w)
		if err != nil {
			return err
		}
		return c.OK(p)
	})

	s.routesTasks(r)
	s.routesViews(r)
}

// workflowDetail 是 OpenAPI 详情的形状（workflow_key / workflow_name / stages[].jobs 只在非空时出现）。
func workflowDetail(w Workflow) map[string]any {
	stages := []any{}
	for _, st := range w.stages() {
		out := map[string]any{"name": jstr(st, "name")}
		if p, _ := st["parallel"].(bool); p {
			out["parallel"] = true
		}
		if js := jobsOf(st); len(js) > 0 {
			out["jobs"] = st["jobs"]
		}
		stages = append(stages, out)
	}
	params, _ := w["params"].([]any)
	if params == nil {
		params = []any{}
	}
	return map[string]any{
		"workflow_key": w.key(), "workflow_name": w.str("display_name"), "project_key": w.project(), "description": w.str("description"),
		"created_by": w.str("created_by"), "create_time": w.num("create_time"), "updated_by": w.str("updated_by"), "update_time": w.num("update_time"),
		"params": params, "stages": stages, "notify_ctls": []any{}, "share_storages": []any{}, "concurrency_limit": w.num("concurrency_limit"),
	}
}

/* ------------------------------ 预设（执行表单用） ------------------------------ */

// preset 返回执行时用的完整模型：参数带默认值，构建任务带候选服务，部署任务带可选环境和当前镜像。
func (s *Server) preset(c *httpx.Ctx, w Workflow) (Workflow, error) {
	p := deepCopy(w)
	params, _ := p["params"].([]any)
	for _, x := range params {
		if m, ok := x.(map[string]any); ok {
			if _, has := m["default"]; !has {
				m["default"] = m["value"]
				if m["default"] == nil {
					m["default"] = ""
				}
			}
			if _, has := m["is_credential"]; !has {
				m["is_credential"] = false
			}
		}
	}
	for _, st := range p.stages() {
		if _, ok := st["approval"]; !ok {
			st["approval"] = nil
		}
		if _, ok := st["manual_exec"]; !ok {
			st["manual_exec"] = nil
		}
		if _, ok := st["parallel"]; !ok {
			st["parallel"] = false
		}
		for _, j := range jobsOf(st) {
			if _, ok := j["skipped"]; !ok {
				j["skipped"] = false
			}
			var err error
			switch jstr(j, "type") {
			case "zadig-build":
				err = s.presetBuildJob(p.project(), j)
			case "zadig-deploy":
				err = s.presetDeployJob(c, p.project(), j)
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

func asList(v any) []any { l, _ := v.([]any); return l }

func (s *Server) presetBuildJob(project string, j map[string]any) error {
	sp := jspec(j)
	opts := asList(sp["service_and_builds_options"])
	if len(opts) == 0 { // 兼容只写了 service_and_builds 的配置：把它当作候选
		opts = asList(sp["service_and_builds"])
	}
	enriched := []any{}
	for _, x := range opts {
		m, _ := x.(map[string]any)
		cp := map[string]any{}
		for k, v := range m {
			cp[k] = v
		}
		b, err := s.getBuild(project, jstr(cp, "build_name"))
		if err != nil {
			return err
		}
		if jstr(cp, "service_name") == "" && len(b.Services) > 0 {
			cp["service_name"], cp["service_module"] = b.Services[0].Name, b.Services[0].Module
		}
		cp["repos"] = reposForPreset(b.RepoInfo)
		cp["key_vals"] = kvsForPreset(b.Parameters)
		if cp["image"] == nil {
			cp["image"] = ""
		}
		enriched = append(enriched, cp)
	}
	sp["service_and_builds_options"] = enriched
	if len(asList(sp["default_service_and_builds"])) == 0 {
		sp["default_service_and_builds"] = []any{}
	}
	sp["service_and_builds"] = []any{} // 本次运行的选择，由用户填写
	return nil
}

func reposForPreset(rs []RepoInput) []any {
	out := []any{}
	for _, r := range rs {
		out = append(out, map[string]any{"codehost_name": r.CodeHostName, "repo_namespace": r.RepoNamespace, "repo_name": r.RepoName, "branch": r.Branch, "tag": r.Tag,
			"prs": r.PRs, "enable_commit": r.EnableCommit, "commit_id": r.CommitID, "remote_name": r.RemoteName, "checkout_path": r.CheckoutPath, "address": r.Address})
	}
	return out
}

func kvsForPreset(kvs []KV) []any {
	out := []any{}
	for _, kv := range kvs {
		out = append(out, map[string]any{"key": kv.Key, "value": kv.Value, "type": orStr(kv.Type, "string"), "is_credential": false, "choice_option": kv.Options, "source": "runtime"})
	}
	return out
}

func orStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (s *Server) presetDeployJob(c *httpx.Ctx, project string, j map[string]any) error {
	sp := jspec(j)
	prod, _ := sp["production"].(bool)
	envs, err := store.List[Env](s.DB, "env", project, false, 0, 0)
	if err != nil {
		return httpx.Internal(err)
	}
	options := []any{}
	for i := range envs {
		e := &envs[i]
		if e.Production != prod {
			continue
		}
		svcs := []any{}
		ess, _ := s.envServices(e)
		sort.Slice(ess, func(a, b int) bool { return ess[a].Name < ess[b].Name })
		for _, es := range ess {
			ws, _ := s.workloadsOf(c.R.Context(), e, es.Name)
			mods := []any{}
			for _, w := range ws {
				for _, ct := range w.Containers {
					mods = append(mods, map[string]any{"service_module": ct.Name, "image": ct.Image, "image_name": imageNameOf(ct.Image)})
				}
			}
			svcs = append(svcs, map[string]any{"service_name": es.Name, "modules": mods, "deploy_strategy": "deploy", "deployed": true, "auto_sync": false})
		}
		options = append(options, map[string]any{"env": e.Name, "env_alias": e.Alias, "production": e.Production, "registry_id": e.RegistryID, "services": svcs})
	}
	sp["env_options"] = options
	if _, ok := sp["source"]; !ok {
		sp["source"] = "runtime"
	}
	if _, ok := sp["services"]; !ok {
		sp["services"] = []any{}
	}
	for _, k := range []string{"env", "job_name", "origin_job_name"} {
		if _, ok := sp[k]; !ok {
			sp[k] = ""
		}
	}
	return nil
}

/* ------------------------------ 视图 ------------------------------ */

type ViewWorkflow struct {
	Key  string `json:"workflow_key"`
	Type string `json:"workflow_type"`
}

type View struct {
	Name       string         `json:"name"`
	Project    string         `json:"project_key"`
	UpdateTime int64          `json:"update_time"`
	UpdateBy   string         `json:"update_by"`
	Workflows  []ViewWorkflow `json:"workflows"`
}

type viewReq struct {
	Name         string `json:"name"`
	ProjectKey   string `json:"project_key"`
	WorkflowList []struct {
		Key  string `json:"workflow_key"`
		Name string `json:"workflow_name"`
		Type string `json:"workflow_type"`
	} `json:"workflow_list"`
}

func (s *Server) viewFromReq(project, name string, req viewReq, user string) (View, error) {
	v := View{Name: name, Project: project, UpdateTime: now(), UpdateBy: user, Workflows: []ViewWorkflow{}}
	for _, x := range req.WorkflowList {
		w, err := s.getWorkflow(x.Key)
		if err != nil {
			return v, err
		}
		if w.project() != project {
			return v, httpx.BadRequest("workflow %q does not belong to project %q", x.Key, project)
		}
		v.Workflows = append(v.Workflows, ViewWorkflow{Key: x.Key, Type: "custom"})
	}
	return v, nil
}

func (s *Server) routesViews(r *httpx.Router) {
	const base = "/openapi/workflows/view"
	r.GET(base, func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		vs, err := store.List[View](s.DB, "view", k, false, 0, 0)
		if err != nil {
			return httpx.Internal(err)
		}
		return c.OK(vs)
	})
	r.POST(base, func(c *httpx.Ctx) error {
		var req viewReq
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.Name == "" || req.ProjectKey == "" {
			return httpx.BadRequest("name and project_key are required")
		}
		if _, err := s.project(req.ProjectKey); err != nil {
			return err
		}
		var ex View
		if ok, _ := s.DB.Get("view", req.ProjectKey+"/"+req.Name, &ex); ok {
			return httpx.Conflict("view %q already exists", req.Name)
		}
		v, err := s.viewFromReq(req.ProjectKey, req.Name, req, c.User)
		if err != nil {
			return err
		}
		return orInternal(s.DB.Put("view", v.Project+"/"+v.Name, v.Project, v.UpdateTime, v), c.Success)
	})
	r.PUT(base+"/:name", func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		var ex View
		if ok, _ := s.DB.Get("view", k+"/"+c.Param("name"), &ex); !ok {
			return httpx.BadRequest("view %q not found", c.Param("name"))
		}
		var req viewReq
		if err := c.Bind(&req); err != nil {
			return err
		}
		v, err := s.viewFromReq(k, c.Param("name"), req, c.User)
		if err != nil {
			return err
		}
		return orInternal(s.DB.Put("view", v.Project+"/"+v.Name, v.Project, v.UpdateTime, v), c.Success)
	})
	r.DELETE(base+"/:name", func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		var ex View
		if ok, _ := s.DB.Get("view", k+"/"+c.Param("name"), &ex); !ok {
			return httpx.BadRequest("view %q not found", c.Param("name"))
		}
		_ = s.DB.Delete("view", k+"/"+c.Param("name"))
		return c.Success()
	})
}

var _ = fmt.Sprint
var _ = strings.TrimSpace
