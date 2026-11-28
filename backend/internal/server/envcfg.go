package server

import (
	"context"
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
	"github.com/xiaobaowan1988/zadig-fake/backend/internal/kube"
)

// 环境配置：Ingress / ConfigMap / Secret / PVC，直接对应集群里的同名资源。
var cfgTypes = map[string]struct {
	Kind string
	GVR  schema.GroupVersionResource
}{
	"ConfigMap": {"ConfigMap", schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}},
	"Secret":    {"Secret", schema.GroupVersionResource{Version: "v1", Resource: "secrets"}},
	"Ingress":   {"Ingress", schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}},
	"PVC":       {"PersistentVolumeClaim", schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}},
}

const annUpdatedBy = "zlite.io/updated-by"

func cfgOrder() []string { return []string{"Ingress", "ConfigMap", "Secret", "PVC"} }

type cfgBrief struct {
	Name       string `json:"name"`
	EnvName    string `json:"env_name"`
	Project    string `json:"project_name"`
	Type       string `json:"common_env_cfg_type"`
	UpdateBy   string `json:"update_by,omitempty"`
	UpdateTime int64  `json:"update_time,omitempty"`
}

func (s *Server) listCfgs(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		types := cfgOrder()
		if t := c.Query("type"); t != "" {
			if _, ok := cfgTypes[t]; !ok {
				return httpx.BadRequest("invalid common_env_cfg_type %q", t)
			}
			types = []string{t}
		}
		out := []cfgBrief{}
		for _, t := range types {
			ul, err := s.K.Dyn.Resource(cfgTypes[t].GVR).Namespace(e.Namespace).List(c.R.Context(), metav1.ListOptions{})
			if err != nil {
				return httpx.Internal(err)
			}
			for _, u := range ul.Items {
				if t == "Secret" {
					if st, _, _ := unstructured.NestedString(u.Object, "type"); strings.HasPrefix(st, "kubernetes.io/service-account-token") {
						continue
					}
				}
				by := u.GetAnnotations()[annUpdatedBy]
				out = append(out, cfgBrief{u.GetName(), e.Name, e.Project, t, by, u.GetCreationTimestamp().Unix()})
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return c.OK(out)
	}
}

func (s *Server) getCfg(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		t := c.Query("type")
		ct, ok := cfgTypes[t]
		if !ok {
			return httpx.BadRequest("type is empty or invalid")
		}
		u, err := s.K.Dyn.Resource(ct.GVR).Namespace(e.Namespace).Get(c.R.Context(), c.Param("cfg"), metav1.GetOptions{})
		if err != nil {
			if errors.IsNotFound(err) {
				return httpx.BadRequest("%s %q not found", t, c.Param("cfg"))
			}
			return httpx.Internal(err)
		}
		created := u.GetCreationTimestamp().Unix()
		u.SetManagedFields(nil)
		u.SetResourceVersion("")
		u.SetUID("")
		u.SetSelfLink("")
		u.SetCreationTimestamp(metav1.Time{})
		delete(u.Object, "status")
		y, _ := yaml.Marshal(u.Object)
		return c.OK(map[string]any{"name": u.GetName(), "project_key": e.Project, "env_key": e.Name, "common_env_cfg_type": t, "yaml_data": string(y),
			"update_by": u.GetAnnotations()[annUpdatedBy], "update_time": created})
	}
}

func (s *Server) createCfg(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		var req struct {
			Name     string `json:"name"`
			Type     string `json:"common_env_cfg_type"`
			YamlData string `json:"yaml_data"`
		}
		if err := c.Bind(&req); err != nil {
			return err
		}
		if req.Name == "" || req.Type == "" || req.YamlData == "" {
			return httpx.BadRequest("name, common_env_cfg_type and yaml_data are required")
		}
		ct, ok := cfgTypes[req.Type]
		if !ok {
			return httpx.BadRequest("invalid common_env_cfg_type %q", req.Type)
		}
		if _, err := s.K.Dyn.Resource(ct.GVR).Namespace(e.Namespace).Get(c.R.Context(), req.Name, metav1.GetOptions{}); err == nil {
			return httpx.BadRequest("%s %q already exists", req.Type, req.Name)
		}
		if err := s.applyCfg(c.R.Context(), e, req.Type, req.Name, req.YamlData); err != nil {
			return err
		}
		s.audit(c, k, "新增", "测试环境-环境配置", e.Name, "")
		return c.Success()
	}
}

// applyCfg 校验并应用一个环境配置：YAML 里必须是且只能是一个对应类型的资源，名字与请求一致。
func (s *Server) applyCfg(ctx context.Context, e *Env, typ, name, yamlText string) error {
	ct, ok := cfgTypes[typ]
	if !ok {
		return httpx.BadRequest("invalid common_env_cfg_type %q", typ)
	}
	objs, err := kube.Parse(yamlText)
	if err != nil {
		return httpx.BadRequest("invalid yaml: %v", err)
	}
	if len(objs) != 1 {
		return httpx.BadRequest("yaml must contain exactly one %s, got %d resources", ct.Kind, len(objs))
	}
	u := objs[0]
	if u.GetKind() != ct.Kind {
		return httpx.BadRequest("yaml kind is %q but common_env_cfg_type is %s", u.GetKind(), typ)
	}
	if name != "" && u.GetName() != name {
		return httpx.BadRequest("metadata.name %q does not match name %q", u.GetName(), name)
	}
	ann := u.GetAnnotations()
	if ann == nil {
		ann = map[string]string{}
	}
	ann[annUpdatedBy] = "admin"
	u.SetAnnotations(ann)
	if _, err := s.K.ApplyObjects(ctx, e.Namespace, objs, map[string]string{labelManaged: "zlite", labelProject: e.Project, labelEnv: e.Name}); err != nil {
		return httpx.BadRequest("%v", err)
	}
	return nil
}

func (s *Server) deleteCfg(prod bool) httpx.HandlerFunc {
	return func(c *httpx.Ctx) error {
		k, err := s.requireProjectKey(c)
		if err != nil {
			return err
		}
		e, err := s.getEnv(k, c.Param("name"), prod)
		if err != nil {
			return err
		}
		ct, ok := cfgTypes[c.Query("type")]
		if !ok {
			return httpx.BadRequest("type is empty or invalid")
		}
		err = s.K.Dyn.Resource(ct.GVR).Namespace(e.Namespace).Delete(c.R.Context(), c.Param("cfg"), metav1.DeleteOptions{})
		if err != nil && !errors.IsNotFound(err) {
			return httpx.BadRequest("delete %s: %v", ct.Kind, err)
		}
		s.audit(c, k, "删除", "测试环境-环境配置", e.Name, "")
		return c.Success()
	}
}

var _ = corev1.SchemeGroupVersion
var _ = fmt.Sprint
