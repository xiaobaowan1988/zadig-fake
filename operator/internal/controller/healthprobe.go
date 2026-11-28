// Package controller 实现 HealthProbe 的调和：按周期跑探针，更新状态，连续失败时创建 Incident，恢复后关闭。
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
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/probe"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/remediate"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/triage"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

const Group = "ops.zadig-lite.io"

var (
	ProbeGVK    = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: "HealthProbe"}
	IncidentGVK = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: "Incident"}
)

const (
	PhaseDetected    = "Detected"
	PhaseTriaged     = "Triaged"
	PhaseResolved    = "Resolved"
	PhaseRemediating = "Remediating"
	PhaseEscalated   = "Escalated" // 自动修复没解决，需要人处理
	probeLabel       = Group + "/probe"
)

type HealthProbeReconciler struct {
	client.Client
	KC       kubernetes.Interface
	Recorder record.EventRecorder
}

func (r *HealthProbeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(ProbeGVK)
	return ctrl.NewControllerManagedBy(mgr).For(u).WithOptions(ctrlOptions()).Complete(r)
}

func (r *HealthProbeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	lg := log.FromContext(ctx)
	hp := &unstructured.Unstructured{}
	hp.SetGroupVersionKind(ProbeGVK)
	if err := r.Get(ctx, req.NamespacedName, hp); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	interval := time.Duration(intOr(hp.Object, 300, "spec", "intervalSeconds")) * time.Second
	// 没到下一次执行时间就等；规格改了（generation 变了）则立刻重跑
	observed, _, _ := unstructured.NestedInt64(hp.Object, "status", "observedGeneration")
	if last := parseTime(hp.Object, "status", "lastRunTime"); !last.IsZero() && observed == hp.GetGeneration() {
		if wait := time.Until(last.Add(interval)); wait > 0 {
			return ctrl.Result{RequeueAfter: wait}, nil
		}
	}

	token, err := r.token(ctx, hp)
	if err != nil {
		return r.record(ctx, hp, nil, nil, fmt.Errorf("cannot read the API token: %w", err), interval)
	}
	base, _, _ := unstructured.NestedString(hp.Object, "spec", "target", "url")
	zl := zlite.New(base, token)

	timeout := 12 * time.Minute
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var res *probe.Result
	typ, _, _ := unstructured.NestedString(hp.Object, "spec", "type")
	switch typ {
	case "synthetic":
		res = probe.Synthetic(pctx, zl, r.KC, syntheticSpec(hp))
	case "consistency":
		res = probe.Consistency(pctx, zl, r.KC, probe.ConsistencySpec{
			Project:       strOr(hp.Object, "demo", "spec", "consistency", "project"),
			StuckAfter:    time.Duration(intOr(hp.Object, 7200, "spec", "consistency", "stuckAfterSeconds")) * time.Second,
			LeftoverAfter: time.Duration(intOr(hp.Object, 900, "spec", "consistency", "leftoverAfterSeconds")) * time.Second,
		})
	default:
		return r.record(ctx, hp, nil, nil, fmt.Errorf("unknown probe type %q (want synthetic or consistency)", typ), interval)
	}
	lg.Info("probe finished", "probe", req.NamespacedName, "ok", res.OK(), "summary", res.Summary())
	return r.record(ctx, hp, res, zl, nil, interval)
}

func syntheticSpec(hp *unstructured.Unstructured) probe.SyntheticSpec {
	sp := probe.SyntheticSpec{
		Project:    strOr(hp.Object, "demo", "spec", "synthetic", "project"),
		ClusterID:  strOr(hp.Object, "", "spec", "synthetic", "clusterID"),
		RegistryID: strOr(hp.Object, "", "spec", "synthetic", "registryID"),
		Workflow:   strOr(hp.Object, "", "spec", "synthetic", "workflow"),
	}
	svcs, _, _ := unstructured.NestedStringSlice(hp.Object, "spec", "synthetic", "services")
	sp.Services = svcs
	if in := strOr(hp.Object, "", "spec", "synthetic", "workflowInputs"); in != "" {
		sp.WorkflowInputs = json.RawMessage(in)
	}
	return sp
}

func (r *HealthProbeReconciler) token(ctx context.Context, hp *unstructured.Unstructured) (string, error) {
	name, _, _ := unstructured.NestedString(hp.Object, "spec", "target", "tokenSecretRef", "name")
	key := strOr(hp.Object, "token", "spec", "target", "tokenSecretRef", "key")
	if name == "" {
		return "", fmt.Errorf("spec.target.tokenSecretRef.name is required")
	}
	var sec corev1.Secret
	if err := r.Get(ctx, types.NamespacedName{Namespace: hp.GetNamespace(), Name: name}, &sec); err != nil {
		return "", err
	}
	v, ok := sec.Data[key]
	if !ok || len(v) == 0 {
		return "", fmt.Errorf("secret %s has no key %q", name, key)
	}
	return string(v), nil
}

// record 把结果写进状态，并按需创建 / 更新 / 关闭 Incident。configErr 表示探针本身配置有问题（不是被测系统的问题）。
func (r *HealthProbeReconciler) record(ctx context.Context, hp *unstructured.Unstructured, res *probe.Result, zl *zlite.Client, configErr error, interval time.Duration) (ctrl.Result, error) {
	threshold := intOr(hp.Object, 2, "spec", "failureThreshold")
	now := time.Now().UTC().Format(time.RFC3339)
	var failed *probe.Step
	if res != nil {
		failed = res.Failed()
	}

	steps := []any{}
	if res != nil {
		for _, s := range res.Steps {
			m := map[string]any{"name": s.Name, "ok": s.OK, "seconds": float64(int(s.Seconds*10)) / 10}
			if s.Error != "" {
				m["error"] = s.Error
			}
			steps = append(steps, m)
		}
	}

	var failures int64
	var lastErr string
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(ProbeGVK)
		if err := r.Get(ctx, client.ObjectKeyFromObject(hp), cur); err != nil {
			return err
		}
		prev, _, _ := unstructured.NestedInt64(cur.Object, "status", "consecutiveFailures")
		failures = 0
		switch {
		case configErr != nil:
			failures, lastErr = prev+1, configErr.Error()
		case failed != nil:
			failures, lastErr = prev+1, res.Summary()
		}
		st := map[string]any{"lastRunTime": now, "observedGeneration": cur.GetGeneration(), "consecutiveFailures": failures, "steps": steps}
		switch {
		case failures == 0:
			st["lastResult"], st["lastSuccessTime"] = "Passed", now
		default:
			st["lastResult"], st["lastError"] = "Failed", lastErr
			if old, ok, _ := unstructured.NestedString(cur.Object, "status", "lastSuccessTime"); ok {
				st["lastSuccessTime"] = old
			}
		}
		if inc, ok, _ := unstructured.NestedString(cur.Object, "status", "openIncident"); ok && failures > 0 {
			st["openIncident"] = inc
		}
		for _, k := range []string{"remediationWindowStart", "remediationCount"} { // 每小时上限的计数不能被覆盖掉
			if v, ok, _ := unstructured.NestedFieldNoCopy(cur.Object, "status", k); ok {
				st[k] = v
			}
		}
		cur.Object["status"] = st
		return r.Status().Update(ctx, cur)
	})
	if err != nil {
		return ctrl.Result{}, err
	}

	switch {
	case failures == 0:
		if err := r.resolveIncidents(ctx, hp); err != nil {
			return ctrl.Result{}, err
		}
	case failures >= threshold:
		var v triage.Verdict
		step := "config"
		if configErr != nil {
			v = triage.Verdict{Category: triage.Unknown, Reason: "the probe itself is misconfigured", Suggestion: "fix the HealthProbe spec"}
		} else {
			step, v = failed.Name, triage.Classify(failed.Name, failed.Err)
		}
		incName, err := r.raiseIncident(ctx, hp, step, lastErr, v, steps, failures)
		if err != nil {
			return ctrl.Result{}, err
		}
		if v.Category == triage.Code && boolOr(hp.Object, false, "spec", "autofix", "enabled") {
			if err := r.requestFix(ctx, hp, incName, step, lastErr, v, steps); err != nil {
				return ctrl.Result{}, err
			}
		}
		if res != nil && zl != nil && v.Category == triage.Consistency {
			if err := r.remediate(ctx, hp, incName, res, zl); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	return ctrl.Result{RequeueAfter: interval}, nil
}

func (r *HealthProbeReconciler) openIncident(ctx context.Context, hp *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: "IncidentList"})
	if err := r.List(ctx, list, client.InNamespace(hp.GetNamespace()), client.MatchingLabels{probeLabel: hp.GetName()}); err != nil {
		return nil, err
	}
	for i := range list.Items {
		if ph, _, _ := unstructured.NestedString(list.Items[i].Object, "status", "phase"); ph != PhaseResolved {
			return &list.Items[i], nil
		}
	}
	return nil, nil
}

func (r *HealthProbeReconciler) raiseIncident(ctx context.Context, hp *unstructured.Unstructured, step, errMsg string, v triage.Verdict, steps []any, failures int64) (string, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	inc, err := r.openIncident(ctx, hp)
	if err != nil {
		return "", err
	}
	status := map[string]any{
		"phase": PhaseTriaged, "category": string(v.Category), "reason": v.Reason, "suggestion": v.Suggestion,
		"failingStep": step, "lastError": errMsg, "lastSeen": now, "occurrences": failures, "steps": steps,
	}
	if inc == nil {
		inc = &unstructured.Unstructured{}
		inc.SetGroupVersionKind(IncidentGVK)
		inc.SetNamespace(hp.GetNamespace())
		inc.SetName(fmt.Sprintf("%s-%d", hp.GetName(), time.Now().Unix()))
		inc.SetLabels(map[string]string{probeLabel: hp.GetName(), Group + "/category": string(v.Category)})
		inc.Object["spec"] = map[string]any{"probe": hp.GetName(), "category": string(v.Category), "failingStep": step, "summary": v.Reason}
		if err := r.Create(ctx, inc); err != nil {
			return "", err
		}
		status["firstSeen"] = now
		r.Recorder.Eventf(hp, corev1.EventTypeWarning, "IncidentDetected", "%s: %s (%s)", v.Category, v.Reason, errMsg)
	} else {
		if fs, ok, _ := unstructured.NestedString(inc.Object, "status", "firstSeen"); ok {
			status["firstSeen"] = fs
		}
		// 已经升级给人、或正在自动修复的 Incident，不要被改回 Triaged；修复记录也要保留
		if ph, _, _ := unstructured.NestedString(inc.Object, "status", "phase"); ph == PhaseEscalated || ph == PhaseRemediating {
			status["phase"] = ph
		}
		if rem, ok, _ := unstructured.NestedSlice(inc.Object, "status", "remediations"); ok {
			status["remediations"] = rem
		}
	}
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := inc.DeepCopy()
		if err := r.Get(ctx, client.ObjectKeyFromObject(inc), cur); err != nil {
			return err
		}
		cur.Object["status"] = status
		return r.Status().Update(ctx, cur)
	}); err != nil {
		return "", err
	}
	// 记到探针状态里，方便 kubectl get 直接看到
	return inc.GetName(), retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(ProbeGVK)
		if err := r.Get(ctx, client.ObjectKeyFromObject(hp), cur); err != nil {
			return err
		}
		_ = unstructured.SetNestedField(cur.Object, inc.GetName(), "status", "openIncident")
		return r.Status().Update(ctx, cur)
	})
}

func (r *HealthProbeReconciler) resolveIncidents(ctx context.Context, hp *unstructured.Unstructured) error {
	inc, err := r.openIncident(ctx, hp)
	if err != nil || inc == nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := inc.DeepCopy()
		if err := r.Get(ctx, client.ObjectKeyFromObject(inc), cur); err != nil {
			return client.IgnoreNotFound(err)
		}
		_ = unstructured.SetNestedField(cur.Object, PhaseResolved, "status", "phase")
		_ = unstructured.SetNestedField(cur.Object, now, "status", "resolvedAt")
		return r.Status().Update(ctx, cur)
	}); err != nil {
		return err
	}
	r.Recorder.Eventf(hp, corev1.EventTypeNormal, "IncidentResolved", "probe passes again; incident %s resolved", inc.GetName())
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(ProbeGVK)
		if err := r.Get(ctx, client.ObjectKeyFromObject(hp), cur); err != nil {
			return err
		}
		unstructured.RemoveNestedField(cur.Object, "status", "openIncident")
		return r.Status().Update(ctx, cur)
	})
}

/* ------------------------------ 小工具 ------------------------------ */

func intOr(obj map[string]any, def int64, path ...string) int64 {
	if v, ok, _ := unstructured.NestedInt64(obj, path...); ok && v > 0 {
		return v
	}
	if f, ok, _ := unstructured.NestedFloat64(obj, path...); ok && f > 0 {
		return int64(f)
	}
	return def
}

func strOr(obj map[string]any, def string, path ...string) string {
	if v, ok, _ := unstructured.NestedString(obj, path...); ok && v != "" {
		return v
	}
	return def
}

func parseTime(obj map[string]any, path ...string) time.Time {
	s, _, _ := unstructured.NestedString(obj, path...)
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

/* ------------------------------ 自动修复 ------------------------------ */

func parsePolicy(hp *unstructured.Unstructured) remediate.Policy {
	pol := remediate.Policy{
		Enabled:                    boolOr(hp.Object, false, "spec", "remediation", "enabled"),
		DryRun:                     boolOr(hp.Object, true, "spec", "remediation", "dryRun"), // 默认只演练
		Actions:                    map[string]bool{},
		AllowOrphanNamespaceDelete: boolOr(hp.Object, false, "spec", "remediation", "allowOrphanNamespaceDelete"),
		MaxAttempts:                int(intOr(hp.Object, 3, "spec", "remediation", "maxAttemptsPerIncident")),
		MaxPerHour:                 int(intOr(hp.Object, 6, "spec", "remediation", "maxActionsPerHour")),
		Cooldown:                   time.Duration(intOr(hp.Object, 300, "spec", "remediation", "cooldownSeconds")) * time.Second,
		MinAge:                     time.Duration(intOr(hp.Object, 600, "spec", "remediation", "minResidueAgeSeconds")) * time.Second,
		EscalateAfter:              time.Duration(intOr(hp.Object, 300, "spec", "remediation", "escalateAfterSeconds")) * time.Second,
	}
	acts, _, _ := unstructured.NestedStringSlice(hp.Object, "spec", "remediation", "actions")
	for _, a := range acts {
		pol.Actions[a] = true
	}
	return pol
}

func boolOr(obj map[string]any, def bool, path ...string) bool {
	if v, ok, _ := unstructured.NestedBool(obj, path...); ok {
		return v
	}
	return def
}

// remediate 在护栏内执行修复，把结果记到 Incident 上；多次修复仍没好就升级给人。
func (r *HealthProbeReconciler) remediate(ctx context.Context, hp *unstructured.Unstructured, incName string, res *probe.Result, zl *zlite.Client) error {
	pol := parsePolicy(hp)
	if !pol.Enabled || len(res.Findings) == 0 {
		return nil
	}
	inc := &unstructured.Unstructured{}
	inc.SetGroupVersionKind(IncidentGVK)
	if err := r.Get(ctx, types.NamespacedName{Namespace: hp.GetNamespace(), Name: incName}, inc); err != nil {
		return err
	}
	if ph, _, _ := unstructured.NestedString(inc.Object, "status", "phase"); ph == PhaseEscalated {
		return nil
	}
	prev, _, _ := unstructured.NestedSlice(inc.Object, "status", "remediations")
	attempts, lastAt, lastActed := 0, time.Time{}, time.Time{}
	for _, x := range prev {
		m, _ := x.(map[string]any)
		t, terr := time.Parse(time.RFC3339, fmt.Sprint(m["time"]))
		if res, _ := m["result"].(string); res == "done" || res == "failed" {
			attempts++
			if terr == nil && t.After(lastActed) {
				lastActed = t
			}
		}
		if terr == nil && t.After(lastAt) {
			lastAt = t
		}
	}
	// 护栏：尝试次数用完 → 升级给人
	if pol.MaxAttempts > 0 && attempts >= pol.MaxAttempts {
		if err := r.setIncidentPhase(ctx, inc, PhaseEscalated); err != nil {
			return err
		}
		r.Recorder.Eventf(hp, corev1.EventTypeWarning, "RemediationEscalated", "%d automatic attempts did not fix incident %s; needs a human", attempts, incName)
		return nil
	}
	// 护栏：冷却
	if !lastAt.IsZero() && time.Since(lastAt) < pol.Cooldown {
		return nil
	}
	// 护栏：每小时上限（计数存在探针状态里）
	winStart := parseTime(hp.Object, "status", "remediationWindowStart")
	count := intOr(hp.Object, 0, "status", "remediationCount")
	if winStart.IsZero() || time.Since(winStart) > time.Hour {
		winStart, count = time.Now().UTC(), 0
	}
	if pol.MaxPerHour > 0 && int(count) >= pol.MaxPerHour {
		r.Recorder.Eventf(hp, corev1.EventTypeWarning, "RemediationRateLimited", "already ran %d actions in the last hour; skipping", count)
		return nil
	}

	outs := remediate.Run(ctx, pol, zl, r.KC, res.Findings)
	if len(outs) == 0 {
		return nil
	}
	acted := 0
	for _, o := range outs {
		if o.Result == "done" || o.Result == "failed" {
			acted++
		}
		r.Recorder.Eventf(hp, corev1.EventTypeNormal, "Remediation", "%s %s: %s %s", o.Action, o.Target, o.Result, o.Detail)
	}
	all := append([]any{}, prev...)
	for _, o := range outs {
		all = append(all, map[string]any{"time": o.Time, "action": o.Action, "target": o.Target, "result": o.Result, "detail": o.Detail})
	}
	if len(all) > 30 {
		all = all[len(all)-30:]
	}
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := inc.DeepCopy()
		if err := r.Get(ctx, client.ObjectKeyFromObject(inc), cur); err != nil {
			return err
		}
		_ = unstructured.SetNestedSlice(cur.Object, all, "status", "remediations")
		if acted > 0 {
			_ = unstructured.SetNestedField(cur.Object, PhaseRemediating, "status", "phase")
		}
		return r.Status().Update(ctx, cur)
	}); err != nil {
		return err
	}
	// 以前动过手、这一轮已经没有可做的了、问题却还在：自动修复到头了，交给人
	if acted == 0 && attempts > 0 && time.Since(lastActed) > pol.EscalateAfter {
		if err := r.setIncidentPhase(ctx, inc, PhaseEscalated); err != nil {
			return err
		}
		r.Recorder.Eventf(hp, corev1.EventTypeWarning, "RemediationEscalated", "earlier actions did not clear incident %s and nothing more can be done automatically; needs a human", incName)
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(ProbeGVK)
		if err := r.Get(ctx, client.ObjectKeyFromObject(hp), cur); err != nil {
			return err
		}
		_ = unstructured.SetNestedField(cur.Object, winStart.Format(time.RFC3339), "status", "remediationWindowStart")
		_ = unstructured.SetNestedField(cur.Object, count+int64(acted), "status", "remediationCount")
		return r.Status().Update(ctx, cur)
	})
}

func (r *HealthProbeReconciler) setIncidentPhase(ctx context.Context, inc *unstructured.Unstructured, phase string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := inc.DeepCopy()
		if err := r.Get(ctx, client.ObjectKeyFromObject(inc), cur); err != nil {
			return err
		}
		_ = unstructured.SetNestedField(cur.Object, phase, "status", "phase")
		return r.Status().Update(ctx, cur)
	})
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// requestFix 为 code 类的 Incident 创建一个 FixProposal（每个 Incident 只创建一个）。
// 把规格拷贝一份进去：之后改探针的配置不会影响已经在进行的修复。
func (r *HealthProbeReconciler) requestFix(ctx context.Context, hp *unstructured.Unstructured, incName, step, errMsg string, v triage.Verdict, steps []any) error {
	name := "fix-" + incName
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(FixGVK)
	err := r.Get(ctx, types.NamespacedName{Namespace: hp.GetNamespace(), Name: name}, existing)
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	af, _, _ := unstructured.NestedMap(hp.Object, "spec", "autofix")
	var ev strings.Builder
	fmt.Fprintf(&ev, "Probe `%s` (%s) keeps failing.\n\n- failing step: `%s`\n- classified as: %s — %s\n- error: %s\n\nSteps of the last run:\n", hp.GetName(), step, step, v.Category, v.Reason, errMsg)
	for _, x := range steps {
		m, _ := x.(map[string]any)
		fmt.Fprintf(&ev, "- %v ok=%v %vs %v\n", m["name"], m["ok"], m["seconds"], m["error"])
	}
	fp := &unstructured.Unstructured{}
	fp.SetGroupVersionKind(FixGVK)
	fp.SetNamespace(hp.GetNamespace())
	fp.SetName(name)
	fp.SetLabels(map[string]string{probeLabel: hp.GetName()})
	spec := map[string]any{"incident": incName, "probe": hp.GetName(), "evidence": ev.String(), "title": fmt.Sprintf("%s fails at %s", hp.GetName(), step)}
	for _, k := range []string{"repo", "agent", "verify", "secrets", "dryRun", "maxAttempts"} {
		if v, ok := af[k]; ok {
			spec[k] = v
		}
	}
	if _, ok := spec["dryRun"]; !ok {
		spec["dryRun"] = true // 默认只验证、不开 PR
	}
	fp.Object["spec"] = spec
	if err := r.Create(ctx, fp); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	r.Recorder.Eventf(hp, corev1.EventTypeNormal, "FixRequested", "created %s for incident %s", name, incName)
	return nil
}
