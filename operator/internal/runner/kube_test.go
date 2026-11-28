package runner

import (
	"context"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestSandboxJob(t *testing.T) {
	k := &Kube{KC: fake.NewSimpleClientset(), Namespace: "zadig-ops-sandbox", Image: "fixer:test"}
	agent := Spec{Name: "inc1-agent-1", Args: []string{"agent", "--evidence", "{{inputs}}/evidence.md"}, Inputs: map[string]string{"evidence.md": "x"}, Timeout: 600,
		SecretEnv: []SecretEnv{{Env: "ANTHROPIC_API_KEY", Secret: "anthropic", Key: "key"}, {Env: "GIT_READ_TOKEN", Secret: "git-read", Key: "token"}}}
	job, cm := k.BuildJob(agent)
	pod := job.Spec.Template.Spec
	c := pod.Containers[0]

	if pod.AutomountServiceAccountToken == nil || *pod.AutomountServiceAccountToken {
		t.Error("the sandbox pod must not mount a ServiceAccount token")
	}
	if pod.SecurityContext.RunAsNonRoot == nil || !*pod.SecurityContext.RunAsNonRoot {
		t.Error("must run as non-root")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("privilege escalation must be disabled")
	}
	if len(c.SecurityContext.Capabilities.Drop) != 1 || c.SecurityContext.Capabilities.Drop[0] != "ALL" {
		t.Error("must drop all capabilities")
	}
	if pod.HostNetwork || pod.HostPID {
		t.Error("must not use the host namespaces")
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != 600 {
		t.Error("the job needs an active deadline")
	}
	if *job.Spec.BackoffLimit != 0 {
		t.Error("the sandbox job must not be retried automatically")
	}
	if cm == nil || cm.Data["evidence.md"] != "x" {
		t.Error("inputs must go through a ConfigMap")
	}
	// 凭据只能是 secretKeyRef，不能把值写进 Job 里
	for _, e := range c.Env {
		if e.Value != "" && (e.Name == "ANTHROPIC_API_KEY" || e.Name == "GIT_READ_TOKEN") {
			t.Errorf("%s must come from a secretKeyRef, not a literal", e.Name)
		}
	}
	if len(c.Args) < 2 || c.Args[len(c.Args)-2] != "--work" || c.Args[2] != "/inputs/evidence.md" {
		t.Errorf("args = %v", c.Args)
	}

	// verify 阶段不给 Anthropic key：Agent 的凭据不会出现在跑它产出代码的 Job 里
	verify, _ := k.BuildJob(Spec{Name: "inc1-verify-1", Args: []string{"verify"}, SecretEnv: []SecretEnv{{Env: "GIT_READ_TOKEN", Secret: "git-read", Key: "token"}}})
	for _, e := range verify.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "ANTHROPIC_API_KEY" {
			t.Error("the verify job must not receive the Anthropic key")
		}
	}

	h, err := k.Start(context.Background(), agent)
	if err != nil || h != job.Name {
		t.Fatalf("Start = %q, %v", h, err)
	}
	if st, err := k.Poll(context.Background(), h); err != nil || st.Done {
		t.Errorf("a new job must not be done: %+v %v", st, err)
	}
}

func TestLastJSONLine(t *testing.T) {
	out := "cloning...\nwarning: something\n{\"ok\":true}\n"
	if got := LastJSONLine(out); got != `{"ok":true}` {
		t.Errorf("got %q", got)
	}
	if LastJSONLine("no json here\n") != "" {
		t.Error("expected empty")
	}
}
