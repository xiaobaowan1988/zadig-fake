// Package remediate 是运维类自动修复：只做幂等、可回退、范围受限的动作。
//
// 护栏（每一条都在代码里强制，不是约定）：
//   - 默认 dryRun：只记录"本来会做什么"，不动任何东西
//   - 只处理 consistency 类的发现；code / environment / unknown 一律不碰
//   - 只动自己创建的东西：命名空间必须匹配 ^probe-\d+$，并在执行前重新确认年龄
//   - 每个 Incident 最多尝试 MaxAttempts 次，超过就升级给人（Escalated）
//   - 两次修复之间有冷却时间，每小时有总数上限
package remediate

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/probe"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

const (
	CleanupProbeResidue = "cleanupProbeResidue" // 清理合成事务残留的环境 / 命名空间
	CancelStuckTasks    = "cancelStuckTasks"    // 取消卡住太久的任务
)

type Policy struct {
	Enabled bool
	DryRun  bool
	Actions map[string]bool
	// 没有对应的环境记录、只剩一个孤立命名空间时，是否允许直接删命名空间（需要额外的 RBAC）
	AllowOrphanNamespaceDelete bool
	MaxAttempts                int           // 每个 Incident 最多几次
	MaxPerHour                 int           // 每个探针每小时最多几次动作
	Cooldown                   time.Duration // 两轮修复之间的最短间隔
	MinAge                     time.Duration // 残留命名空间至少存在多久才允许清理
	EscalateAfter              time.Duration // 动手之后问题还在、且没有更多可做的事，等这么久再升级给人（删除命名空间本身需要时间）
}

func (p Policy) Allows(action string) bool { return p.Enabled && p.Actions[action] }

// Outcome 是一次动作的结果，会写进 Incident 的 status.remediations。
type Outcome struct {
	Time   string `json:"time"`
	Action string `json:"action"`
	Target string `json:"target"`
	Result string `json:"result"` // done | dry-run | skipped | waiting | failed
	Detail string `json:"detail,omitempty"`
}

var probeNS = regexp.MustCompile(`^probe-\d+$`)

// Run 针对一批发现执行（或在 dryRun 下只记录）允许的动作。
func Run(ctx context.Context, p Policy, zl *zlite.Client, kc kubernetes.Interface, findings []probe.Finding) []Outcome {
	var out []Outcome
	now := func() string { return time.Now().UTC().Format(time.RFC3339) }
	add := func(action, target, result, detail string) {
		out = append(out, Outcome{Time: now(), Action: action, Target: target, Result: result, Detail: detail})
	}
	for _, f := range findings {
		switch f.Kind {
		case "leftover-namespace":
			if !p.Allows(CleanupProbeResidue) {
				add(CleanupProbeResidue, f.Target, "skipped", "action not enabled in the policy")
				continue
			}
			cleanupNamespace(ctx, p, zl, kc, f, add)
		case "stuck-task":
			if !p.Allows(CancelStuckTasks) {
				add(CancelStuckTasks, f.Target, "skipped", "action not enabled in the policy")
				continue
			}
			if p.DryRun {
				add(CancelStuckTasks, f.Target, "dry-run", "would cancel the task")
				continue
			}
			err := zl.Do(ctx, "DELETE", fmt.Sprintf("/openapi/workflows/custom/task?projectKey=%s&workflowKey=%s&taskId=%d", url.QueryEscape(f.Project), url.QueryEscape(f.Workflow), f.TaskID), nil, nil)
			if err != nil {
				add(CancelStuckTasks, f.Target, "failed", err.Error())
			} else {
				add(CancelStuckTasks, f.Target, "done", "task cancelled")
			}
		default:
			add("none", f.Target, "skipped", f.Kind+" has no automatic remediation; needs a human")
		}
	}
	return out
}

func cleanupNamespace(ctx context.Context, p Policy, zl *zlite.Client, kc kubernetes.Interface, f probe.Finding, add func(a, t, r, d string)) {
	const action = CleanupProbeResidue
	// 护栏 1：名字必须是合成事务自己创建的
	if !probeNS.MatchString(f.Target) {
		add(action, f.Target, "skipped", "name does not match ^probe-<digits>$; refusing to touch it")
		return
	}
	// 护栏 2：执行前重新读一遍，确认还在、没在删除中、年龄够大
	ns, err := kc.CoreV1().Namespaces().Get(ctx, f.Target, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		add(action, f.Target, "skipped", "namespace is already gone")
		return
	}
	if err != nil {
		add(action, f.Target, "failed", err.Error())
		return
	}
	if age := time.Since(ns.CreationTimestamp.Time); age < p.MinAge {
		add(action, f.Target, "skipped", fmt.Sprintf("namespace is only %s old (min %s)", age.Round(time.Second), p.MinAge))
		return
	}
	if ns.DeletionTimestamp != nil {
		add(action, f.Target, "waiting", "namespace is already terminating; waiting for it to finish")
		return
	}
	if p.DryRun {
		add(action, f.Target, "dry-run", "would delete the environment record and namespace")
		return
	}
	// 优先走 zadig-lite 的 API：它会把环境记录、Argo Application 等一起清掉
	err = zl.Do(ctx, "DELETE", "/openapi/environments/"+f.Target+"?projectKey="+url.QueryEscape(f.Project)+"&isDelete=true", nil, nil)
	if err == nil {
		add(action, f.Target, "done", "deleted through the zadig-lite API")
		return
	}
	ae, isAPI := err.(*zlite.APIError)
	recordMissing := isAPI && (ae.Status == http.StatusNotFound || ae.Status == http.StatusBadRequest)
	if !recordMissing {
		add(action, f.Target, "failed", err.Error())
		return
	}
	// 没有环境记录，只剩孤立的命名空间
	if !p.AllowOrphanNamespaceDelete {
		add(action, f.Target, "skipped", "no environment record; deleting an orphan namespace is not allowed by the policy")
		return
	}
	if err := kc.CoreV1().Namespaces().Delete(ctx, f.Target, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		add(action, f.Target, "failed", err.Error())
		return
	}
	add(action, f.Target, "done", "deleted the orphan namespace")
}
