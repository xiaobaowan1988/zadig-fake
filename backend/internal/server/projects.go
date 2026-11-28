package server

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

/* ------------------------------ 模型 ------------------------------ */

// KV 是变量（全局变量、服务变量、构建变量）。
type KV struct {
	Key             string   `json:"key"`
	Value           any      `json:"value"`
	Type            string   `json:"type,omitempty"`
	Options         []string `json:"options,omitempty"`
	Desc            string   `json:"desc,omitempty"`
	RelatedServices []string `json:"related_services,omitempty"`
}

func (k KV) Str() string { return fmt.Sprint(k.Value) }

type Project struct {
	Name        string `json:"project_name"`
	Key         string `json:"project_key"`
	Description string `json:"description"`
	DeployType  string `json:"deploy_type"`
	IsPublic    bool   `json:"is_public,omitempty"`
	CreatedAt   int64  `json:"-"`
}

const allProjects = "<all_projects>"

type Registry struct {
	ID        string   `json:"registry_id"`
	Address   string   `json:"address"`
	Provider  string   `json:"provider"`
	Region    string   `json:"region"`
	Namespace string   `json:"namespace"`
	IsDefault bool     `json:"is_default"`
	AccessKey string   `json:"access_key,omitempty"`
	SecretKey string   `json:"secret_key,omitempty"`
	EnableTLS bool     `json:"enable_tls,omitempty"`
	Projects  []string `json:"projects,omitempty"`
}

// public 去掉密钥，只保留接口返回的字段。
func (r Registry) public() Registry {
	return Registry{ID: r.ID, Address: r.Address, Provider: r.Provider, Region: r.Region, Namespace: r.Namespace, IsDefault: r.IsDefault}
}

// Service 是服务模板：一份带 {{.变量}} 的 YAML。
type Service struct {
	Project    string `json:"project"`
	Name       string `json:"service_name"`
	Production bool   `json:"production"`
	Yaml       string `json:"yaml"`
	Vars       []KV   `json:"variable_yaml"`
	Revision   int    `json:"revision"`
	UpdatedAt  int64  `json:"update_time"`
	UpdatedBy  string `json:"update_by"`
}

type ContainerBrief struct {
	Name      string `json:"name"`
	Image     string `json:"image"`
	ImageName string `json:"image_name"`
}

type ServiceBrief struct {
	Name       string           `json:"service_name"`
	Source     string           `json:"source"`
	Type       string           `json:"type"`
	Containers []ContainerBrief `json:"containers"`
}

type ServiceModule struct {
	Name   string `json:"service_name"`
	Module string `json:"service_module"`
}

// Build 是构建配置；字段与 OpenAPI 创建请求一致，另外记录更新信息。
type Build struct {
	Name           string           `json:"name"`
	ProjectKey     string           `json:"project_key"`
	Services       []ServiceModule  `json:"services"`
	Infrastructure string           `json:"infrastructure"`
	BuildOS        string           `json:"build_os"`
	Installs       []map[string]any `json:"installs,omitempty"`
	RepoInfo       []RepoInput      `json:"repo_info,omitempty"`
	Parameters     []KV             `json:"parameters,omitempty"`
	ScriptType     string           `json:"script_type"`
	BuildScript    string           `json:"build_script"`
	DockerBuild    map[string]any   `json:"docker_build_step,omitempty"`
	Advanced       *BuildAdvanced   `json:"advanced_settings,omitempty"`
	UpdateBy       string           `json:"update_by"`
	UpdateTime     int64            `json:"update_time"`
}

type BuildAdvanced struct {
	Timeout      int64          `json:"timeout"`
	CacheSetting *CacheSetting  `json:"cache_setting,omitempty"`
	ClusterName  string         `json:"cluster_name"`
	Spec         map[string]any `json:"resource_spec,omitempty"`
	Privileged   bool           `json:"privileged_mode,omitempty"`
	Outputs      []string       `json:"outputs,omitempty"`
}

type CacheSetting struct {
	Enabled  bool   `json:"enabled"`
	CacheDir string `json:"cache_dir"`
}

// RepoInput 是代码源里一个仓库的引用（分支 / Tag / Commit / PR 互斥）。
type RepoInput struct {
	CodeHostName  string `json:"codehost_name"`
	RepoNamespace string `json:"repo_namespace"`
	RepoName      string `json:"repo_name"`
	Branch        string `json:"branch"`
	Tag           string `json:"tag"`
	PRs           []int  `json:"prs,omitempty"`
	EnableCommit  bool   `json:"enable_commit"`
	CommitID      string `json:"commit_id"`
	RemoteName    string `json:"remote_name"`
	CheckoutPath  string `json:"checkout_path"`
	HostType      string `json:"-"`
	Auth          string `json:"-"`                 // base64(user:token)，由代码源解析得到
	Address       string `json:"address,omitempty"` // git 地址（zadig-lite 没有代码源集成，直接给仓库 URL）
}

/* ------------------------------ 存取 ------------------------------ */

func (s *Server) project(key string) (*Project, error) {
	var p Project
	ok, err := s.DB.Get("project", key, &p)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("project %q does not exist", key)
	}
	return &p, nil
}

func (s *Server) requireProjectKey(c *httpx.Ctx) (string, error) {
	k := c.Query("projectKey")
	if k == "" {
		return "", httpx.BadRequest("projectKey is empty")
	}
	if _, err := s.project(k); err != nil {
		return "", err
	}
	return k, nil
}

func svcID(project, name string, production bool) string {
	if production {
		return project + "/p/" + name
	}
	return project + "/" + name
}

func (s *Server) getService(project, name string, production bool) (*Service, error) {
	var sv Service
	ok, err := s.DB.Get("service", svcID(project, name, production), &sv)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("service %q not found in project %q", name, project)
	}
	return &sv, nil
}

func (s *Server) listServices(project string, production bool) ([]Service, error) {
	all, err := store.List[Service](s.DB, "service", project, false, 0, 0)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	out := all[:0]
	for _, sv := range all {
		if sv.Production == production {
			out = append(out, sv)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

/* ------------------------------ 路由 ------------------------------ */

var keyRe = regexp.MustCompile(`^[a-z\d-]+$`)

func (s *Server) routesProjects(r *httpx.Router) {
	// 项目
	r.POST("/openapi/projects/project", func(c *httpx.Ctx) error {
		var req struct {
			ProjectName string `json:"project_name"`
			ProjectKey  string `json:"project_key"`
			IsPublic    bool   `json:"is_public"`
			Description string `json:"description"`
			ProjectType string `json:"project_type"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.ProjectName == "" {
			return httpx.BadRequest("project_name cannot be empty")
		}
		if !keyRe.MatchString(req.ProjectKey) {
			return httpx.BadRequest(`project key should match regex: ^[a-z-\d]+$`)
		}
		if req.ProjectType != "yaml" && req.ProjectType != "loaded" {
			return httpx.BadRequest("unsupported project type %q (zadig-lite supports yaml projects)", req.ProjectType)
		}
		var existing Project
		if ok, _ := s.DB.Get("project", req.ProjectKey, &existing); ok {
			return httpx.Conflict("project %q already exists", req.ProjectKey)
		}
		p := Project{Name: req.ProjectName, Key: req.ProjectKey, Description: req.Description, DeployType: "k8s", IsPublic: req.IsPublic, CreatedAt: now()}
		if err := s.DB.Put("project", p.Key, "", p.CreatedAt, p); err != nil {
			return httpx.Internal(err)
		}
		return c.Success()
	})
	r.GET("/openapi/projects/project", func(c *httpx.Ctx) error {
		ps, err := store.List[Project](s.DB, "project", "", false, 0, 0)
		if err != nil {
			return httpx.Internal(err)
		}
		return c.OK(map[string]any{"total": len(ps), "projects": ps})
	})
	r.GET("/openapi/projects/project/detail", func(c *httpx.Ctx) error {
		p, err := s.project(c.Query("projectKey"))
		if err != nil {
			return err
		}
		return c.OK(p)
	})
	r.DELETE("/openapi/projects/project", func(c *httpx.Ctx) error {
		k := c.Query("projectKey")
		if _, err := s.project(k); err != nil {
			return err
		}
		envs, _ := store.List[Env](s.DB, "env", k, false, 0, 0)
		if len(envs) > 0 {
			return httpx.BadRequest("project %q still has %d environment(s), delete them first", k, len(envs))
		}
		for _, kind := range []string{"service", "build", "workflow", "view"} {
			docs, _ := store.List[map[string]any](s.DB, kind, k, false, 0, 0)
			_ = docs
		}
		_ = s.DB.Delete("project", k)
		return c.Success()
	})

	// 镜像仓库
	r.POST("/openapi/system/registry", func(c *httpx.Ctx) error {
		var req Registry
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.Address == "" {
			return httpx.BadRequest("address cannot be empty")
		}
		if req.Namespace == "" {
			return httpx.BadRequest("namespace cannot be empty")
		}
		if req.Provider == "" {
			req.Provider = "native"
		}
		// 与 Zadig 的差异：OpenAPI 创建时不能指定适用项目，Zadig 里创建出来对任何项目都不可见；
		// 这里默认对所有项目可见，也可以显式传 projects。
		if len(req.Projects) == 0 {
			req.Projects = []string{allProjects}
		}
		id, err := s.DB.Next("registry")
		if err != nil {
			return httpx.Internal(err)
		}
		req.ID = fmt.Sprintf("%024x", id)
		if req.IsDefault {
			s.clearDefaultRegistry()
		}
		return orInternal(s.DB.Put("registry", req.ID, "", id, req), c.Success)
	})
	r.GET("/openapi/system/registry/project", func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		regs, _ := store.List[Registry](s.DB, "registry", "", false, 0, 0)
		out := []Registry{}
		for _, rg := range regs {
			if contains(rg.Projects, allProjects) || contains(rg.Projects, k) {
				out = append(out, rg.public())
			}
		}
		return c.OK(out)
	})
	r.GET("/openapi/system/registry/:id", func(c *httpx.Ctx) error {
		rg, err := s.registry(c.Param("id"))
		if err != nil {
			return err
		}
		return c.OK(rg.public())
	})
	r.PUT("/openapi/system/registry/:id", func(c *httpx.Ctx) error {
		rg, err := s.registry(c.Param("id"))
		if err != nil {
			return err
		}
		var req Registry
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.Address != "" {
			rg.Address = req.Address
		}
		if req.Namespace != "" {
			rg.Namespace = req.Namespace
		}
		if req.Provider != "" {
			rg.Provider = req.Provider
		}
		if req.Region != "" {
			rg.Region = req.Region
		}
		if req.AccessKey != "" {
			rg.AccessKey = req.AccessKey
		}
		if req.SecretKey != "" {
			rg.SecretKey = req.SecretKey
		}
		if len(req.Projects) > 0 {
			rg.Projects = req.Projects
		}
		if req.IsDefault {
			s.clearDefaultRegistry()
			rg.IsDefault = true
		}
		return orInternal(s.DB.Put("registry", rg.ID, "", 0, rg), c.Success)
	})
	r.GET("/openapi/system/registry", func(c *httpx.Ctx) error {
		regs, _ := store.List[Registry](s.DB, "registry", "", false, 0, 0)
		out := []Registry{}
		for _, rg := range regs {
			out = append(out, rg.public())
		}
		return c.OK(out)
	})

	// 集群：zadig-lite 只管理本集群
	r.GET("/openapi/system/cluster", func(c *httpx.Ctx) error {
		return c.OK([]map[string]any{{
			"cluster_id": LocalClusterID, "name": s.Cfg.ClusterName, "production": false, "description": "", "provider": 0,
			"provider_name": "标准 Kubernetes 集群", "created_by": "system", "created_time": 0, "local": true, "status": "normal",
			"type": "agent", "project_names": []string{allProjects},
		}})
	})

	// 服务模板（K8s YAML）
	create := func(production bool) httpx.HandlerFunc {
		return func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			var req struct {
				ServiceName  string `json:"service_name"`
				Production   bool   `json:"production"`
				Yaml         string `json:"yaml"`
				VariableYaml []KV   `json:"variable_yaml"`
			}
			if err := c.Bind(&req); err != nil {
				return err
			}
			if req.ServiceName == "" || req.Yaml == "" {
				return httpx.BadRequest("service_name and yaml cannot be empty")
			}
			if _, err := containersOf(req.Yaml); err != nil {
				return httpx.BadRequest("invalid yaml: %v", err)
			}
			id := svcID(k, req.ServiceName, production)
			var ex Service
			if ok, _ := s.DB.Get("service", id, &ex); ok {
				return httpx.Conflict("service %q already exists", req.ServiceName)
			}
			sv := Service{Project: k, Name: req.ServiceName, Production: production, Yaml: req.Yaml, Vars: req.VariableYaml, Revision: 1, UpdatedAt: now(), UpdatedBy: c.User}
			if err := s.DB.Put("service", id, k, sv.UpdatedAt, sv); err != nil {
				return httpx.Internal(err)
			}
			s.audit(c, k, "新增", "项目管理-测试服务", sv.Name, "")
			return c.Success()
		}
	}
	list := func(production bool) httpx.HandlerFunc {
		return func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			svcs, err := s.listServices(k, production)
			if err != nil {
				return err
			}
			out := []ServiceBrief{}
			for _, sv := range svcs {
				cs, _ := containersOf(sv.Yaml)
				if cs == nil {
					cs = []ContainerBrief{}
				}
				out = append(out, ServiceBrief{Name: sv.Name, Source: "spock", Type: "k8s", Containers: cs})
			}
			return c.OK(out)
		}
	}
	r.POST("/openapi/service/yaml/raw", create(false))
	r.POST("/openapi/service/yaml/production/raw", create(true))
	r.GET("/openapi/service/yaml/services", list(false))
	r.GET("/openapi/service/yaml/production/services", list(true))
	get := func(production bool) httpx.HandlerFunc {
		return func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			sv, err := s.getService(k, c.Param("name"), production)
			if err != nil {
				return err
			}
			cs, _ := containersOf(sv.Yaml)
			return c.OK(map[string]any{"service_name": sv.Name, "yaml": sv.Yaml, "variable_yaml": sv.Vars, "revision": sv.Revision, "containers": cs, "update_by": sv.UpdatedBy, "update_time": sv.UpdatedAt})
		}
	}
	r.GET("/openapi/service/yaml/production/:name", get(true))
	r.GET("/openapi/service/yaml/:name", get(false))
	update := func(production bool) httpx.HandlerFunc {
		return func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			sv, err := s.getService(k, c.Param("name"), production)
			if err != nil {
				return err
			}
			var req struct {
				Yaml string `json:"yaml"`
			}
			if err := c.Bind(&req); err != nil {
				return err
			}
			if req.Yaml == "" {
				return httpx.BadRequest("yaml cannot be empty")
			}
			if _, err := containersOf(req.Yaml); err != nil {
				return httpx.BadRequest("invalid yaml: %v", err)
			}
			sv.Yaml, sv.Revision, sv.UpdatedAt, sv.UpdatedBy = req.Yaml, sv.Revision+1, now(), c.User
			if err := s.DB.Put("service", svcID(k, sv.Name, production), k, sv.UpdatedAt, sv); err != nil {
				return httpx.Internal(err)
			}
			s.audit(c, k, "更新", "项目管理-测试服务", sv.Name, "")
			return c.Success()
		}
	}
	r.PUT("/openapi/service/yaml/production/:name", update(true))
	r.PUT("/openapi/service/yaml/:name", update(false))
	del := func(production bool) httpx.HandlerFunc {
		return func(c *httpx.Ctx) error {
			k, err := s.requireProjectKey(c)
			if err != nil {
				return err
			}
			if _, err := s.getService(k, c.Param("name"), production); err != nil {
				return err
			}
			envs, _ := store.List[Env](s.DB, "env", k, false, 0, 0)
			for _, e := range envs {
				if e.Production != production {
					continue
				}
				if _, ok := s.envServiceRecord(k, e.Name, production, c.Param("name")); ok {
					return httpx.BadRequest("service %q is still deployed in environment %q", c.Param("name"), e.Name)
				}
			}
			_ = s.DB.Delete("service", svcID(k, c.Param("name"), production))
			s.audit(c, k, "删除", "项目管理-测试服务", c.Param("name"), "")
			return c.Success()
		}
	}
	r.DELETE("/openapi/service/yaml/production/:name", del(true))
	r.DELETE("/openapi/service/yaml/:name", del(false))

	// 构建
	r.POST("/openapi/build", func(c *httpx.Ctx) error {
		var b Build
		if err := c.Bind(&b); err != nil {
			return err
		}
		if b.Name == "" || b.ProjectKey == "" {
			return httpx.BadRequest("build name and project key cannot be empty")
		}
		if _, err := s.project(b.ProjectKey); err != nil {
			return err
		}
		if b.Infrastructure == "" || b.BuildOS == "" || b.ScriptType == "" {
			return httpx.BadRequest("infrastructure, build_os and script_type are required")
		}
		if b.Infrastructure != "kubernetes" {
			return httpx.BadRequest("unsupported infrastructure %q (zadig-lite runs builds on kubernetes)", b.Infrastructure)
		}
		if b.Advanced != nil && b.Advanced.ClusterName != "" && b.Advanced.ClusterName != s.Cfg.ClusterName {
			return httpx.BadRequest("failed to find cluster of name: %s", b.Advanced.ClusterName)
		}
		id := b.ProjectKey + "/" + b.Name
		var ex Build
		if ok, _ := s.DB.Get("build", id, &ex); ok {
			return httpx.Conflict("build %q already exists", b.Name)
		}
		b.UpdateBy, b.UpdateTime = c.User, now()
		if err := s.DB.Put("build", id, b.ProjectKey, b.UpdateTime, b); err != nil {
			return httpx.Internal(err)
		}
		s.audit(c, b.ProjectKey, "新增", "项目管理-构建", b.Name, "")
		return c.Success()
	})
	r.PUT("/openapi/build", func(c *httpx.Ctx) error {
		var b Build
		if err := c.Bind(&b); err != nil {
			return err
		}
		id := b.ProjectKey + "/" + b.Name
		var ex Build
		if ok, _ := s.DB.Get("build", id, &ex); !ok {
			return httpx.BadRequest("build %q not found", b.Name)
		}
		b.UpdateBy, b.UpdateTime = c.User, now()
		if err := s.DB.Put("build", id, b.ProjectKey, b.UpdateTime, b); err != nil {
			return httpx.Internal(err)
		}
		return c.Success()
	})
	r.GET("/openapi/build", func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		bs, err := store.List[Build](s.DB, "build", k, false, 0, 0)
		if err != nil {
			return httpx.Internal(err)
		}
		type brief struct {
			Name           string          `json:"name"`
			ProjectKey     string          `json:"project_key"`
			Source         string          `json:"source"`
			UpdateBy       string          `json:"update_by"`
			UpdateTime     int64           `json:"update_time"`
			TargetServices []ServiceModule `json:"target_services"`
		}
		out := make([]brief, 0, len(bs))
		for _, b := range bs {
			ts := b.Services
			if ts == nil {
				ts = []ServiceModule{}
			}
			out = append(out, brief{b.Name, b.ProjectKey, "zadig", b.UpdateBy, b.UpdateTime, ts})
		}
		return c.OK(map[string]any{"total": len(out), "builds": out})
	})
	r.GET("/openapi/build/:name/detail", func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		b, err := s.getBuild(k, c.Param("name"))
		if err != nil {
			return err
		}
		return c.OK(b)
	})
	r.DELETE("/openapi/build", func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		name := c.Query("name")
		if _, err := s.getBuild(k, name); err != nil {
			return err
		}
		_ = s.DB.Delete("build", k+"/"+name)
		return c.Success()
	})

	// 版本管理 / 测试 / 代码扫描：zadig-lite 不做这几块，但接口要有明确的答复
	r.GET("/openapi/delivery/releases", func(c *httpx.Ctx) error {
		return c.OK(map[string]any{"total": 0, "list": []any{}})
	})
	r.GET("/openapi/quality/testing/:name", func(c *httpx.Ctx) error { return httpx.BadRequest("invalid params") })
	r.GET("/openapi/quality/testing/:name/task/:id", func(c *httpx.Ctx) error { return httpx.BadRequest("invalid params") })
	r.GET("/openapi/quality/codescan/:name/task/:id", func(c *httpx.Ctx) error { return httpx.BadRequest("invalid params") })
}

func (s *Server) getBuild(project, name string) (*Build, error) {
	var b Build
	ok, err := s.DB.Get("build", project+"/"+name, &b)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("build %q not found in project %q", name, project)
	}
	return &b, nil
}

func (s *Server) registry(id string) (*Registry, error) {
	var rg Registry
	ok, err := s.DB.Get("registry", id, &rg)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("registry %q not found", id)
	}
	return &rg, nil
}

func (s *Server) clearDefaultRegistry() {
	regs, _ := store.List[Registry](s.DB, "registry", "", false, 0, 0)
	for _, rg := range regs {
		if rg.IsDefault {
			rg.IsDefault = false
			_ = s.DB.Put("registry", rg.ID, "", 0, rg)
		}
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func orInternal(err error, ok func() error) error {
	if err != nil {
		return httpx.Internal(err)
	}
	return ok()
}

// ensureSystem 在启动时准备任务要用的命名空间。
func (s *Server) ensureSystem(ctx context.Context) error {
	return s.ensureNamespace(ctx, s.Cfg.JobNamespace)
}

// imageNameOf 取镜像名（去掉仓库地址和 tag），与 Zadig 的 image_name 一致。
func imageNameOf(image string) string {
	i := strings.LastIndex(image, "/")
	if i >= 0 {
		image = image[i+1:]
	}
	if j := strings.Index(image, "@"); j >= 0 {
		image = image[:j]
	}
	if j := strings.Index(image, ":"); j >= 0 {
		image = image[:j]
	}
	return image
}
