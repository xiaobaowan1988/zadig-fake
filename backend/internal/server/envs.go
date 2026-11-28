package server

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

func (s *Server) routesEnvs(r *httpx.Router) {
	const base = "/openapi/environments"
	// 生产环境放在前面：字面量 production 要先于 :name 匹配
	for _, prod := range []bool{true, false} {
		prod := prod
		pre := base
		if prod {
			pre = base + "/production"
		}
		r.GET(pre, s.listEnvs(prod))
		r.POST(pre, s.createEnv(prod))
		if prod {
			r.GET(pre+"/:name", s.envDetail(prod))
		}
	}
	r.GET(base+"/kube/events", s.kubeEvents)
	r.POST(base+"/scale", s.scale)
	for _, kind := range []string{"deployment", "statefulset", "job", "cronjob"} {
		kind := kind
		r.POST(base+"/image/"+kind+"/:envName", func(c *httpx.Ctx) error { return s.updateImage(c, kind) })
	}
	for _, prod := range []bool{true, false} {
		prod := prod
		pre := base
		if prod {
			pre = base + "/production"
		}
		r.GET(pre+"/service/yaml", s.exportYAML(prod))
		r.POST(pre+"/service/yaml", s.addServices(prod))
		r.DELETE(pre+"/service/yaml", s.deleteServices(prod))
	}
	for _, prod := range []bool{true, false} {
		prod := prod
		pre := base
		if prod {
			pre = base + "/production"
		}
		if !prod {
			r.GET(pre+"/:name", s.envDetail(prod))
		}
		r.PUT(pre+"/:name", s.updateEnv(prod))
		r.DELETE(pre+"/:name", s.deleteEnv(prod))
		r.GET(pre+"/:name/variable", s.getVars(prod))
		r.PUT(pre+"/:name/variable", s.putVars(prod))
		r.PUT(pre+"/:name/services", s.putServiceVars(prod))
		r.GET(pre+"/:name/service/:svc/pods", s.listPods(prod))
		r.POST(pre+"/:name/service/:svc/restart", s.restartService(prod))
		r.POST(pre+"/:name/pod/:pod/restart", s.restartPod(prod))
		r.GET(pre+"/:name/envcfgs", s.listCfgs(prod))
		r.POST(pre+"/:name/envcfgs", s.createCfg(prod))
		r.GET(pre+"/:name/envcfg/:cfg", s.getCfg(prod))
		r.DELETE(pre+"/:name/envcfg/:cfg", s.deleteCfg(prod))
	}
	unsupported := func(c *httpx.Ctx) error {
		return httpx.BadRequest("self-test (share) mode is not supported by zadig-lite")
	}
	r.POST(base+"/:name/share/enable", unsupported)
	r.DELETE(base+"/:name/share/enable", unsupported)
}

/* ------------------------------ 列表 / 详情 ------------------------------ */

type envBrief struct {
	Alias      string `json:"envName,omitempty"`
	Name       string `json:"env_key"`
	ClusterID  string `json:"cluster_id"`
	Namespace  string `json:"namespace"`
	Production bool   `json:"production"`
	RegistryID string `json:"registry_id"`
	Status     string `json:"status"`
	UpdateBy   string `json:"update_by"`
	UpdateTime int64  `json:"update_time"`
}

func (s *Server) listEnvs(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		all, err := store.List[Env](s.DB, "env", k, false, 0, 0)
		if err != nil {
			return httpx.Internal(err)
		}
		out := []envBrief{}
		for i := range all {
			e := all[i]
			if e.Production != prod {
				continue
			}
			out = append(out, envBrief{e.Alias, e.Name, e.ClusterID, e.Namespace, e.Production, e.RegistryID, s.currentEnvStatus(c.R.Context(), &e), e.UpdateBy, e.UpdateTime})
		}
		return c.OK(out)
	}
}

func (s *Server) envDetail(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		views, statuses, err := s.serviceViews(c.R.Context(), e)
		if err != nil {
			return err
		}
		vars := e.Vars
		if vars == nil {
			vars = []KV{}
		}
		out := map[string]any{
			"project_key": e.Project, "env_key": e.Name, "update_by": e.UpdateBy, "update_time": e.UpdateTime,
			"cluster_id": e.ClusterID, "namespace": e.Namespace, "registry_id": e.RegistryID, "global_variables": vars,
			"services": views, "status": envStatus(e, statuses),
		}
		if e.DeployMode != "" {
			out["deploy_mode"] = e.DeployMode
		}
		if e.Alias != "" { // 与 Zadig 一致：别名为空时不返回
			out["env_name"] = e.Alias
		}
		return c.OK(out)
	}
}

/* ------------------------------ 创建 / 更新 / 删除 ------------------------------ */

type createEnvReq struct {
	Production      bool   `json:"production"`
	ProjectKey      string `json:"project_key"`
	EnvKey          string `json:"env_key"`
	EnvName         string `json:"env_name"`
	ClusterID       string `json:"cluster_id"`
	Namespace       string `json:"namespace"`
	RegistryID      string `json:"registry_id"`
	GlobalVariables []KV   `json:"global_variables"`
	DeployMode      string `json:"deploy_mode"`
	Services        []struct {
		ServiceName string `json:"service_name"`
		VariableKvs []KV   `json:"variable_kvs"`
	} `json:"services"`
	EnvConfigs []struct {
		Name             string `json:"name"`
		CommonEnvCfgType string `json:"common_env_cfg_type"`
		YamlData         string `json:"yaml_data"`
	} `json:"env_configs"`
}

func (s *Server) createEnv(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		var req createEnvReq
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.ProjectKey == "" {
			req.ProjectKey = c.Query("projectKey")
		}
		for _, f := range [][2]string{{req.ProjectKey, "project key"}, {req.EnvKey, "env key"}, {req.ClusterID, "cluster_id"}, {req.Namespace, "namespace"}, {req.RegistryID, "registry_id"}} {
			if f[0] == "" {
				return httpx.BadRequest("%s is required", f[1])
			}
		}
		if !keyRe.MatchString(req.EnvKey) {
			return httpx.BadRequest("env key should match regex: ^[a-z-\\d]+$")
		}
		if _, err := s.project(req.ProjectKey); err != nil {
			return err
		}
		if req.ClusterID != LocalClusterID {
			return httpx.BadRequest("cluster %q not found", req.ClusterID)
		}
		if _, err := s.registry(req.RegistryID); err != nil {
			return err
		}
		req.Production = prod
		var ex Env
		if ok, _ := s.DB.Get("env", envID(req.ProjectKey, req.EnvKey, prod), &ex); ok {
			return httpx.BadRequest("创建环境失败: 环境已存在")
		}
		all, _ := store.List[Env](s.DB, "env", "", false, 0, 0)
		for _, o := range all {
			if o.Namespace == req.Namespace {
				return httpx.BadRequest("namespace %q is already used by environment %s/%s", req.Namespace, o.Project, o.Name)
			}
		}
		if req.DeployMode != "" && req.DeployMode != DeployModeArgo {
			return httpx.BadRequest("unsupported deploy_mode %q (supported: argocd)", req.DeployMode)
		}
		if req.DeployMode == DeployModeArgo {
			if err := s.argoReady(); err != nil {
				return err
			}
		}
		// 先确认所有服务模板都存在，再动集群
		tmpls := map[string]*Service{}
		for _, rs := range req.Services {
			sv, err := s.getService(req.ProjectKey, rs.ServiceName, prod)
			if err != nil {
				return err
			}
			tmpls[rs.ServiceName] = sv
		}
		ctx := c.R.Context()
		_, nsErr := s.K.CS.CoreV1().Namespaces().Get(ctx, req.Namespace, metav1.GetOptions{})
		created := errors.IsNotFound(nsErr)
		if created {
			if err := s.ensureNamespace(ctx, req.Namespace); err != nil {
				return httpx.Internal(err)
			}
		}
		vars := req.GlobalVariables
		if vars == nil {
			vars = []KV{}
		}
		e := &Env{Project: req.ProjectKey, Name: req.EnvKey, Alias: req.EnvName, ClusterID: req.ClusterID, Namespace: req.Namespace, RegistryID: req.RegistryID,
			Production: prod, Vars: vars, DeployMode: req.DeployMode, Status: "creating", UpdateBy: c.User, UpdateTime: now(), NamespaceCreated: created}
		unlock := lockEnv(e.id())
		defer unlock()
		if err := s.saveEnv(e); err != nil {
			return httpx.Internal(err)
		}
		fail := func(err error) error {
			e.Status = "failed"
			_ = s.saveEnv(e)
			return err
		}
		for i, rs := range req.Services {
			es := &EnvService{Project: e.Project, Env: e.Name, Production: prod, Name: rs.ServiceName, Vars: rs.VariableKvs, Images: map[string]string{}, AddedAt: now() + int64(i)}
			if err := s.deployService(ctx, e, tmpls[rs.ServiceName], es); err != nil {
				return fail(err)
			}
		}
		for _, cfg := range req.EnvConfigs {
			if err := s.applyCfg(ctx, e, cfg.CommonEnvCfgType, cfg.Name, cfg.YamlData); err != nil {
				return fail(err)
			}
		}
		s.audit(c, e.Project, "新建", "测试环境", e.Name, "")
		s.settleEnv(e, 5*time.Minute)
		return c.Success()
	}
}

func (s *Server) updateEnv(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		unlock := lockEnv(envID(k, c.Param("name"), prod))
		defer unlock()
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		var req struct {
			RegistryID string  `json:"registry_id"`
			Alias      *string `json:"env_name"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.RegistryID != "" {
			if _, err := s.registry(req.RegistryID); err != nil {
				return err
			}
			e.RegistryID = req.RegistryID
		}
		if req.Alias != nil {
			e.Alias = *req.Alias
		}
		e.UpdateBy, e.UpdateTime = c.User, now()
		if err := s.saveEnv(e); err != nil {
			return httpx.Internal(err)
		}
		s.audit(c, k, "更新", "测试环境", e.Name, "")
		return c.Success()
	}
}

func (s *Server) deleteEnv(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		del := c.Query("isDelete")
		if del != "true" && del != "false" {
			// 与 Zadig 一致：isDelete 必填，表示是否同时删除集群里的资源
			return &httpx.APIError{Status: 400, Code: 6096, Message: "删除对象资源失败", Description: fmt.Sprintf(`strconv.ParseBool: parsing %q: invalid syntax`, del)}
		}
		isDelete := del == "true"
		unlock := lockEnv(envID(k, c.Param("name"), prod))
		defer unlock()
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		ctx := c.R.Context()
		e.Status = "deleting"
		_ = s.saveEnv(e)
		if e.argo() { // Argo CD 的 Application 不随命名空间消失：先逐个删掉（isDelete=false 时保留集群里的资源）
			svcs, _ := s.envServices(e)
			for i := range svcs {
				if err := s.argoRemove(ctx, e, svcs[i].Name, isDelete); err != nil {
					e.Status = "failed"
					_ = s.saveEnv(e)
					return httpx.BadRequest("%v", err)
				}
			}
		}
		if isDelete {
			if e.NamespaceCreated {
				if err := s.K.CS.CoreV1().Namespaces().Delete(ctx, e.Namespace, metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
					e.Status = "failed"
					_ = s.saveEnv(e)
					return httpx.Internal(err)
				}
			} else {
				svcs, _ := s.envServices(e)
				for i := range svcs {
					if err := s.removeServiceResources(ctx, e, &svcs[i]); err != nil {
						e.Status = "failed"
						_ = s.saveEnv(e)
						return httpx.BadRequest("%v", err)
					}
				}
			}
		}
		_ = s.DB.DeletePrefix("envsvc", e.id()+"/")
		_ = s.DB.Delete("env", e.id())
		s.dropSleepCron(e.id())
		s.audit(c, k, "删除", "测试环境", e.Name, "")
		return c.Success()
	}
}

// removeServiceResources 删除一个服务在集群里的资源（用当前渲染结果定位）。
func (s *Server) removeServiceResources(ctx context.Context, e *Env, es *EnvService) error {
	if e.argo() {
		return s.argoRemove(ctx, e, es.Name, true)
	}
	sv, err := s.getService(e.Project, es.Name, e.Production)
	if err != nil {
		return nil // 模板已被删除：没法渲染，按标签清理工作负载
	}
	objs, err := s.renderObjects(ctx, e, sv, es)
	if err != nil {
		return err
	}
	return s.K.DeleteObjects(ctx, e.Namespace, objs)
}

/* ------------------------------ 变量 ------------------------------ */

func (s *Server) getVars(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		vars := e.Vars
		if vars == nil {
			vars = []KV{}
		}
		return c.OK(map[string]any{"global_variables": vars})
	}
}

func (s *Server) putVars(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		unlock := lockEnv(envID(k, c.Param("name"), prod))
		defer unlock()
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		var req struct {
			GlobalVariables []KV `json:"global_variables"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, kv := range req.GlobalVariables {
			if kv.Key == "" || seen[kv.Key] {
				return httpx.BadRequest("variable key %q is empty or duplicated", kv.Key)
			}
			seen[kv.Key] = true
		}
		e.Vars = req.GlobalVariables
		e.UpdateBy, e.UpdateTime = c.User, now()
		// 全局变量变了，所有用到它的服务都要按新值重新部署；没有变化的资源 server-side apply 不会产生任何改动
		svcs, _ := s.envServices(e)
		ctx := c.R.Context()
		for i := range svcs {
			sv, err := s.getService(e.Project, svcs[i].Name, prod)
			if err != nil {
				continue
			}
			if err := s.deployService(ctx, e, sv, &svcs[i]); err != nil {
				return err
			}
		}
		if err := s.saveEnv(e); err != nil {
			return httpx.Internal(err)
		}
		s.audit(c, k, "更新", "测试环境管理-更新全局变量", e.Name, "")
		return c.Success()
	}
}

func (s *Server) putServiceVars(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		unlock := lockEnv(envID(k, c.Param("name"), prod))
		defer unlock()
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		var req struct {
			ServiceList []struct {
				ServiceName string `json:"service_name"`
				VariableKvs []KV   `json:"variable_kvs"`
			} `json:"service_list"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		ctx := c.R.Context()
		for _, it := range req.ServiceList {
			es, ok := s.envServiceRecord(k, e.Name, prod, it.ServiceName)
			if !ok {
				return httpx.BadRequest("service %q is not in environment %q", it.ServiceName, e.Name)
			}
			sv, err := s.getService(k, it.ServiceName, prod)
			if err != nil {
				return err
			}
			es.Vars = it.VariableKvs
			if err := s.deployService(ctx, e, sv, es); err != nil {
				return err
			}
		}
		e.UpdateBy, e.UpdateTime = c.User, now()
		_ = s.saveEnv(e)
		s.audit(c, k, "更新", "测试环境-服务", e.Name, "")
		return c.Success()
	}
}

/* ------------------------------ 服务增删 / 导出 ------------------------------ */

type serviceListReq struct {
	EnvKey      string `json:"env_key"`
	ServiceList []struct {
		ServiceName string `json:"service_name"`
		VariableKvs []KV   `json:"variable_kvs"`
	} `json:"service_list"`
	ServiceNames      []string `json:"service_names"`
	NotDeleteResource bool     `json:"not_delete_resource"`
}

func (s *Server) addServices(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		var req serviceListReq
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.EnvKey == "" {
			return httpx.BadRequest("env_key is required")
		}
		if len(req.ServiceList) == 0 {
			return httpx.BadRequest("service_list cannot be empty")
		}
		unlock := lockEnv(envID(k, req.EnvKey, prod))
		defer unlock()
		e, err := s.getEnv(k, req.EnvKey, prod)
		if err != nil {
			return err
		}
		if e.Status == "creating" || e.Status == "updating" || e.Status == "deleting" {
			return httpx.BadRequest("更新环境失败: 环境正处于不能更新的状态")
		}
		for _, it := range req.ServiceList {
			if _, ok := s.envServiceRecord(k, e.Name, prod, it.ServiceName); ok {
				return httpx.BadRequest("service %s already exist in env, cannot repeatedly add the same service to the environment", it.ServiceName)
			}
			if _, err := s.getService(k, it.ServiceName, prod); err != nil {
				return err
			}
		}
		ctx := c.R.Context()
		for i, it := range req.ServiceList {
			sv, _ := s.getService(k, it.ServiceName, prod)
			es := &EnvService{Project: k, Env: e.Name, Production: prod, Name: it.ServiceName, Vars: it.VariableKvs, Images: map[string]string{}, AddedAt: now() + int64(i)}
			if err := s.deployService(ctx, e, sv, es); err != nil {
				return err
			}
		}
		e.UpdateBy, e.UpdateTime = c.User, now()
		_ = s.saveEnv(e)
		s.audit(c, k, "更新", "测试环境-添加服务", e.Name, "")
		return c.Success()
	}
}

func (s *Server) deleteServices(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		var req serviceListReq
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.EnvKey == "" {
			return httpx.BadRequest("env_key is required")
		}
		unlock := lockEnv(envID(k, req.EnvKey, prod))
		defer unlock()
		e, err := s.getEnv(k, req.EnvKey, prod)
		if err != nil {
			return err
		}
		ctx := c.R.Context()
		for _, name := range req.ServiceNames {
			es, ok := s.envServiceRecord(k, e.Name, prod, name)
			if !ok {
				return httpx.BadRequest("service %q is not in environment %q", name, e.Name)
			}
			if !req.NotDeleteResource {
				if err := s.removeServiceResources(ctx, e, es); err != nil {
					return httpx.BadRequest("%v", err)
				}
			}
			_ = s.DB.Delete("envsvc", envID(k, e.Name, prod)+"/"+name)
		}
		e.UpdateBy, e.UpdateTime = c.User, now()
		_ = s.saveEnv(e)
		s.audit(c, k, "更新", "测试环境-删除服务", e.Name, "")
		return c.Success()
	}
}

// exportYAML 返回服务当前应有的 YAML（纯文本，和 Zadig 一致）。
func (s *Server) exportYAML(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		if c.Query("envName") == "" || c.Query("serviceName") == "" {
			return httpx.BadRequest("envName and serviceName cannot be empty")
		}
		e, err := s.getEnv(k, c.Query("envName"), prod)
		if err != nil {
			return err
		}
		es, ok := s.envServiceRecord(k, e.Name, prod, c.Query("serviceName"))
		if !ok {
			return httpx.BadRequest("service %q is not in environment %q", c.Query("serviceName"), e.Name)
		}
		sv, err := s.getService(k, es.Name, prod)
		if err != nil {
			return err
		}
		text, err := s.renderedYAML(c.R.Context(), e, sv, es)
		if err != nil {
			return err
		}
		c.Text(200, text)
		return nil
	}
}

/* ------------------------------ 扩缩容 / 改镜像 / 重启 ------------------------------ */

func (s *Server) scale(c *httpx.Ctx) error {
	var req struct {
		ProjectKey     string `json:"project_key"`
		EnvKey         string `json:"env_key"`
		ServiceName    string `json:"service_name"`
		WorkloadName   string `json:"workload_name"`
		WorkloadType   string `json:"workload_type"`
		TargetReplicas int    `json:"target_replicas"`
	}
	if err := c.Bind(&req); err != nil {
		return err
	}
	for _, f := range [][2]string{{req.ProjectKey, "project_key"}, {req.EnvKey, "env_key"}, {req.ServiceName, "service_name"}, {req.WorkloadName, "workload_name"}, {req.WorkloadType, "workload_type"}} {
		if f[0] == "" {
			return httpx.BadRequest("%s is required", f[1])
		}
	}
	if req.TargetReplicas < 0 {
		return httpx.BadRequest("target_replicas must be >= 0")
	}
	e, err := s.getEnv(req.ProjectKey, req.EnvKey, false)
	if err != nil {
		return err
	}
	if e.Sleeping {
		return httpx.BadRequest("environment %q is sleeping, wake it up before scaling", e.Name)
	}
	if _, ok := s.envServiceRecord(e.Project, e.Name, false, req.ServiceName); !ok {
		return httpx.BadRequest("service %q is not in environment %q", req.ServiceName, e.Name)
	}
	ctx := c.R.Context()
	patch := []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, req.TargetReplicas))
	switch strings.ToLower(req.WorkloadType) {
	case "deployment":
		_, err = s.K.CS.AppsV1().Deployments(e.Namespace).Patch(ctx, req.WorkloadName, types.MergePatchType, patch, metav1.PatchOptions{})
	case "statefulset":
		_, err = s.K.CS.AppsV1().StatefulSets(e.Namespace).Patch(ctx, req.WorkloadName, types.MergePatchType, patch, metav1.PatchOptions{})
	default:
		return httpx.BadRequest("workload type %q cannot be scaled", req.WorkloadType)
	}
	if err != nil {
		return httpx.BadRequest("scale %s/%s: %v", req.WorkloadType, req.WorkloadName, err)
	}
	s.audit(c, e.Project, "更新", "测试环境-服务伸缩", e.Name, "")
	return c.Success()
}

func (s *Server) updateImage(c *httpx.Ctx, kind string) error {
	var req struct {
		ProductName   string `json:"product_name"`
		EnvName       string `json:"env_name"`
		ServiceName   string `json:"service_name"`
		Name          string `json:"name"`
		ContainerName string `json:"container_name"`
		Image         string `json:"image"`
	}
	if err := c.Bind(&req); err != nil {
		return err
	}
	if req.EnvName == "" {
		req.EnvName = c.Param("envName")
	}
	if req.ProductName == "" {
		req.ProductName = c.Query("projectKey")
	}
	for _, f := range [][2]string{{req.ProductName, "product_name"}, {req.EnvName, "env_name"}, {req.ServiceName, "service_name"}, {req.Name, "name"}, {req.ContainerName, "container_name"}, {req.Image, "image"}} {
		if f[0] == "" {
			return httpx.BadRequest("%s is required", f[1])
		}
	}
	unlock := lockEnv(envID(req.ProductName, req.EnvName, false))
	defer unlock()
	e, err := s.getEnv(req.ProductName, req.EnvName, false)
	if err != nil {
		return err
	}
	if err := s.setImage(c.R.Context(), e, req.ServiceName, kind, req.Name, req.ContainerName, req.Image); err != nil {
		return err
	}
	s.audit(c, e.Project, "更新", "环境-服务镜像", e.Name, "")
	return c.Success()
}

// setImage 修改工作负载里一个容器的镜像，并记到环境服务上（重新渲染时保留）。
func (s *Server) setImage(ctx context.Context, e *Env, service, kind, workload, container, image string) error {
	es, ok := s.envServiceRecord(e.Project, e.Name, e.Production, service)
	if !ok {
		return httpx.BadRequest("service %q is not in environment %q", service, e.Name)
	}
	if e.argo() { // GitOps：改的是配置仓库里的清单，不是直接改集群
		sv, err := s.getService(e.Project, service, e.Production)
		if err != nil {
			return err
		}
		if es.Images == nil {
			es.Images = map[string]string{}
		}
		es.Images[container] = image
		if err := s.argoDeploy(ctx, e, sv, es); err != nil {
			return err
		}
		e.UpdateBy, e.UpdateTime = "admin", now()
		_ = s.saveEnv(e)
		return nil
	}
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"spec":{"containers":[{"name":%q,"image":%q}]}}}}`, container, image))
	var err error
	switch strings.ToLower(kind) {
	case "deployment":
		_, err = s.K.CS.AppsV1().Deployments(e.Namespace).Patch(ctx, workload, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	case "statefulset":
		_, err = s.K.CS.AppsV1().StatefulSets(e.Namespace).Patch(ctx, workload, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	case "job":
		_, err = s.K.CS.BatchV1().Jobs(e.Namespace).Patch(ctx, workload, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
	case "cronjob":
		p := []byte(fmt.Sprintf(`{"spec":{"jobTemplate":{"spec":{"template":{"spec":{"containers":[{"name":%q,"image":%q}]}}}}}}`, container, image))
		_, err = s.K.CS.BatchV1().CronJobs(e.Namespace).Patch(ctx, workload, types.StrategicMergePatchType, p, metav1.PatchOptions{})
	default:
		return httpx.BadRequest("unsupported workload type %q", kind)
	}
	if err != nil {
		return httpx.BadRequest("update image of %s/%s: %v", kind, workload, err)
	}
	if es.Images == nil {
		es.Images = map[string]string{}
	}
	es.Images[container] = image
	if err := s.saveEnvService(es); err != nil {
		return httpx.Internal(err)
	}
	e.UpdateBy, e.UpdateTime = "admin", now()
	_ = s.saveEnv(e)
	return nil
}

func (s *Server) restartService(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		if _, ok := s.envServiceRecord(k, e.Name, prod, c.Param("svc")); !ok {
			return httpx.BadRequest("service %q is not in environment %q", c.Param("svc"), e.Name)
		}
		ctx := c.R.Context()
		ws, err := s.workloadsOf(ctx, e, c.Param("svc"))
		if err != nil {
			return httpx.Internal(err)
		}
		patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, time.Now().Format(time.RFC3339)))
		for _, w := range ws {
			switch w.Kind {
			case "Deployment":
				_, err = s.K.CS.AppsV1().Deployments(e.Namespace).Patch(ctx, w.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
			case "StatefulSet":
				_, err = s.K.CS.AppsV1().StatefulSets(e.Namespace).Patch(ctx, w.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
			case "DaemonSet":
				_, err = s.K.CS.AppsV1().DaemonSets(e.Namespace).Patch(ctx, w.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
			}
			if err != nil {
				return httpx.BadRequest("restart %s/%s: %v", w.Kind, w.Name, err)
			}
		}
		s.audit(c, k, "重启", "测试环境-服务", e.Name, "")
		return c.Success()
	}
}

func (s *Server) restartPod(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		if err := s.K.CS.CoreV1().Pods(e.Namespace).Delete(c.R.Context(), c.Param("pod"), metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
			return httpx.BadRequest("restart pod: %v", err)
		}
		s.audit(c, k, "重启", "测试环境-服务实例", e.Name, "")
		return c.Success()
	}
}

/* ------------------------------ Pod / 事件 ------------------------------ */

type podInfo struct {
	PodName         string         `json:"pod_name"`
	Status          string         `json:"status"`
	PodReady        bool           `json:"pod_ready"`
	ContainersReady bool           `json:"containers_ready"`
	CreateTime      int64          `json:"create_time"`
	IP              string         `json:"ip"`
	Images          []string       `json:"images"`
	Containers      []podContainer `json:"containers"`
	WorkloadName    string         `json:"workload_name"`
	WorkloadType    string         `json:"workload_type"`
}

type podContainer struct {
	Name string `json:"name"`
}

func (s *Server) podsOf(ctx context.Context, e *Env, svc string) ([]podInfo, error) {
	sel := fmt.Sprintf("%s=%s,%s=%s", labelService, svc, labelEnv, e.Name)
	pl, err := s.K.CS.CoreV1().Pods(e.Namespace).List(ctx, metav1.ListOptions{LabelSelector: sel})
	if err != nil {
		return nil, err
	}
	rsOwner := map[string]string{}
	if rs, err := s.K.CS.AppsV1().ReplicaSets(e.Namespace).List(ctx, metav1.ListOptions{}); err == nil {
		for _, r := range rs.Items {
			for _, o := range r.OwnerReferences {
				if o.Kind == "Deployment" {
					rsOwner[r.Name] = o.Name
				}
			}
		}
	}
	out := make([]podInfo, 0, len(pl.Items))
	for _, p := range pl.Items {
		wname, wtype := "", ""
		for _, o := range p.OwnerReferences {
			switch o.Kind {
			case "ReplicaSet":
				if d, ok := rsOwner[o.Name]; ok {
					wname, wtype = d, "Deployment"
				}
			default:
				wname, wtype = o.Name, o.Kind
			}
		}
		pi := podInfo{PodName: p.Name, Status: podStatus(&p), PodReady: podReady(&p), ContainersReady: containersReady(&p), CreateTime: p.CreationTimestamp.Unix(), IP: p.Status.PodIP, WorkloadName: wname, WorkloadType: wtype,
			Images: []string{}, Containers: []podContainer{}}
		for _, c := range p.Spec.Containers {
			pi.Images, pi.Containers = append(pi.Images, c.Image), append(pi.Containers, podContainer{c.Name})
		}
		for _, c := range p.Spec.EphemeralContainers { // 调试容器
			pi.Images, pi.Containers = append(pi.Images, c.Image), append(pi.Containers, podContainer{c.Name})
		}
		out = append(out, pi)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreateTime < out[j].CreateTime })
	return out, nil
}

func podStatus(p *corev1.Pod) string {
	if p.DeletionTimestamp != nil {
		return "Terminating"
	}
	return string(p.Status.Phase)
}

func podReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func containersReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.ContainersReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func (s *Server) listPods(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		if _, ok := s.envServiceRecord(k, e.Name, prod, c.Param("svc")); !ok {
			return httpx.BadRequest("service %q is not in environment %q", c.Param("svc"), e.Name)
		}
		pods, err := s.podsOf(c.R.Context(), e, c.Param("svc"))
		if err != nil {
			return httpx.Internal(err)
		}
		return c.OK(map[string]any{"service_name": c.Param("svc"), "pods": pods})
	}
}

func (s *Server) kubeEvents(c *httpx.Ctx) error {
	k, err := s.requireProjectKey(c)
	if err != nil {
		return err
	}
	for _, f := range []string{"envName", "name", "type"} {
		if c.Query(f) == "" {
			return httpx.BadRequest("%s is empty", f)
		}
	}
	e, err := s.getEnv(k, c.Query("envName"), c.QueryBool("production"))
	if err != nil {
		return err
	}
	sel := fmt.Sprintf("involvedObject.name=%s,involvedObject.kind=%s", c.Query("name"), c.Query("type"))
	el, err := s.K.CS.CoreV1().Events(e.Namespace).List(c.R.Context(), metav1.ListOptions{FieldSelector: sel})
	if err != nil {
		return httpx.Internal(err)
	}
	type ev struct {
		Reason    string `json:"reason,omitempty"`
		Message   string `json:"message,omitempty"`
		FirstSeen int64  `json:"first_seen,omitempty"`
		LastSeen  int64  `json:"last_seen,omitempty"`
		Count     int32  `json:"count,omitempty"`
		Type      string `json:"type,omitempty"`
	}
	out := []ev{}
	for _, x := range el.Items {
		first, last := x.FirstTimestamp.Unix(), x.LastTimestamp.Unix()
		if x.FirstTimestamp.IsZero() && !x.EventTime.IsZero() {
			first, last = x.EventTime.Unix(), x.EventTime.Unix()
		}
		cnt := x.Count
		if cnt == 0 {
			cnt = 1
		}
		out = append(out, ev{x.Reason, x.Message, first, last, cnt, x.Type})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen < out[j].LastSeen })
	return c.OK(out)
}

var _ = appsv1.SchemeGroupVersion
