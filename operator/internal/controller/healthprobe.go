// Package controller 实现 HealthProbe 的调和：按周期跑探针，更新状态，连续失败时创建 Incident，恢复后关闭。
package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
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
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/triage"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

const Group = "ops.zadig-lite.io"

var (
	ProbeGVK    = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: "HealthProbe"}
	IncidentGVK = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: "Incident"}
)

const (
	PhaseDetected = "Detected"
	PhaseTriaged  = "Triaged"
	PhaseResolved = "Resolved"
	probeLabel    = Group + "/probe"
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
	return r.record(ctx, hp, res, nil, nil, interval)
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
func (r *HealthProbeReconciler) record(ctx context.Context, hp *unstructured.Unstructured, res *probe.Result, _ any, configErr error, interval time.Duration) (ctrl.Result, error) {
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
		if err := r.raiseIncident(ctx, hp, step, lastErr, v, steps, failures); err != nil {
			return ctrl.Result{}, err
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

func (r *HealthProbeReconciler) raiseIncident(ctx context.Context, hp *unstructured.Unstructured, step, errMsg string, v triage.Verdict, steps []any, failures int64) error {
	now := time.Now().UTC().Format(time.RFC3339)
	inc, err := r.openIncident(ctx, hp)
	if err != nil {
		return err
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
			return err
		}
		status["firstSeen"] = now
		r.Recorder.Eventf(hp, corev1.EventTypeWarning, "IncidentDetected", "%s: %s (%s)", v.Category, v.Reason, errMsg)
	} else {
		if fs, ok, _ := unstructured.NestedString(inc.Object, "status", "firstSeen"); ok {
			status["firstSeen"] = fs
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
		return err
	}
	// 记到探针状态里，方便 kubectl get 直接看到
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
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
