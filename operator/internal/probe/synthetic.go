package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

// SyntheticSpec 是合成事务的配置：在测试项目里建一个临时环境、扩缩容、（可选）跑一次工作流、再删掉。
type SyntheticSpec struct {
	Project    string
	ClusterID  string
	RegistryID string
	Services   []string
	// 可选：跑一个工作流并要求它 passed。Inputs 是 OpenAPI 的 inputs 数组（JSON）。
	Workflow       string
	WorkflowInputs json.RawMessage
	EnvTimeout     time.Duration
	TaskTimeout    time.Duration
}

// Synthetic 真的把核心流程跑一遍。无论中途哪一步失败，都会清理临时环境。
func Synthetic(ctx context.Context, zl *zlite.Client, kc kubernetes.Interface, sp SyntheticSpec) *Result {
	if sp.EnvTimeout == 0 {
		sp.EnvTimeout = 3 * time.Minute
	}
	if sp.TaskTimeout == 0 {
		sp.TaskTimeout = 10 * time.Minute
	}
	r := &Result{}
	name := fmt.Sprintf("probe-%d", time.Now().Unix())
	pq := "?projectKey=" + url.QueryEscape(sp.Project)

	if !r.run("health", func() error { return zl.Do(ctx, "GET", "/api/health", nil, nil) }) {
		return r
	}
	created := false
	// 无论成败都清理：用独立的 context，避免探针被取消时留下残留
	defer func() {
		if !created {
			return
		}
		cctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		r.run("delete-env", func() error {
			return zl.Do(cctx, "DELETE", "/openapi/environments/"+name+pq+"&isDelete=true", nil, nil)
		})
		r.run("namespace-removed", func() error {
			return waitFor(cctx, 2*time.Minute, func() (bool, error) {
				_, err := kc.CoreV1().Namespaces().Get(cctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					return true, nil
				}
				return false, err
			}, "namespace "+name+" still exists after the environment was deleted")
		})
		r.run("env-gone", func() error {
			err := zl.Do(cctx, "GET", "/openapi/environments/"+name+pq, nil, nil)
			if ae, ok := err.(*zlite.APIError); ok && (ae.Status == http.StatusNotFound || ae.Status == http.StatusBadRequest) {
				return nil
			}
			if err == nil {
				return fmt.Errorf("environment %s is still returned by the API after deletion", name)
			}
			return err
		})
	}()

	services := make([]map[string]any, 0, len(sp.Services))
	for _, s := range sp.Services {
		services = append(services, map[string]any{"service_name": s})
	}
	if !r.run("create-env", func() error {
		created = true // 创建失败也可能留下半成品，所以也要清理
		return zl.Do(ctx, "POST", "/openapi/environments"+pq, map[string]any{
			"production": false, "project_key": sp.Project, "env_key": name, "cluster_id": sp.ClusterID, "namespace": name,
			"registry_id": sp.RegistryID, "global_variables": []any{}, "services": services,
		}, nil)
	}) {
		return r
	}
	if !r.run("env-running", func() error {
		return waitFor(ctx, sp.EnvTimeout, func() (bool, error) {
			var env struct {
				Status   string `json:"status"`
				Services []struct {
					Name   string `json:"service_name"`
					Status string `json:"status"`
				} `json:"services"`
			}
			if err := zl.Do(ctx, "GET", "/openapi/environments/"+name+pq, nil, &env); err != nil {
				return false, err
			}
			if len(env.Services) != len(sp.Services) {
				return false, fmt.Errorf("environment has %d services, want %d", len(env.Services), len(sp.Services))
			}
			for _, s := range env.Services {
				if s.Status != "running" {
					return false, nil
				}
			}
			return env.Status == "success", nil
		}, "environment did not become running in time")
	}) {
		return r
	}
	if len(sp.Services) > 0 {
		if !r.run("scale", func() error {
			if err := zl.Do(ctx, "POST", "/openapi/environments/scale"+pq, map[string]any{
				"project_key": sp.Project, "env_key": name, "service_name": sp.Services[0], "workload_name": sp.Services[0], "workload_type": "Deployment", "target_replicas": 2,
			}, nil); err != nil {
				return err
			}
			return waitFor(ctx, sp.EnvTimeout, func() (bool, error) {
				d, err := kc.AppsV1().Deployments(name).Get(ctx, sp.Services[0], metav1.GetOptions{})
				if err != nil {
					return false, err
				}
				return d.Status.AvailableReplicas == 2, nil
			}, "scaled deployment did not reach 2 available replicas")
		}) {
			return r
		}
	}
	if sp.Workflow != "" {
		r.run("workflow", func() error { return runWorkflow(ctx, zl, sp) })
	}
	return r
}

func runWorkflow(ctx context.Context, zl *zlite.Client, sp SyntheticSpec) error {
	var inputs any = []any{}
	if len(sp.WorkflowInputs) > 0 {
		if err := json.Unmarshal(sp.WorkflowInputs, &inputs); err != nil {
			return fmt.Errorf("workflowInputs is not valid JSON: %w", err)
		}
	}
	var created struct {
		TaskID int64 `json:"task_id"`
	}
	if err := zl.Do(ctx, "POST", "/openapi/workflows/custom/task", map[string]any{"project_key": sp.Project, "workflow_key": sp.Workflow, "inputs": inputs}, &created); err != nil {
		return err
	}
	if created.TaskID == 0 {
		return fmt.Errorf("creating the task returned no task_id")
	}
	var last string
	err := waitFor(ctx, sp.TaskTimeout, func() (bool, error) {
		var t struct {
			Status string `json:"status"`
			Stages []struct {
				Jobs []struct {
					Name, Error string
				} `json:"jobs"`
			} `json:"stages"`
		}
		if err := zl.Do(ctx, "GET", fmt.Sprintf("/openapi/workflows/custom/task?workflowKey=%s&taskId=%d", url.QueryEscape(sp.Workflow), created.TaskID), nil, &t); err != nil {
			return false, err
		}
		last = t.Status
		switch t.Status {
		case "passed":
			return true, nil
		case "failed", "timeout", "cancelled", "reject":
			msg := ""
			for _, s := range t.Stages {
				for _, j := range s.Jobs {
					if j.Error != "" {
						msg = j.Name + ": " + j.Error
					}
				}
			}
			return false, fmt.Errorf("task %d ended with status %s %s", created.TaskID, t.Status, msg)
		}
		return false, nil
	}, "task did not finish in time")
	if err != nil {
		return fmt.Errorf("%w (last status %q)", err, last)
	}
	return nil
}

// waitFor 每 2 秒检查一次，直到条件成立、超时或出现明确的错误。
// 条件函数返回错误就立刻失败并如实报告（比如任务已经 failed，或者 API 返回了错误），不会把真实原因吞成“超时”。
func waitFor(ctx context.Context, d time.Duration, cond func() (bool, error), timeoutMsg string) error {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		ok, err := cond()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s (after %s)", timeoutMsg, d)
		case <-tick.C:
		}
	}
}
