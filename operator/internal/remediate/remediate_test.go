package remediate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/probe"
	"github.com/xiaobaowan1988/zadig-fake/operator/internal/zlite"
)

type fakeLite struct {
	mu    sync.Mutex
	calls []string
	// 环境记录是否存在：不存在时 DELETE 返回 400（和 zadig-lite 一致）
	hasRecord bool
}

func (f *fakeLite) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/openapi/environments/") && !f.hasRecord {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"description":"environment not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"message":"success"}`))
	}))
}

func ns(name string, age time.Duration) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: metav1.NewTime(time.Now().Add(-age))}}
}

func policy(mod func(*Policy)) Policy {
	p := Policy{Enabled: true, DryRun: false, Actions: map[string]bool{CleanupProbeResidue: true, CancelStuckTasks: true}, MinAge: time.Minute}
	if mod != nil {
		mod(&p)
	}
	return p
}

func TestCleanup(t *testing.T) {
	old := 10 * time.Minute
	cases := []struct {
		name       string
		target     string
		age        time.Duration
		hasRecord  bool
		mod        func(*Policy)
		wantResult string
		wantCalls  int  // 对 zadig-lite 的调用数
		wantGone   bool // 命名空间最后是否被删掉
	}{
		{"refuses a name that is not a probe namespace", "kube-system", old, true, nil, "skipped", 0, false},
		{"refuses a lookalike", "probe-abc", old, true, nil, "skipped", 0, false},
		{"dry run changes nothing", "probe-100", old, true, func(p *Policy) { p.DryRun = true }, "dry-run", 0, false},
		{"too young is left alone", "probe-100", 10 * time.Second, true, nil, "skipped", 0, false},
		{"deletes through the API when a record exists", "probe-100", old, true, nil, "done", 1, false},
		{"orphan namespace not allowed by default", "probe-100", old, false, nil, "skipped", 1, false},
		{"orphan namespace deleted when allowed", "probe-100", old, false, func(p *Policy) { p.AllowOrphanNamespaceDelete = true }, "done", 1, true},
		{"action disabled in the policy", "probe-100", old, true, func(p *Policy) { p.Actions = map[string]bool{} }, "skipped", 0, false},
		{"policy disabled", "probe-100", old, true, func(p *Policy) { p.Enabled = false }, "skipped", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fl := &fakeLite{hasRecord: c.hasRecord}
			srv := fl.server()
			defer srv.Close()
			kc := fake.NewSimpleClientset(ns(c.target, c.age))
			outs := Run(context.Background(), policy(c.mod), zlite.New(srv.URL, "t"), kc, []probe.Finding{{Kind: "leftover-namespace", Project: "demo", Target: c.target}})
			if len(outs) != 1 || outs[0].Result != c.wantResult {
				t.Fatalf("outcome = %+v, want one %q", outs, c.wantResult)
			}
			if len(fl.calls) != c.wantCalls {
				t.Errorf("zadig-lite calls = %v, want %d", fl.calls, c.wantCalls)
			}
			_, err := kc.CoreV1().Namespaces().Get(context.Background(), c.target, metav1.GetOptions{})
			if gone := err != nil; gone != c.wantGone {
				t.Errorf("namespace gone = %v, want %v", gone, c.wantGone)
			}
		})
	}
}

func TestStuckTask(t *testing.T) {
	f := probe.Finding{Kind: "stuck-task", Project: "demo", Workflow: "build-flow", TaskID: 7, Target: "build-flow#7"}
	fl := &fakeLite{}
	srv := fl.server()
	defer srv.Close()
	zl := zlite.New(srv.URL, "t")
	kc := fake.NewSimpleClientset()

	if o := Run(context.Background(), policy(func(p *Policy) { p.DryRun = true }), zl, kc, []probe.Finding{f}); o[0].Result != "dry-run" || len(fl.calls) != 0 {
		t.Errorf("dry run: %+v calls=%v", o, fl.calls)
	}
	if o := Run(context.Background(), policy(func(p *Policy) { p.Actions = map[string]bool{} }), zl, kc, []probe.Finding{f}); o[0].Result != "skipped" || len(fl.calls) != 0 {
		t.Errorf("disabled: %+v calls=%v", o, fl.calls)
	}
	if o := Run(context.Background(), policy(nil), zl, kc, []probe.Finding{f}); o[0].Result != "done" || len(fl.calls) != 1 || fl.calls[0] != "DELETE /openapi/workflows/custom/task" {
		t.Errorf("real run: %+v calls=%v", o, fl.calls)
	}
}

func TestUnknownKindHasNoRemediation(t *testing.T) {
	fl := &fakeLite{}
	srv := fl.server()
	defer srv.Close()
	o := Run(context.Background(), policy(nil), zlite.New(srv.URL, "t"), fake.NewSimpleClientset(), []probe.Finding{{Kind: "env-namespace-missing", Target: "x"}})
	if len(o) != 1 || o[0].Result != "skipped" || len(fl.calls) != 0 {
		t.Errorf("got %+v calls=%v", o, fl.calls)
	}
}
