package fix

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const buggy = `package x

// Double 应该返回两倍，但有个 bug。
func Double(n int) int { return n + n + 1 }

func Name(s string) string { return "n:" + s }
`

const existingTest = `package x

import "testing"

func TestName(t *testing.T) {
	if Name("a") != "n:a" {
		t.Fatal("name")
	}
}
`

// fixture 建一个 git 仓库：基线版本有 bug，返回 (仓库目录, 基线 commit)。
func fixture(t *testing.T) (string, string) {
	repo := t.TempDir()
	sh(t, repo, "git", "init", "-q")
	write(t, repo, "backend/go.mod", "module example.com/m\n\ngo 1.21\n")
	write(t, repo, "backend/internal/x/x.go", buggy)
	write(t, repo, "backend/internal/x/x_test.go", existingTest)
	sh(t, repo, "git", "add", "-A")
	sh(t, repo, "git", "commit", "-qm", "base")
	return repo, sh(t, repo, "git", "rev-parse", "HEAD")
}

// patchFrom 在一个临时克隆里按 mutate 改文件，返回 git diff 补丁（模拟 Agent 的输出）。
func patchFrom(t *testing.T, repo string, mutate func(root string)) string {
	work := filepath.Join(t.TempDir(), "w")
	sh(t, "", "git", "clone", "-q", repo, work)
	mutate(work)
	sh(t, work, "git", "add", "-A")
	return sh(t, work, "git", "diff", "--cached") + "\n"
}

func verify(t *testing.T, repo, base, patch string) *Report {
	t.Helper()
	return Verify(context.Background(), VerifyInput{RepoDir: repo, BaseCommit: base, Patch: patch, Workdir: "backend", StepTimeout: 2 * time.Minute, Policy: DefaultPolicy()})
}

const reproTest = `package x

import "testing"

func TestDoubleIsTwice(t *testing.T) {
	if got := Double(3); got != 6 {
		t.Fatalf("Double(3) = %d, want 6", got)
	}
}
`

func TestVerify(t *testing.T) {
	repo, base := fixture(t)
	fixSrc := strings.Replace(buggy, "n + n + 1", "n + n", 1)

	t.Run("a correct fix with a reproducing test passes every step", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", fixSrc)
			write(t, r, "backend/internal/x/double_test.go", reproTest)
		})
		rep := verify(t, repo, base, p)
		if !rep.OK {
			t.Fatalf("expected OK, got %s\n%+v", rep.Reason, rep.Steps)
		}
		if len(rep.NewTests) != 1 || rep.NewTests[0] != "TestDoubleIsTwice" {
			t.Errorf("new tests = %v", rep.NewTests)
		}
	})

	t.Run("a test that passes without the fix does not reproduce anything", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", fixSrc)
			write(t, r, "backend/internal/x/double_test.go", strings.Replace(reproTest, "got != 6", "got < 0", 1))
		})
		rep := verify(t, repo, base, p)
		if rep.OK || !strings.Contains(rep.Reason, "do not reproduce") {
			t.Fatalf("should be rejected as not reproducing: ok=%v reason=%s", rep.OK, rep.Reason)
		}
	})

	t.Run("a test that does not compile is not a reproduction", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", fixSrc)
			write(t, r, "backend/internal/x/double_test.go", strings.Replace(reproTest, "Double(3)", "Triple(3)", 1))
		})
		rep := verify(t, repo, base, p)
		if rep.OK || !strings.Contains(rep.Reason, "not because an assertion") {
			t.Fatalf("should be rejected: ok=%v reason=%s", rep.OK, rep.Reason)
		}
	})

	t.Run("a fix that does not fix the problem is rejected", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", strings.Replace(buggy, "n + n + 1", "n + n + 2", 1))
			write(t, r, "backend/internal/x/double_test.go", reproTest)
		})
		rep := verify(t, repo, base, p)
		if rep.OK || !strings.Contains(rep.Reason, "new-tests-pass-with-the-fix") {
			t.Fatalf("should fail at the new-tests step: ok=%v reason=%s", rep.OK, rep.Reason)
		}
	})

	t.Run("a fix that breaks an existing test is caught by the regression run", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", strings.Replace(fixSrc, `"n:"`, `"name:"`, 1))
			write(t, r, "backend/internal/x/double_test.go", reproTest)
		})
		rep := verify(t, repo, base, p)
		if rep.OK || !strings.Contains(rep.Reason, "regression") {
			t.Fatalf("should fail at regression: ok=%v reason=%s", rep.OK, rep.Reason)
		}
	})

	t.Run("editing the existing test to make it pass is blocked by the policy", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", strings.Replace(fixSrc, `"n:"`, `"name:"`, 1))
			write(t, r, "backend/internal/x/x_test.go", strings.Replace(existingTest, `"n:a"`, `"name:a"`, 1)+"\n"+strings.SplitN(reproTest, "\n\n", 3)[2])
		})
		rep := verify(t, repo, base, p)
		if rep.OK || !strings.Contains(rep.Reason, "existing test lines must not be removed") {
			t.Fatalf("should be rejected by the policy: ok=%v reason=%s", rep.OK, rep.Reason)
		}
	})

	t.Run("a patch that touches the operator is blocked before anything runs", func(t *testing.T) {
		p := patchFrom(t, repo, func(r string) {
			write(t, r, "backend/internal/x/x.go", fixSrc)
			write(t, r, "backend/internal/x/double_test.go", reproTest)
			write(t, r, "operator/internal/triage/triage.go", "package triage\n")
		})
		rep := verify(t, repo, base, p)
		if rep.OK || len(rep.Steps) != 1 || rep.Steps[0].Name != "policy" {
			t.Fatalf("should stop at the policy step: %+v", rep.Steps)
		}
	})
}
