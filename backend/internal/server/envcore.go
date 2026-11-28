package server

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/kube"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/store"
)

/* ------------------------------ 模型 ------------------------------ */

type SleepCron struct {
	SleepCronEnable bool   `json:"sleep_cron_enable"`
	SleepCron       string `json:"sleep_cron"`
	AwakeCronEnable bool   `json:"awake_cron_enable"`
	AwakeCron       string `json:"awake_cron"`
}

// Env 是一个环境：对应一个命名空间，里面部署一组服务。
type Env struct {
	Project    string `json:"project_key"`
	Name       string `json:"env_key"`
	Alias      string `json:"env_name,omitempty"`
	ClusterID  string `json:"cluster_id"`
	Namespace  string `json:"namespace"`
	RegistryID string `json:"registry_id"`
	Production bool   `json:"production"`
	Vars       []KV   `json:"global_variables"`
	DeployMode string `json:"deploy_mode,omitempty"` // "" 直接下发；"argocd" 经 Argo CD 部署
	Status     string `json:"status"`                // 只记录过渡状态 creating/updating/deleting/failed，其余按集群里的实际情况计算
	UpdateBy   string `json:"update_by"`
	UpdateTime int64  `json:"update_time"`
	// 命名空间是否由 zadig-lite 创建：只有这种命名空间在删除环境时才会一起删掉
	NamespaceCreated bool      `json:"namespace_created"`
	Sleeping         bool      `json:"sleeping"`
	SleepCron        SleepCron `json:"sleep_cron"`
}

// EnvService 是服务在某个环境里的实例：模板 + 本环境的变量 + 手动改过的镜像。
type EnvService struct {
	Project    string            `json:"project"`
	Env        string            `json:"env"`
	Production bool              `json:"production"`
	Name       string            `json:"service_name"`
	Revision   int               `json:"revision"`
	Vars       []KV              `json:"variable_kvs"`
	Images     map[string]string `json:"images,omitempty"` // 容器名 -> 镜像（改镜像、工作流部署写在这里，重新渲染时保留）
	Resources  []string          `json:"resources,omitempty"`
	AddedAt    int64             `json:"added_at"`
}

const (
	labelManaged = "app.kubernetes.io/managed-by"
	labelProject = "zlite.io/project"
	labelEnv     = "zlite.io/env"
	labelService = "zlite.io/service"
	annReplicas  = "zlite.io/replicas-before-sleep"
)

func envID(project, name string, production bool) string {
	if production {
		return project + "/p:" + name
	}
	return project + "/" + name
}

func (e *Env) id() string { return envID(e.Project, e.Name, e.Production) }

func (s *Server) getEnv(project, name string, production bool) (*Env, error) {
	var e Env
	ok, err := s.DB.Get("env", envID(project, name, production), &e)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if !ok {
		return nil, httpx.BadRequest("environment %q not found in project %q", name, project)
	}
	return &e, nil
}

func (s *Server) saveEnv(e *Env) error {
	return s.DB.Put("env", e.id(), e.Project, e.UpdateTime, e)
}

func (s *Server) envServices(e *Env) ([]EnvService, error) {
	return store.ListPrefix[EnvService](s.DB, "envsvc", e.id()+"/")
}

func (s *Server) envServiceRecord(project, env string, production bool, svc string) (*EnvService, bool) {
	var es EnvService
	ok, _ := s.DB.Get("envsvc", envID(project, env, production)+"/"+svc, &es)
	return &es, ok
}

func (s *Server) saveEnvService(es *EnvService) error {
	return s.DB.Put("envsvc", envID(es.Project, es.Env, es.Production)+"/"+es.Name, es.Project, es.AddedAt, es)
}

// envLock 保证同一个环境同一时刻只有一个变更在执行。
var envLocks sync.Map

func lockEnv(id string) func() {
	m, _ := envLocks.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (s *Server) ensureNamespace(ctx context.Context, ns string) error {
	_, err := s.K.CS.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = s.K.CS.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{labelManaged: "zlite"}}}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return nil
		}
	}
	return err
}

/* ------------------------------ 渲染 ------------------------------ */

var varRe = regexp.MustCompile(`\{\{\s*\.([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

// renderVars 把 {{.变量}} 替换成值；没定义的变量原样保留（这样 YAML 里的 Helm/Go 模板不会被破坏）。
func renderVars(text string, vars map[string]string) string {
	return varRe.ReplaceAllStringFunc(text, func(m string) string {
		key := varRe.FindStringSubmatch(m)[1]
		if v, ok := vars[key]; ok {
			return v
		}
		return m
	})
}

// mergeVars：模板默认值 < 环境全局变量 < 服务在本环境里的变量。
func mergeVars(tmpl, global, svc []KV) map[string]string {
	out := map[string]string{}
	for _, list := range [][]KV{tmpl, global, svc} {
		for _, kv := range list {
			out[kv.Key] = kv.Str()
		}
	}
	return out
}

// renderObjects 渲染服务模板并加上标签、镜像覆盖，返回可直接应用的对象。
func (s *Server) renderObjects(ctx context.Context, e *Env, sv *Service, es *EnvService) ([]*unstructured.Unstructured, error) {
	text := renderVars(sv.Yaml, mergeVars(sv.Vars, e.Vars, es.Vars))
	objs, err := kube.Parse(text)
	if err != nil {
		return nil, httpx.BadRequest("service %q: %v", sv.Name, err)
	}
	for _, u := range objs {
		if !kube.IsWorkload(u.GetKind()) {
			continue
		}
		tplPath := podTemplatePath(u.GetKind())
		// 打标签，便于按服务找到 Pod
		for _, kv := range [][2]string{{labelService, sv.Name}, {labelEnv, e.Name}, {labelProject, e.Project}} {
			lbls, _, _ := unstructured.NestedStringMap(u.Object, append(tplPath, "metadata", "labels")...)
			if lbls == nil {
				lbls = map[string]string{}
			}
			lbls[kv[0]] = kv[1]
			_ = unstructured.SetNestedStringMap(u.Object, lbls, append(tplPath, "metadata", "labels")...)
		}
		// 镜像覆盖
		for _, field := range []string{"containers", "initContainers"} {
			cs, found, _ := unstructured.NestedSlice(u.Object, append(tplPath, "spec", field)...)
			if !found {
				continue
			}
			for i := range cs {
				cm, _ := cs[i].(map[string]any)
				if img, ok := es.Images[fmt.Sprint(cm["name"])]; ok && img != "" {
					cm["image"] = img
				}
				cs[i] = cm
			}
			_ = unstructured.SetNestedSlice(u.Object, cs, append(tplPath, "spec", field)...)
		}
		// 保持运行时的副本数：重新渲染（改变量等）不应该把用户扩缩容的结果重置掉；睡眠中的环境保持 0
		if k := strings.ToLower(u.GetKind()); k == "deployment" || k == "statefulset" {
			if e.Sleeping {
				_ = unstructured.SetNestedField(u.Object, int64(0), "spec", "replicas")
			} else if live := s.liveReplicas(ctx, e.Namespace, u); live != nil {
				_ = unstructured.SetNestedField(u.Object, int64(*live), "spec", "replicas")
			}
		}
	}
	return objs, nil
}

func podTemplatePath(kind string) []string {
	if strings.EqualFold(kind, "cronjob") {
		return []string{"spec", "jobTemplate", "spec", "template"}
	}
	return []string{"spec", "template"}
}

func (s *Server) liveReplicas(ctx context.Context, ns string, u *unstructured.Unstructured) *int32 {
	switch strings.ToLower(u.GetKind()) {
	case "deployment":
		d, err := s.K.CS.AppsV1().Deployments(ns).Get(ctx, u.GetName(), metav1.GetOptions{})
		if err == nil && d.Spec.Replicas != nil {
			return d.Spec.Replicas
		}
	case "statefulset":
		d, err := s.K.CS.AppsV1().StatefulSets(ns).Get(ctx, u.GetName(), metav1.GetOptions{})
		if err == nil && d.Spec.Replicas != nil {
			return d.Spec.Replicas
		}
	}
	return nil
}

func (s *Server) labelsFor(e *Env, svc string) map[string]string {
	return map[string]string{labelManaged: "zlite", labelProject: e.Project, labelEnv: e.Name, labelService: svc}
}

// deployService 把一个服务渲染并应用到环境的命名空间，同时更新记录。
func (s *Server) deployService(ctx context.Context, e *Env, sv *Service, es *EnvService) error {
	if e.argo() {
		return s.argoDeploy(ctx, e, sv, es)
	}
	objs, err := s.renderObjects(ctx, e, sv, es)
	if err != nil {
		return err
	}
	applied, err := s.K.ApplyObjects(ctx, e.Namespace, objs, s.labelsFor(e, sv.Name))
	if err != nil {
		return httpx.BadRequest("deploy service %q: %v", sv.Name, err)
	}
	es.Resources = es.Resources[:0]
	for _, r := range applied {
		es.Resources = append(es.Resources, r.Kind+"/"+r.Name)
	}
	es.Revision = sv.Revision
	return s.saveEnvService(es)
}

// renderedYAML 返回服务当前应有的 YAML（导出用）。
func (s *Server) renderedYAML(ctx context.Context, e *Env, sv *Service, es *EnvService) (string, error) {
	objs, err := s.renderObjects(ctx, e, sv, es)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, u := range objs {
		b, err := yaml.Marshal(u.Object)
		if err != nil {
			return "", err
		}
		parts = append(parts, string(b))
	}
	return strings.Join(parts, "---\n"), nil
}

// containersOf 从 YAML 里取出所有工作负载的容器（服务组件）。
func containersOf(text string) ([]ContainerBrief, error) {
	objs, err := kube.Parse(text)
	if err != nil {
		return nil, err
	}
	var out []ContainerBrief
	for _, u := range objs {
		if !kube.IsWorkload(u.GetKind()) {
			continue
		}
		cs, _, _ := unstructured.NestedSlice(u.Object, append(podTemplatePath(u.GetKind()), "spec", "containers")...)
		for _, c := range cs {
			cm, _ := c.(map[string]any)
			img := fmt.Sprint(cm["image"])
			out = append(out, ContainerBrief{Name: fmt.Sprint(cm["name"]), Image: img, ImageName: imageNameOf(img)})
		}
	}
	return out, nil
}

/* ------------------------------ 状态与实际资源 ------------------------------ */

// Workload 是环境里一个服务下的一个工作负载及其就绪情况。
type Workload struct {
	Name, Kind string
	Desired    int32
	Ready      int32
	Containers []corev1.Container
}

func (s *Server) workloadsOf(ctx context.Context, e *Env, svc string) ([]Workload, error) {
	sel := fmt.Sprintf("%s=%s,%s=%s", labelService, svc, labelEnv, e.Name)
	// 同名服务可能出现在不同项目的同名环境里（命名空间不同所以不会冲突），用命名空间隔离即可
	var out []Workload
	opts := metav1.ListOptions{LabelSelector: sel}
	ds, err := s.K.CS.AppsV1().Deployments(e.Namespace).List(ctx, opts)
	if err != nil {
		return nil, err
	}
	for _, d := range ds.Items {
		out = append(out, Workload{Name: d.Name, Kind: "Deployment", Desired: ptrOr(d.Spec.Replicas, 1), Ready: d.Status.ReadyReplicas, Containers: d.Spec.Template.Spec.Containers})
	}
	ss, err := s.K.CS.AppsV1().StatefulSets(e.Namespace).List(ctx, opts)
	if err != nil {
		return nil, err
	}
	for _, d := range ss.Items {
		out = append(out, Workload{Name: d.Name, Kind: "StatefulSet", Desired: ptrOr(d.Spec.Replicas, 1), Ready: d.Status.ReadyReplicas, Containers: d.Spec.Template.Spec.Containers})
	}
	dss, err := s.K.CS.AppsV1().DaemonSets(e.Namespace).List(ctx, opts)
	if err != nil {
		return nil, err
	}
	for _, d := range dss.Items {
		out = append(out, Workload{Name: d.Name, Kind: "DaemonSet", Desired: d.Status.DesiredNumberScheduled, Ready: d.Status.NumberReady, Containers: d.Spec.Template.Spec.Containers})
	}
	cjs, err := s.K.CS.BatchV1().CronJobs(e.Namespace).List(ctx, opts)
	if err == nil {
		for _, d := range cjs.Items {
			out = append(out, Workload{Name: d.Name, Kind: "CronJob", Desired: 1, Ready: 1, Containers: d.Spec.JobTemplate.Spec.Template.Spec.Containers})
		}
	}
	return out, nil
}

func ptrOr(p *int32, def int32) int32 {
	if p == nil {
		return def
	}
	return *p
}

// svcStatus：所有工作负载都就绪 running；没有任何副本 unstart；其余 unstable。
func svcStatus(ws []Workload) string {
	if len(ws) == 0 {
		return "unstart"
	}
	desired, ready := int32(0), int32(0)
	for _, w := range ws {
		desired += w.Desired
		ready += w.Ready
	}
	switch {
	case desired == 0:
		return "unstart"
	case ready >= desired:
		return "running"
	default:
		return "unstable"
	}
}

// envStatus：过渡状态优先；睡眠中为 Sleeping；服务全部 running 为 success，否则 Unstable。
func envStatus(e *Env, statuses []string) string {
	switch e.Status {
	case "creating", "updating", "deleting", "failed":
		return e.Status
	}
	if e.Sleeping {
		return "Sleeping"
	}
	for _, st := range statuses {
		if st == "unstable" {
			return "Unstable"
		}
	}
	return "success"
}

// envView 是环境详情里的一个服务。
type envServiceView struct {
	Name           string         `json:"service_name"`
	Revision       int            `json:"revision"`
	DeployStrategy string         `json:"deploy_strategy"`
	Containers     []envContainer `json:"containers"`
	VariableKVs    []KV           `json:"variable_kvs"`
	Status         string         `json:"status"`
	Type           string         `json:"type"`
	ArgoApp        *argoAppView   `json:"argo_app,omitempty"`
}

type envContainer struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Image     string `json:"image"`
	ImageName string `json:"image_name,omitempty"`
}

func (s *Server) serviceViews(ctx context.Context, e *Env) ([]envServiceView, []string, error) {
	svcs, err := s.envServices(e)
	if err != nil {
		return nil, nil, httpx.Internal(err)
	}
	sort.Slice(svcs, func(i, j int) bool { return svcs[i].Name < svcs[j].Name })
	var apps map[string]argoAppView
	if e.argo() {
		apps = s.argoApps(ctx, e)
	}
	views := make([]envServiceView, 0, len(svcs))
	var statuses []string
	for _, es := range svcs {
		ws, err := s.workloadsOf(ctx, e, es.Name)
		if err != nil {
			return nil, nil, httpx.Internal(err)
		}
		cs := []envContainer{}
		for _, w := range ws {
			for _, c := range w.Containers {
				cs = append(cs, envContainer{Name: c.Name, Type: "normal", Image: c.Image, ImageName: imageNameOf(c.Image)})
			}
		}
		st := svcStatus(ws)
		statuses = append(statuses, st)
		vars := es.Vars
		if vars == nil {
			vars = []KV{}
		}
		v := envServiceView{Name: es.Name, Revision: es.Revision, DeployStrategy: "deploy", Containers: cs, VariableKVs: vars, Status: st, Type: "k8s"}
		if a, ok := apps[es.Name]; ok {
			a.Path = argoPath(e, es.Name)
			v.ArgoApp = &a
		}
		views = append(views, v)
	}
	return views, statuses, nil
}

func (s *Server) currentEnvStatus(ctx context.Context, e *Env) string {
	_, statuses, err := s.serviceViews(ctx, e)
	if err != nil {
		return "unknown"
	}
	return envStatus(e, statuses)
}

// waitReady 等环境里的服务都就绪（或超时）；创建环境时在后台调用，用来把 creating 变成真实状态。
func (s *Server) settleEnv(e *Env, timeout time.Duration) {
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, timeout)
		defer cancel()
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				unlock := lockEnv(e.id())
				cur, err := s.getEnv(e.Project, e.Name, e.Production)
				if err != nil {
					unlock()
					return
				}
				_, statuses, err := s.serviceViews(ctx, cur)
				if err != nil {
					unlock()
					continue
				}
				done := true
				for _, st := range statuses {
					if st == "unstable" {
						done = false
					}
				}
				if done && (cur.Status == "creating" || cur.Status == "updating") {
					cur.Status = ""
					_ = s.saveEnv(cur)
				}
				unlock()
				if done {
					return
				}
			}
		}
	}()
}

var _ = appsv1.SchemeGroupVersion
