// Package kube 封装 client-go：类型化客户端、动态客户端，以及把任意 YAML 应用到命名空间的能力。
package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
)

const FieldManager = "zlite"

type Client struct {
	Cfg    *rest.Config
	CS     *kubernetes.Clientset
	Dyn    dynamic.Interface
	Mapper *restmapper.DeferredDiscoveryRESTMapper
}

// New 优先用 kubeconfig 文件（空则按 KUBECONFIG/默认位置），都没有再用 in-cluster 配置。
func New(kubeconfig string) (*Client, error) {
	var cfg *rest.Config
	var err error
	if kubeconfig != "" {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
	} else {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
		if err != nil {
			cfg, err = rest.InClusterConfig()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("load kube config: %w", err)
	}
	cfg.QPS, cfg.Burst = 50, 100
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{Cfg: cfg, CS: cs, Dyn: dyn, Mapper: restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(dc))}, nil
}

// Resource 描述一个被应用的资源。
type Resource struct {
	Group, Version, Kind, Name, Namespace string
}

func (r Resource) String() string { return r.Kind + "/" + r.Name }

func decode(yamlText string) ([]*unstructured.Unstructured, error) {
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader([]byte(yamlText)), 4096)
	var out []*unstructured.Unstructured
	for {
		var raw map[string]any
		if err := dec.Decode(&raw); err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("parse yaml: %w", err)
		}
		if len(raw) == 0 {
			continue
		}
		out = append(out, &unstructured.Unstructured{Object: raw})
	}
	return out, nil
}

// Parse 解析多文档 YAML，供校验用。
func Parse(yamlText string) ([]*unstructured.Unstructured, error) { return decode(yamlText) }

// ResourceFor 返回某个对象对应的动态客户端。
func (c *Client) ResourceFor(u *unstructured.Unstructured, ns string) (dynamic.ResourceInterface, error) {
	return c.resourceFor(u, ns)
}

func (c *Client) resourceFor(u *unstructured.Unstructured, ns string) (dynamic.ResourceInterface, error) {
	gvk := u.GroupVersionKind()
	m, err := c.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		c.Mapper.Reset()
		if m, err = c.Mapper.RESTMapping(gvk.GroupKind(), gvk.Version); err != nil {
			return nil, fmt.Errorf("unknown resource %s: %w", gvk.String(), err)
		}
	}
	if m.Scope.Name() == meta.RESTScopeNameNamespace {
		return c.Dyn.Resource(m.Resource).Namespace(ns), nil
	}
	return c.Dyn.Resource(m.Resource), nil
}

// Apply 用 server-side apply 把 YAML 里的所有资源应用到命名空间，并给每个资源打上 labels。
func (c *Client) Apply(ctx context.Context, ns, yamlText string, labels map[string]string) ([]Resource, error) {
	objs, err := decode(yamlText)
	if err != nil {
		return nil, err
	}
	return c.ApplyObjects(ctx, ns, objs, labels)
}

// ApplyObjects 与 Apply 相同，但接收已经解析（并可能被修改过）的对象。
func (c *Client) ApplyObjects(ctx context.Context, ns string, objs []*unstructured.Unstructured, labels map[string]string) ([]Resource, error) {
	var applied []Resource
	for _, u := range objs {
		if u.GetKind() == "" || u.GetName() == "" {
			return nil, fmt.Errorf("resource without kind/name in yaml")
		}
		lbl := u.GetLabels()
		if lbl == nil {
			lbl = map[string]string{}
		}
		for k, v := range labels {
			lbl[k] = v
		}
		u.SetLabels(lbl)
		u.SetNamespace(ns)
		u.SetManagedFields(nil)
		u.SetResourceVersion("")
		ri, err := c.resourceFor(u, ns)
		if err != nil {
			return applied, err
		}
		body, err := json.Marshal(u.Object)
		if err != nil {
			return applied, err
		}
		force := true
		if _, err := ri.Patch(ctx, u.GetName(), types.ApplyPatchType, body, metav1.PatchOptions{FieldManager: FieldManager, Force: &force}); err != nil {
			return applied, fmt.Errorf("apply %s/%s: %w", u.GetKind(), u.GetName(), err)
		}
		gvk := u.GroupVersionKind()
		applied = append(applied, Resource{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Name: u.GetName(), Namespace: ns})
	}
	return applied, nil
}

// Delete 删除 YAML 里列出的所有资源（已不存在视为成功）。
func (c *Client) Delete(ctx context.Context, ns, yamlText string) error {
	objs, err := decode(yamlText)
	if err != nil {
		return err
	}
	fg := metav1.DeletePropagationForeground
	for _, u := range objs {
		ri, err := c.resourceFor(u, ns)
		if err != nil {
			continue // 资源类型已不存在（如 CRD 被删），无可删
		}
		if err := ri.Delete(ctx, u.GetName(), metav1.DeleteOptions{PropagationPolicy: &fg}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete %s/%s: %w", u.GetKind(), u.GetName(), err)
		}
	}
	return nil
}

// WorkloadKinds 是 Zadig 里“服务组件”所在的资源类型。
func IsWorkload(kind string) bool {
	switch strings.ToLower(kind) {
	case "deployment", "statefulset", "daemonset", "cronjob", "job":
		return true
	}
	return false
}

// DeleteObjects 删除已经解析好的对象（已不存在视为成功）。
func (c *Client) DeleteObjects(ctx context.Context, ns string, objs []*unstructured.Unstructured) error {
	fg := metav1.DeletePropagationForeground
	for _, u := range objs {
		ri, err := c.resourceFor(u, ns)
		if err != nil {
			continue
		}
		if err := ri.Delete(ctx, u.GetName(), metav1.DeleteOptions{PropagationPolicy: &fg}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete %s/%s: %w", u.GetKind(), u.GetName(), err)
		}
	}
	return nil
}
