package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Local 在本机起子进程。operator 重启后句柄会丢，控制器会把这次尝试当失败重来。
type Local struct {
	Bin     string
	Work    string
	Resolve func(ctx context.Context, s SecretEnv) (string, error) // 读 Secret 的值

	mu   sync.Mutex
	runs map[string]*localRun
	seq  int
}

type localRun struct {
	dir    string
	done   chan struct{}
	out    bytes.Buffer
	exit   error
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (l *Local) Start(ctx context.Context, s Spec) (string, error) {
	l.mu.Lock()
	if l.runs == nil {
		l.runs = map[string]*localRun{}
	}
	l.seq++
	handle := fmt.Sprintf("local-%s-%d", s.Name, l.seq)
	l.mu.Unlock()

	root := l.Work
	if root == "" {
		root = os.TempDir()
	}
	dir, err := os.MkdirTemp(root, "fixrun-*")
	if err != nil {
		return "", err
	}
	in := filepath.Join(dir, "inputs")
	if err := os.MkdirAll(in, 0o755); err != nil {
		return "", err
	}
	for name, content := range s.Inputs {
		if err := os.WriteFile(filepath.Join(in, filepath.Base(name)), []byte(content), 0o600); err != nil {
			return "", err
		}
	}
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = strings.ReplaceAll(a, "{{inputs}}", in)
	}
	env := os.Environ()
	for k, v := range s.Env {
		env = append(env, k+"="+v)
	}
	for _, se := range s.SecretEnv {
		if l.Resolve == nil {
			continue
		}
		v, err := l.Resolve(ctx, se)
		if err != nil {
			return "", fmt.Errorf("secret %s/%s: %w", se.Secret, se.Key, err)
		}
		env = append(env, se.Env+"="+v)
	}
	timeout := time.Duration(s.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	rctx, cancel := context.WithTimeout(context.Background(), timeout) // 不绑定到 Reconcile 的 ctx：它返回后就会取消
	r := &localRun{dir: dir, done: make(chan struct{}), cancel: cancel}
	cmd := exec.CommandContext(rctx, l.Bin, append(args, "--work", filepath.Join(dir, "work"))...)
	cmd.Env = env
	cmd.Stdout = &lockedWriter{r: r}
	cmd.Stderr = &lockedWriter{r: r}
	if err := cmd.Start(); err != nil {
		cancel()
		return "", err
	}
	go func() {
		err := cmd.Wait()
		r.mu.Lock()
		if rctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("timed out after %s", timeout)
		}
		r.exit = err
		r.mu.Unlock()
		cancel()
		close(r.done)
	}()
	l.mu.Lock()
	l.runs[handle] = r
	l.mu.Unlock()
	return handle, nil
}

type lockedWriter struct{ r *localRun }

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	return w.r.out.Write(p)
}

func (l *Local) Poll(_ context.Context, handle string) (State, error) {
	l.mu.Lock()
	r, ok := l.runs[handle]
	l.mu.Unlock()
	if !ok {
		return State{Done: true, Failed: true, Reason: "the run is unknown (the operator restarted?)"}, nil
	}
	select {
	case <-r.done:
	default:
		return State{}, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := State{Done: true, Output: LastJSONLine(r.out.String())}
	if r.exit != nil && st.Output == "" {
		st.Failed, st.Reason = true, r.exit.Error()
	}
	return st, nil
}

func (l *Local) Cleanup(_ context.Context, handle string) {
	l.mu.Lock()
	r := l.runs[handle]
	delete(l.runs, handle)
	l.mu.Unlock()
	if r != nil {
		r.cancel()
		_ = os.RemoveAll(r.dir)
	}
}
