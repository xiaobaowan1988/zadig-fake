package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/fix"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/runner"
)

var FixGVK = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: "FixProposal"}

// FixProposal 的阶段。Agent 的输出永远不被信任：必须经过 Verifying 才可能走到 PROpened。
const (
	FixAgentRunning = "AgentRunning"
	FixVerifying    = "Verifying"
	FixVerified     = "Verified" // dryRun：验证通过，但没有开 PR
	FixPublishing   = "Publishing"
	FixPROpened     = "PROpened"
	FixFailed       = "Failed"
)

type FixProposalReconciler struct {
	client.Client
	Runner   runner.Runner
	Recorder record.EventRecorder
}

func (r *FixProposalReconciler) SetupWithManager(mgr ctrl.Manager) error {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(FixGVK)
	return ctrl.NewControllerManagedBy(mgr).For(u).Complete(r)
}

func (r *FixProposalReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	fp := &unstructured.Unstructured{}
	fp.SetGroupVersionKind(FixGVK)
	if err := r.Get(ctx, req.NamespacedName, fp); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	phase, _, _ := unstructured.NestedString(fp.Object, "status", "phase")
	switch phase {
	case FixVerified, FixPROpened, FixFailed:
		return ctrl.Result{}, nil
	case "":
		return r.startAgent(ctx, fp, 1, "")
	case FixAgentRunning, FixVerifying, FixPublishing:
		return r.poll(ctx, fp, phase)
	}
	return ctrl.Result{}, nil
}

/* ------------------------------ 规格读取 ------------------------------ */

func sp(fp *unstructured.Unstructured, def string, path ...string) string {
	return strOr(fp.Object, def, append([]string{"spec"}, path...)...)
}

func (r *FixProposalReconciler) secretEnv(fp *unstructured.Unstructured, field, env string) []runner.SecretEnv {
	name := sp(fp, "", "secrets", field, "name")
	if name == "" {
		return nil
	}
	return []runner.SecretEnv{{Env: env, Secret: name, Key: sp(fp, "token", "secrets", field, "key")}}
}

func (r *FixProposalReconciler) agentSpec(fp *unstructured.Unstructured, attempt int, feedback string) runner.Spec {
	name := fmt.Sprintf("%s-agent-%d", fp.GetName(), attempt)
	in := map[string]string{"evidence.md": sp(fp, "", "evidence")}
	args := []string{"agent", "--repo", sp(fp, "", "repo", "url"), "--base", sp(fp, "", "repo", "baseCommit"), "--evidence", "{{inputs}}/evidence.md",
		"--timeout", fmt.Sprintf("%ds", intOr(fp.Object, 1200, "spec", "agent", "timeoutSeconds"))}
	if base := sp(fp, "", "repo", "baseBranch"); base != "" && sp(fp, "", "repo", "baseCommit") == "" {
		args = append(args, "--base-branch", base)
	}
	if feedback != "" {
		in["feedback.md"] = feedback
		args = append(args, "--feedback", "{{inputs}}/feedback.md")
	}
	if c := sp(fp, "", "agent", "command"); c != "" {
		args = append(args, "--agent-cmd", c)
	}
	secrets := append(r.secretEnv(fp, "agent", "ANTHROPIC_API_KEY"), r.secretEnv(fp, "repoRead", "GIT_READ_TOKEN")...)
	return runner.Spec{Name: name, Args: args, Inputs: in, SecretEnv: secrets, Timeout: intOr(fp.Object, 1200, "spec", "agent", "timeoutSeconds") + 300}
}

func (r *FixProposalReconciler) verifySpec(fp *unstructured.Unstructured, attempt int, patch, base string) runner.Spec {
	args := []string{"verify", "--repo", sp(fp, "", "repo", "url"), "--base", base, "--patch", "{{inputs}}/patch.diff", "--workdir", sp(fp, "backend", "verify", "workdir")}
	if e := sp(fp, "", "verify", "env"); e != "" {
		args = append(args, "--env", e)
	}
	if p := sp(fp, "", "verify", "policyJSON"); p != "" {
		args = append(args, "--policy", p)
	}
	// 验证 Job 没有 Anthropic key：跑 Agent 产出的代码的地方，拿不到 Agent 的凭据
	return runner.Spec{Name: fmt.Sprintf("%s-verify-%d", fp.GetName(), attempt), Args: args, Inputs: map[string]string{"patch.diff": patch},
		SecretEnv: r.secretEnv(fp, "repoRead", "GIT_READ_TOKEN"), Timeout: 1800}
}

/* ------------------------------ 状态机 ------------------------------ */

func (r *FixProposalReconciler) setStatus(ctx context.Context, fp *unstructured.Unstructured, mut func(st map[string]any)) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(FixGVK)
		if err := r.Get(ctx, client.ObjectKeyFromObject(fp), cur); err != nil {
			return err
		}
		st, _, _ := unstructured.NestedMap(cur.Object, "status")
		if st == nil {
			st = map[string]any{}
		}
		mut(st)
		st["updateTime"] = time.Now().UTC().Format(time.RFC3339)
		cur.Object["status"] = st
		if err := r.Status().Update(ctx, cur); err != nil {
			return err
		}
		fp.Object = cur.Object
		return nil
	})
}

func (r *FixProposalReconciler) startAgent(ctx context.Context, fp *unstructured.Unstructured, attempt int, feedback string) (ctrl.Result, error) {
	h, err := r.Runner.Start(ctx, r.agentSpec(fp, attempt, feedback))
	if err != nil {
		return r.fail(ctx, fp, fmt.Sprintf("cannot start the agent run: %v", err))
	}
	r.Recorder.Eventf(fp, corev1.EventTypeNormal, "AgentStarted", "attempt %d", attempt)
	return ctrl.Result{RequeueAfter: 5 * time.Second}, r.setStatus(ctx, fp, func(st map[string]any) {
		st["phase"], st["attempt"], st["runHandle"] = FixAgentRunning, int64(attempt), h
	})
}

func (r *FixProposalReconciler) poll(ctx context.Context, fp *unstructured.Unstructured, phase string) (ctrl.Result, error) {
	lg := log.FromContext(ctx)
	handle, _, _ := unstructured.NestedString(fp.Object, "status", "runHandle")
	attempt := int(intOr(fp.Object, 1, "status", "attempt"))
	st, err := r.Runner.Poll(ctx, handle)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return r.retryOrFail(ctx, fp, attempt, "the run disappeared")
		}
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
	}
	if !st.Done {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	defer r.Runner.Cleanup(context.Background(), handle)
	if st.Output == "" {
		return r.retryOrFail(ctx, fp, attempt, "the run produced no result: "+st.Reason)
	}
	lg.Info("run finished", "phase", phase, "attempt", attempt)

	switch phase {
	case FixAgentRunning:
		var res struct {
			OK      bool   `json:"ok"`
			Patch   string `json:"patch"`
			Error   string `json:"error"`
			BaseSHA string `json:"base_sha"`
			LogTail string `json:"log_tail"`
		}
		if err := json.Unmarshal([]byte(st.Output), &res); err != nil {
			return r.retryOrFail(ctx, fp, attempt, "unreadable agent result: "+err.Error())
		}
		if !res.OK || strings.TrimSpace(res.Patch) == "" {
			return r.retryOrFail(ctx, fp, attempt, orStr(res.Error, "the agent produced no patch"))
		}
		if !strings.HasSuffix(res.Patch, "\n") {
			res.Patch += "\n"
		}
		if len(res.Patch) > 200*1024 {
			return r.retryOrFail(ctx, fp, attempt, "the patch is larger than 200KB")
		}
		base := orStr(sp(fp, "", "repo", "baseCommit"), res.BaseSHA)
		if base == "" {
			return r.fail(ctx, fp, "no base commit: set spec.repo.baseCommit")
		}
		hv, err := r.Runner.Start(ctx, r.verifySpec(fp, attempt, res.Patch, base))
		if err != nil {
			return r.fail(ctx, fp, fmt.Sprintf("cannot start verification: %v", err))
		}
		return ctrl.Result{RequeueAfter: 5 * time.Second}, r.setStatus(ctx, fp, func(s map[string]any) {
			s["phase"], s["runHandle"], s["patch"], s["baseCommit"] = FixVerifying, hv, res.Patch, base
		})

	case FixVerifying:
		var rep fix.Report
		if err := json.Unmarshal([]byte(st.Output), &rep); err != nil {
			return r.retryOrFail(ctx, fp, attempt, "unreadable verification report: "+err.Error())
		}
		repMap := map[string]any{}
		b, _ := json.Marshal(rep)
		_ = json.Unmarshal(b, &repMap)
		_ = r.setStatus(ctx, fp, func(s map[string]any) { s["verification"] = repMap })
		if !rep.OK {
			r.Recorder.Eventf(fp, corev1.EventTypeWarning, "PatchRejected", "attempt %d: %s", attempt, rep.Reason)
			return r.retryOrFail(ctx, fp, attempt, "the patch was rejected: "+rep.Reason)
		}
		if boolOr(fp.Object, true, "spec", "dryRun") {
			r.Recorder.Eventf(fp, corev1.EventTypeNormal, "PatchVerified", "dry run: verified, not opening a PR")
			return ctrl.Result{}, r.setStatus(ctx, fp, func(s map[string]any) { s["phase"] = FixVerified })
		}
		return r.startPublish(ctx, fp, attempt, rep)

	case FixPublishing:
		var res struct {
			OK     bool   `json:"ok"`
			Error  string `json:"error"`
			PRURL  string `json:"pr_url"`
			Number int64  `json:"number"`
			Branch string `json:"branch"`
		}
		if err := json.Unmarshal([]byte(st.Output), &res); err != nil || !res.OK {
			msg := res.Error
			if err != nil {
				msg = err.Error()
			}
			return r.fail(ctx, fp, "publishing failed: "+msg) // 发布失败不重试 Agent：补丁本身是好的
		}
		r.Recorder.Eventf(fp, corev1.EventTypeNormal, "PROpened", "%s", res.PRURL)
		if err := r.markIncident(ctx, fp, func(inc map[string]any) { inc["pullRequest"] = res.PRURL }); err != nil {
			lg.Error(err, "cannot record the PR on the incident")
		}
		return ctrl.Result{}, r.setStatus(ctx, fp, func(s map[string]any) {
			s["phase"], s["pullRequest"] = FixPROpened, map[string]any{"url": res.PRURL, "number": res.Number, "branch": res.Branch}
		})
	}
	return ctrl.Result{}, nil
}

func (r *FixProposalReconciler) startPublish(ctx context.Context, fp *unstructured.Unstructured, attempt int, rep fix.Report) (ctrl.Result, error) {
	patch, _, _ := unstructured.NestedString(fp.Object, "status", "patch")
	base, _, _ := unstructured.NestedString(fp.Object, "status", "baseCommit")
	inc := sp(fp, "", "incident")
	title := fmt.Sprintf("[auto-fix] %s", orStr(sp(fp, "", "title"), "fix for incident "+inc))
	body := prBody(fp, rep)
	args := []string{"publish", "--repo", sp(fp, "", "repo", "pushURL"), "--base", base, "--base-branch", sp(fp, "main", "repo", "baseBranch"),
		"--branch", "auto-fix/" + inc, "--patch", "{{inputs}}/patch.diff", "--title", title, "--body", "{{inputs}}/body.md", "--slug", sp(fp, "", "repo", "slug")}
	if api := sp(fp, "", "repo", "apiURL"); api != "" {
		args = append(args, "--api", api)
	}
	spec := runner.Spec{Name: fmt.Sprintf("%s-publish-%d", fp.GetName(), attempt), Args: args, Inputs: map[string]string{"patch.diff": patch, "body.md": body},
		SecretEnv: r.secretEnv(fp, "repoWrite", "GITHUB_TOKEN"), Timeout: 600}
	h, err := r.Runner.Start(ctx, spec)
	if err != nil {
		return r.fail(ctx, fp, fmt.Sprintf("cannot start publishing: %v", err))
	}
	return ctrl.Result{RequeueAfter: 5 * time.Second}, r.setStatus(ctx, fp, func(s map[string]any) { s["phase"], s["runHandle"] = FixPublishing, h })
}

func prBody(fp *unstructured.Unstructured, rep fix.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "> **This pull request was generated automatically by zadig-operator. It is a draft and must be reviewed by a human before merging.**\n\n")
	fmt.Fprintf(&b, "## Incident\n%s\n\n", sp(fp, "", "evidence"))
	fmt.Fprintf(&b, "## What was verified\n")
	for _, s := range rep.Steps {
		mark := "✅"
		if !s.OK {
			mark = "❌"
		}
		fmt.Fprintf(&b, "- %s `%s` (%.1fs)\n", mark, s.Name, s.Seconds)
	}
	fmt.Fprintf(&b, "\nNew tests: %s\nFiles: %s (%d changed lines)\n\n", strings.Join(rep.NewTests, ", "), strings.Join(rep.Files, ", "), rep.Changed)
	fmt.Fprintf(&b, "The new tests fail on the base commit without the fix and pass with it; the full test suite passes. This does not prove the root cause is correct — please review the change itself.\n")
	return b.String()
}

func (r *FixProposalReconciler) retryOrFail(ctx context.Context, fp *unstructured.Unstructured, attempt int, why string) (ctrl.Result, error) {
	max := int(intOr(fp.Object, 2, "spec", "maxAttempts"))
	if attempt >= max {
		return r.fail(ctx, fp, fmt.Sprintf("gave up after %d attempts; last reason: %s", attempt, why))
	}
	_ = r.setStatus(ctx, fp, func(s map[string]any) { s["lastRejection"] = why })
	return r.startAgent(ctx, fp, attempt+1, why)
}

func (r *FixProposalReconciler) fail(ctx context.Context, fp *unstructured.Unstructured, why string) (ctrl.Result, error) {
	r.Recorder.Eventf(fp, corev1.EventTypeWarning, "FixFailed", "%s", why)
	_ = r.markIncident(ctx, fp, func(inc map[string]any) { inc["phase"] = PhaseEscalated }) // 修不了就交给人
	return ctrl.Result{}, r.setStatus(ctx, fp, func(s map[string]any) { s["phase"], s["error"] = FixFailed, why })
}

// markIncident 改关联的 Incident 的 status。
func (r *FixProposalReconciler) markIncident(ctx context.Context, fp *unstructured.Unstructured, mut func(st map[string]any)) error {
	name := sp(fp, "", "incident")
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		inc := &unstructured.Unstructured{}
		inc.SetGroupVersionKind(IncidentGVK)
		if err := r.Get(ctx, types.NamespacedName{Namespace: fp.GetNamespace(), Name: name}, inc); err != nil {
			return client.IgnoreNotFound(err)
		}
		st, _, _ := unstructured.NestedMap(inc.Object, "status")
		if st == nil {
			st = map[string]any{}
		}
		if ph, _ := st["phase"].(string); ph == PhaseResolved {
			return nil // 已经好了，不要再改
		}
		mut(st)
		inc.Object["status"] = st
		return r.Status().Update(ctx, inc)
	})
}
