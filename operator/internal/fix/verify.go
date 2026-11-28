package fix

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// VerifyInput 是验证的输入。RepoDir 是一个本地 git 仓库（验证会用 worktree，不会改它）。
type VerifyInput struct {
	RepoDir     string
	BaseCommit  string
	Patch       string
	Workdir     string   // Go 模块所在的子目录，如 "backend"
	Env         []string // 额外环境变量，如 GOFLAGS=-mod=mod
	StepTimeout time.Duration
	Policy      Policy
}

type Step struct {
	Name    string  `json:"name"`
	OK      bool    `json:"ok"`
	Seconds float64 `json:"seconds"`
	Detail  string  `json:"detail,omitempty"`
}

type Report struct {
	OK       bool     `json:"ok"`
	Reason   string   `json:"reason,omitempty"`
	NewTests []string `json:"new_tests,omitempty"`
	Files    []string `json:"files,omitempty"`
	Changed  int      `json:"changed_lines"`
	Steps    []Step   `json:"steps"`
}

func (r *Report) step(name string, t0 time.Time, err error, detail string) bool {
	s := Step{Name: name, OK: err == nil, Seconds: float64(int(time.Since(t0).Seconds()*10)) / 10, Detail: clip(detail, 1500)}
	if err != nil && s.Detail == "" {
		s.Detail = err.Error()
	}
	r.Steps = append(r.Steps, s)
	if err != nil {
		// Reason 是人读的结论（err 的文字）；命令的原始输出放在 Detail 里
		msg := strings.TrimSpace(err.Error())
		var ee *exec.ExitError
		if errors.As(err, &ee) && detail != "" { // 命令失败：把输出的末尾带上，不然只有一句 "exit status 1"
			msg += "\n" + tail(strings.TrimSpace(detail), 500)
		}
		r.OK, r.Reason = false, fmt.Sprintf("%s: %s", name, clip(msg, 900))
	}
	return err == nil
}

// Verify 用独立的 worktree 验证补丁，依次：
//  1. 策略检查
//  2. 只应用测试部分：新增的测试必须**失败**（证明它真的复现了问题，而不是编译不过）
//  3. 应用完整补丁：新增的测试必须通过
//  4. 完整回归：原有的测试全部通过（测试文件只新增不改动，所以这里跑的就是原有测试 + 新测试）
func Verify(ctx context.Context, in VerifyInput) *Report {
	rep := &Report{OK: true}
	if in.StepTimeout == 0 {
		in.StepTimeout = 10 * time.Minute
	}
	t0 := time.Now()
	files, err := ParsePatch(in.Patch)
	if err == nil {
		for _, f := range files {
			rep.Files = append(rep.Files, f.Path)
			rep.Changed += f.Changed()
		}
		rep.NewTests = NewTests(files)
		if vs := in.Policy.Check(files); len(vs) > 0 {
			err = fmt.Errorf("%s", strings.Join(vs, "; "))
		}
	}
	if !rep.step("policy", t0, err, "") {
		return rep
	}
	testPart, _ := SplitPatch(files)

	tmp, err := os.MkdirTemp("", "fix-verify-*")
	if err != nil {
		rep.step("worktree", time.Now(), err, "")
		return rep
	}
	defer os.RemoveAll(tmp)
	setup := func(name string) (string, bool) {
		t := time.Now()
		dir := filepath.Join(tmp, name)
		if out, err := run(ctx, in.RepoDir, nil, in.StepTimeout, "git", "worktree", "add", "--detach", dir, in.BaseCommit); err != nil {
			return "", rep.step("checkout "+name, t, err, out)
		}
		return dir, true
	}
	defer func() { _, _ = run(context.Background(), in.RepoDir, nil, time.Minute, "git", "worktree", "prune") }()
	apply := func(dir, patch, label string) bool {
		t := time.Now()
		pf := filepath.Join(tmp, label+".patch")
		if err := os.WriteFile(pf, []byte(patch), 0o600); err != nil {
			return rep.step("apply "+label, t, err, "")
		}
		out, err := run(ctx, dir, nil, time.Minute, "git", "apply", "--whitespace=nowarn", pf)
		return rep.step("apply "+label, t, err, out)
	}
	mod := filepath.Join("", in.Workdir)
	pkgs := packagesOf(files, in.Workdir)
	runRe := "^(" + strings.Join(rep.NewTests, "|") + ")$"

	// 2) 只有测试：必须失败
	dir, ok := setup("repro")
	if !ok || !apply(dir, testPart, "tests-only") {
		return rep
	}
	t1 := time.Now()
	out, err := run(ctx, filepath.Join(dir, mod), in.Env, in.StepTimeout, "go", append([]string{"test", "-count=1", "-run", runRe}, pkgs...)...)
	switch {
	case err == nil:
		rep.step("reproduces-the-problem", t1, fmt.Errorf("the new tests PASS without the fix, so they do not reproduce the problem"), out)
		return rep
	case !regexp.MustCompile(`--- FAIL: (` + strings.Join(rep.NewTests, "|") + `)\b`).MatchString(out):
		rep.step("reproduces-the-problem", t1, fmt.Errorf("the tests failed, but not because an assertion in a new test failed (build error?)"), out)
		return rep
	}
	rep.step("reproduces-the-problem", t1, nil, "the new tests fail without the fix, as expected")

	// 3) 完整补丁：新测试必须通过
	dir, ok = setup("fixed")
	if !ok || !apply(dir, in.Patch, "full") {
		return rep
	}
	t2 := time.Now()
	out, err = run(ctx, filepath.Join(dir, mod), in.Env, in.StepTimeout, "go", append([]string{"test", "-count=1", "-run", runRe}, pkgs...)...)
	if !rep.step("new-tests-pass-with-the-fix", t2, err, out) {
		return rep
	}
	// 4) 回归
	t3 := time.Now()
	if out, err := run(ctx, filepath.Join(dir, mod), in.Env, in.StepTimeout, "go", "vet", "./..."); !rep.step("vet", t3, err, out) {
		return rep
	}
	t4 := time.Now()
	out, err = run(ctx, filepath.Join(dir, mod), in.Env, in.StepTimeout, "go", "test", "-count=1", "./...")
	rep.step("regression", t4, err, tail(out, 1500))
	return rep
}

// packagesOf 返回补丁里改了测试的那些包（相对模块根目录，形如 ./internal/x）。
func packagesOf(files []FileChange, workdir string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if !f.IsTest() {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(filepath.ToSlash(filepath.Dir(f.Path)), strings.Trim(workdir, "/")), "/")
		p := "./" + rel
		if rel == "" {
			p = "."
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func run(ctx context.Context, dir string, env []string, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("timed out after %s", timeout)
	}
	return buf.String(), err
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func tail(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}
