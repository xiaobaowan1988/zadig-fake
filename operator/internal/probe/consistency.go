package probe

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

type ConsistencySpec struct {
	Project string
	// 运行超过这个时间还没结束的任务视为卡住
	StuckAfter time.Duration
	// probe- 开头的命名空间超过这个时间还在，视为合成事务的残留
	LeftoverAfter time.Duration
}

// Consistency 对比 zadig-lite 记录的状态和集群里的实际状态。
func Consistency(ctx context.Context, zl *zlite.Client, kc kubernetes.Interface, sp ConsistencySpec) *Result {
	if sp.StuckAfter == 0 {
		sp.StuckAfter = 2 * time.Hour
	}
	if sp.LeftoverAfter == 0 {
		sp.LeftoverAfter = 15 * time.Minute
	}
	r := &Result{}
	pq := "?projectKey=" + url.QueryEscape(sp.Project)
	if !r.run("health", func() error { return zl.Do(ctx, "GET", "/api/health", nil, nil) }) {
		return r
	}
	r.run("env-namespaces", func() error {
		var envs []struct {
			Key       string `json:"env_key"`
			Namespace string `json:"namespace"`
		}
		if err := zl.Do(ctx, "GET", "/openapi/environments"+pq, nil, &envs); err != nil {
			return err
		}
		var bad []string
		for _, e := range envs {
			ns, err := kc.CoreV1().Namespaces().Get(ctx, e.Namespace, metav1.GetOptions{})
			switch {
			case err != nil:
				bad = append(bad, fmt.Sprintf("environment %s: namespace %s is missing (%v)", e.Key, e.Namespace, shortErr(err)))
				r.Findings = append(r.Findings, Finding{Kind: "env-namespace-missing", Project: sp.Project, Target: e.Namespace, Detail: e.Key})
			case ns.DeletionTimestamp != nil:
				bad = append(bad, fmt.Sprintf("environment %s: namespace %s is Terminating", e.Key, e.Namespace))
			}
		}
		return joinIssues(bad)
	})
	r.run("stuck-tasks", func() error {
		var wfs struct {
			Workflows []struct {
				Name string `json:"workflow_key"`
			} `json:"workflows"`
		}
		if err := zl.Do(ctx, "GET", "/openapi/workflows"+pq, nil, &wfs); err != nil {
			return err
		}
		var bad []string
		for _, w := range wfs.Workflows {
			var ts struct {
				Total int `json:"total"`
				Tasks []struct {
					ID      int64  `json:"task_id"`
					Status  string `json:"status"`
					Created int64  `json:"create_time"`
				} `json:"workflow_tasks"`
			}
			if err := zl.Do(ctx, "GET", "/openapi/workflows/custom/"+url.PathEscape(w.Name)+"/tasks"+pq+"&pageNum=1&pageSize=20", nil, &ts); err != nil {
				return err
			}
			for _, t := range ts.Tasks {
				if (t.Status == "running" || t.Status == "queued") && t.Created > 0 && time.Since(time.Unix(t.Created, 0)) > sp.StuckAfter {
					bad = append(bad, fmt.Sprintf("task %s#%d has been %s for %s", w.Name, t.ID, t.Status, time.Since(time.Unix(t.Created, 0)).Round(time.Minute)))
					r.Findings = append(r.Findings, Finding{Kind: "stuck-task", Project: sp.Project, Target: fmt.Sprintf("%s#%d", w.Name, t.ID), Workflow: w.Name, TaskID: t.ID})
				}
			}
		}
		return joinIssues(bad)
	})
	r.run("leftover-probe-namespaces", func() error {
		nss, err := kc.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		var bad []string
		for _, n := range nss.Items {
			if strings.HasPrefix(n.Name, "probe-") && time.Since(n.CreationTimestamp.Time) > sp.LeftoverAfter {
				bad = append(bad, fmt.Sprintf("namespace %s was left behind by a synthetic probe (%s old)", n.Name, time.Since(n.CreationTimestamp.Time).Round(time.Minute)))
				r.Findings = append(r.Findings, Finding{Kind: "leftover-namespace", Project: sp.Project, Target: n.Name})
			}
		}
		return joinIssues(bad)
	})
	return r
}

func joinIssues(issues []string) error {
	if len(issues) == 0 {
		return nil
	}
	return fmt.Errorf("%d inconsistencies: %s", len(issues), strings.Join(issues, "; "))
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}
