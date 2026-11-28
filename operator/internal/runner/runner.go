// Package runner 运行 fixer 的一次执行（agent / verify / publish）。
// 两种实现：Local（子进程，用于本机调试和测试）和 Kube（沙箱命名空间里的 Job，生产用）。
package runner

import "context"

// SecretEnv 表示"把某个 Secret 的某个 key 作为环境变量交给容器"。
// Kube 实现用 secretKeyRef，operator 自己读不到值；Local 实现由 Resolve 读出来。
type SecretEnv struct{ Env, Secret, Key string }

// Spec 描述一次执行。Args 里的 {{inputs}} 会被替换成输入文件所在的目录。
type Spec struct {
	Name      string
	Args      []string
	Env       map[string]string
	SecretEnv []SecretEnv
	Inputs    map[string]string // 文件名 → 内容
	Timeout   int64             // 秒
}

type State struct {
	Done   bool
	Failed bool   // 进程 / Job 本身失败（不是 fixer 输出的 ok=false）
	Output string // fixer 最后一行 JSON
	Reason string
}

type Runner interface {
	Start(ctx context.Context, s Spec) (handle string, err error)
	Poll(ctx context.Context, handle string) (State, error)
	Cleanup(ctx context.Context, handle string)
}

// LastJSONLine 取输出里最后一行以 { 开头的内容（fixer 的约定）。
func LastJSONLine(out string) string {
	lines := splitLines(out)
	for i := len(lines) - 1; i >= 0; i-- {
		if l := trim(lines[i]); len(l) > 1 && l[0] == '{' {
			return l
		}
	}
	return ""
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func trim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	for len(s) > 0 && s[0] == ' ' {
		s = s[1:]
	}
	return s
}
