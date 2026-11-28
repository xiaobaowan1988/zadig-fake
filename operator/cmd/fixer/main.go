// fixer 是 Agent 修复链路里在沙箱 Job 里运行的小工具，三个子命令：
//
//	agent    克隆代码到基线版本，运行 Agent（默认 Claude Code 无头模式），把它改出来的内容收集成补丁
//	verify   在独立的 worktree 里验证补丁：策略 → 测试能复现 → 修复后通过 → 回归
//	publish  把已验证的补丁推到 auto-fix/* 分支并开一个 draft PR（永远不合并）
//
// 三个子命令的输出都是最后一行的 JSON，operator 从 Pod 日志里读。
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/xiaobaowan1988/zadig-fake/operator/internal/fix"
)

func main() {
	if len(os.Args) < 2 {
		die("usage: fixer agent|verify|publish [flags]")
	}
	switch os.Args[1] {
	case "agent":
		agent(os.Args[2:])
	case "verify":
		verify(os.Args[2:])
	case "publish":
		publish(os.Args[2:])
	default:
		die("unknown command " + os.Args[1])
	}
}

func die(msg string) { fmt.Fprintln(os.Stderr, msg); os.Exit(2) }

func emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func git(ctx context.Context, dir string, auth string, args ...string) (string, error) {
	full := []string{"-c", "user.name=zadig-operator", "-c", "user.email=zadig-operator@localhost"}
	if auth != "" {
		full = append(full, "-c", "http.extraHeader=Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+auth)))
	}
	cmd := exec.CommandContext(ctx, "git", append(full, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	err := cmd.Run()
	return strings.TrimSpace(b.String()), err
}

/* ------------------------------ agent ------------------------------ */

const promptTemplate = `You are fixing a bug that an automated health probe found in a running service.

## Evidence
%s

## Rules (these are enforced by an automatic check; a patch that breaks them is thrown away)
1. First write a NEW Go test that reproduces the problem and FAILS on the current code. Put it in a new *_test.go file next to the code under test.
   Do not modify, delete or skip any existing test. Do not use t.Skip.
2. Then make the smallest possible change to the non-test code so the new test passes.
3. Only touch files under backend/. Never touch go.mod, go.sum, Dockerfiles, scripts, CI files, deploy/ or operator/.
4. Do not delete or rename files. Do not add dependencies. Do not weaken validation or error handling to make a test pass.
5. Run the tests of the packages you changed, then 'go vet ./...' and 'go test ./...' in backend/, before you finish.
6. If you cannot reproduce the problem from the evidence, change nothing and say so. Do not guess.
%s
Work in the current directory. When you are done, stop; do not commit.
`

func agent(args []string) {
	fs := flag.NewFlagSet("agent", flag.ExitOnError)
	repo := fs.String("repo", "", "git 仓库地址")
	base := fs.String("base", "", "基线 commit（线上运行的版本）；为空则用 --base-branch 当前的 HEAD")
	baseBranch := fs.String("base-branch", "main", "没给 --base 时用的分支")
	work := fs.String("work", "/workspace", "工作目录")
	evidence := fs.String("evidence", "", "证据文件（Incident 的内容）")
	feedback := fs.String("feedback", "", "上一次尝试被拒绝的原因（可空）")
	cmdStr := fs.String("agent-cmd", "", "运行 Agent 的命令；默认 Claude Code 无头模式")
	timeout := fs.Duration("timeout", 20*time.Minute, "Agent 的最长运行时间")
	token := fs.String("repo-token-env", "GIT_READ_TOKEN", "存放只读 token 的环境变量名")
	fs.Parse(args)
	ctx := context.Background()

	dir := filepath.Join(*work, "repo")
	_ = os.RemoveAll(dir)
	if out, err := git(ctx, "", os.Getenv(*token), "clone", "--quiet", *repo, dir); err != nil {
		emit(map[string]any{"ok": false, "error": "clone: " + out})
		return
	}
	rev := *base
	if rev == "" {
		rev = "origin/" + *baseBranch
	}
	if out, err := git(ctx, dir, "", "checkout", "--quiet", "--detach", rev); err != nil {
		emit(map[string]any{"ok": false, "error": "checkout: " + out})
		return
	}
	baseSHA, _ := git(ctx, dir, "", "rev-parse", "HEAD")
	ev, _ := os.ReadFile(*evidence)
	fb := ""
	if *feedback != "" {
		if b, err := os.ReadFile(*feedback); err == nil && len(b) > 0 {
			fb = "\n## Your previous attempt was rejected\n" + string(b) + "\nFix that problem this time.\n"
		}
	}
	ctxDir := filepath.Join(*work, "context") // 放在仓库外面，不会混进补丁
	_ = os.MkdirAll(ctxDir, 0o755)
	promptFile := filepath.Join(ctxDir, "PROMPT.md")
	_ = os.WriteFile(promptFile, []byte(fmt.Sprintf(promptTemplate, string(ev), fb)), 0o600)

	agentCmd := *cmdStr
	if agentCmd == "" {
		agentCmd = `claude -p "$(cat "$FIX_PROMPT_FILE")" --permission-mode acceptEdits --max-turns 60 ` +
			`--allowedTools Read Edit Write Glob Grep "Bash(go test:*)" "Bash(go build:*)" "Bash(go vet:*)" "Bash(git diff:*)" "Bash(git status:*)"`
	}
	actx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	cmd := exec.CommandContext(actx, "sh", "-c", agentCmd)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "FIX_PROMPT_FILE="+promptFile, "FIX_REPO_DIR="+dir, "FIX_EVIDENCE_FILE="+*evidence)
	var logbuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.MultiWriter(&logbuf, os.Stderr), io.MultiWriter(&logbuf, os.Stderr)
	runErr := cmd.Run()

	// 收集补丁：新文件也要带上
	_, _ = git(ctx, dir, "", "add", "-N", ".")
	patch, _ := git(ctx, dir, "", "diff", "--binary")
	if patch != "" && !strings.HasSuffix(patch, "\n") {
		patch += "\n" // git() 会去掉末尾的换行，补丁没有结尾换行 git apply 会报 corrupt patch
	}
	res := map[string]any{"ok": runErr == nil && patch != "", "patch": patch, "base_sha": baseSHA, "log_tail": tailStr(logbuf.String(), 3000)}
	if runErr != nil {
		res["error"] = "agent: " + runErr.Error()
	} else if patch == "" {
		res["error"] = "the agent changed nothing"
	}
	emit(res)
}

/* ------------------------------ verify ------------------------------ */

func verify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	repo := fs.String("repo", "", "git 仓库地址或本地目录")
	base := fs.String("base", "", "基线 commit")
	patchFile := fs.String("patch", "", "补丁文件")
	workdir := fs.String("workdir", "backend", "Go 模块所在子目录")
	work := fs.String("work", os.TempDir(), "工作目录")
	policyJSON := fs.String("policy", "", "补丁策略（JSON），空则用默认")
	env := fs.String("env", "", "额外环境变量，逗号分隔 K=V")
	token := fs.String("repo-token-env", "GIT_READ_TOKEN", "存放只读 token 的环境变量名")
	fs.Parse(args)
	ctx := context.Background()

	patch, err := os.ReadFile(*patchFile)
	if err != nil {
		emit(&fix.Report{OK: false, Reason: "cannot read the patch: " + err.Error()})
		return
	}
	dir := *repo
	if _, statErr := os.Stat(filepath.Join(*repo, ".git")); statErr != nil { // 不是本地仓库：克隆
		dir = filepath.Join(*work, "verify-repo")
		_ = os.RemoveAll(dir)
		if out, err := git(ctx, "", os.Getenv(*token), "clone", "--quiet", *repo, dir); err != nil {
			emit(&fix.Report{OK: false, Reason: "clone: " + out})
			return
		}
	}
	pol := fix.DefaultPolicy()
	if *policyJSON != "" {
		if err := json.Unmarshal([]byte(*policyJSON), &pol); err != nil {
			emit(&fix.Report{OK: false, Reason: "bad policy: " + err.Error()})
			return
		}
	}
	var envs []string
	for _, kv := range strings.Split(*env, ",") {
		if strings.Contains(kv, "=") {
			envs = append(envs, kv)
		}
	}
	emit(fix.Verify(ctx, fix.VerifyInput{RepoDir: dir, BaseCommit: *base, Patch: string(patch), Workdir: *workdir, Env: envs, Policy: pol}))
}

/* ------------------------------ publish ------------------------------ */

func publish(args []string) {
	fs := flag.NewFlagSet("publish", flag.ExitOnError)
	repo := fs.String("repo", "", "git 仓库地址（可推送）")
	base := fs.String("base", "", "基线 commit")
	baseBranch := fs.String("base-branch", "main", "PR 的目标分支")
	branch := fs.String("branch", "", "要推送的分支，必须以 auto-fix/ 开头")
	patchFile := fs.String("patch", "", "已验证的补丁")
	title := fs.String("title", "", "PR 标题")
	bodyFile := fs.String("body", "", "PR 正文文件")
	apiBase := fs.String("api", "https://api.github.com", "GitHub API 地址")
	slug := fs.String("slug", "", "owner/name")
	work := fs.String("work", os.TempDir(), "工作目录")
	tokenEnv := fs.String("token-env", "GITHUB_TOKEN", "存放写入 token 的环境变量名")
	fs.Parse(args)
	ctx := context.Background()
	token := os.Getenv(*tokenEnv)

	// 护栏：只能推 auto-fix/* 分支，永远不碰目标分支；PR 只开 draft，不合并
	if !strings.HasPrefix(*branch, "auto-fix/") || *branch == *baseBranch {
		emit(map[string]any{"ok": false, "error": "refusing to push: the branch must start with auto-fix/"})
		return
	}
	dir := filepath.Join(*work, "publish-repo")
	_ = os.RemoveAll(dir)
	if out, err := git(ctx, "", token, "clone", "--quiet", *repo, dir); err != nil {
		emit(map[string]any{"ok": false, "error": "clone: " + out})
		return
	}
	for _, step := range [][]string{{"checkout", "--quiet", "-b", *branch, *base}, {"apply", "--whitespace=nowarn", *patchFile}, {"add", "-A"}} {
		if out, err := git(ctx, dir, "", step...); err != nil {
			emit(map[string]any{"ok": false, "error": strings.Join(step, " ") + ": " + out})
			return
		}
	}
	if out, err := git(ctx, dir, "", "commit", "--quiet", "-m", *title); err != nil {
		emit(map[string]any{"ok": false, "error": "commit: " + out})
		return
	}
	if out, err := git(ctx, dir, token, "push", "origin", "HEAD:refs/heads/"+*branch); err != nil {
		emit(map[string]any{"ok": false, "error": "push: " + out})
		return
	}
	body, _ := os.ReadFile(*bodyFile)
	var pr struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := ghPost(ctx, *apiBase+"/repos/"+*slug+"/pulls", token, map[string]any{"title": *title, "head": *branch, "base": *baseBranch, "body": string(body), "draft": true}, &pr); err != nil {
		emit(map[string]any{"ok": false, "error": "open the PR: " + err.Error(), "branch": *branch})
		return
	}
	_ = ghPost(ctx, fmt.Sprintf("%s/repos/%s/issues/%d/labels", *apiBase, *slug, pr.Number), token, map[string]any{"labels": []string{"auto-fix", "needs-human-review"}}, nil)
	emit(map[string]any{"ok": true, "pr_url": pr.HTMLURL, "number": pr.Number, "branch": *branch})
}

func ghPost(ctx context.Context, url, token string, body, out any) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func tailStr(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}
