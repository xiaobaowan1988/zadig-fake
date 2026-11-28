// Package fix 是"Agent 出补丁"这条链路里**不依赖 Agent 的那一半**：补丁策略和验证。
// Agent 的输出一律当作不可信输入：补丁必须通过策略检查，并且用独立的环境验证过
// （没有修复时测试会失败、有修复时通过、原有测试全部通过），才有资格变成 PR。
package fix

import (
	"fmt"
	"regexp"
	"strings"
)

// FileChange 是补丁里一个文件的变化。
type FileChange struct {
	Path         string
	IsNew        bool
	IsDelete     bool
	IsBinary     bool
	IsRename     bool
	AddedLines   []string
	RemovedLines []string
	Block        string // 这个文件在补丁里的原文
}

func (f FileChange) IsTest() bool { return strings.HasSuffix(f.Path, "_test.go") }
func (f FileChange) Changed() int { return len(f.AddedLines) + len(f.RemovedLines) }

// ParsePatch 解析 `git diff` 格式的补丁。
func ParsePatch(patch string) ([]FileChange, error) {
	var files []FileChange
	var cur *FileChange
	var block strings.Builder
	flush := func() {
		if cur != nil {
			cur.Block = block.String()
			files = append(files, *cur)
		}
		block.Reset()
	}
	for _, line := range strings.SplitAfter(patch, "\n") {
		trim := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trim, "diff --git ") {
			flush()
			fields := strings.Fields(trim)
			if len(fields) < 4 {
				return nil, fmt.Errorf("malformed diff header: %q", trim)
			}
			cur = &FileChange{Path: strings.TrimPrefix(fields[3], "b/")}
		}
		if cur == nil {
			if strings.TrimSpace(trim) == "" {
				continue
			}
			return nil, fmt.Errorf("patch does not start with a git diff header")
		}
		block.WriteString(line)
		switch {
		case strings.HasPrefix(trim, "new file mode"):
			cur.IsNew = true
		case strings.HasPrefix(trim, "deleted file mode"):
			cur.IsDelete = true
		case strings.HasPrefix(trim, "rename from"), strings.HasPrefix(trim, "rename to"), strings.HasPrefix(trim, "copy "):
			cur.IsRename = true
		case strings.HasPrefix(trim, "GIT binary patch"), strings.HasPrefix(trim, "Binary files"):
			cur.IsBinary = true
		case strings.HasPrefix(trim, "+++"), strings.HasPrefix(trim, "---"):
		case strings.HasPrefix(trim, "+"):
			cur.AddedLines = append(cur.AddedLines, trim[1:])
		case strings.HasPrefix(trim, "-"):
			cur.RemovedLines = append(cur.RemovedLines, trim[1:])
		}
	}
	flush()
	if len(files) == 0 {
		return nil, fmt.Errorf("the patch is empty")
	}
	return files, nil
}

// SplitPatch 把补丁分成"测试文件部分"和"其余部分"，验证时要分别应用。
func SplitPatch(files []FileChange) (tests, rest string) {
	var t, r strings.Builder
	for _, f := range files {
		if f.IsTest() {
			t.WriteString(f.Block)
		} else {
			r.WriteString(f.Block)
		}
	}
	return t.String(), r.String()
}

// Policy 限制补丁能改什么。默认值是保守的。
type Policy struct {
	AllowedPaths    []string // glob，支持 **
	ForbiddenPaths  []string
	MaxChangedLines int
	MaxFiles        int
}

func DefaultPolicy() Policy {
	return Policy{
		AllowedPaths: []string{"backend/**"},
		// operator 自己、部署清单、CI、依赖清单：Agent 不能改（不能让它改自己的护栏，也不能悄悄引入依赖）
		ForbiddenPaths:  []string{"operator/**", "deploy/**", ".github/**", "**/go.mod", "**/go.sum", "**/Dockerfile*", "**/*.sh"},
		MaxChangedLines: 400,
		MaxFiles:        12,
	}
}

var (
	skipPattern     = regexp.MustCompile(`\bt\.(Skip|SkipNow|Skipf)\b|//go:build\s+ignore|//\s*nolint`)
	newTestFunc     = regexp.MustCompile(`^func\s+(Test\w+)\s*\(`)
	suspiciousAdded = regexp.MustCompile(`os\.Exit\(|exec\.Command\(|os\.RemoveAll\(|net/http/pprof|syscall\.`)
)

// Check 返回所有违反策略的地方；空表示通过。
func (p Policy) Check(files []FileChange) []string {
	var v []string
	if p.MaxFiles > 0 && len(files) > p.MaxFiles {
		v = append(v, fmt.Sprintf("touches %d files (max %d)", len(files), p.MaxFiles))
	}
	total, hasNewTest, hasSource := 0, false, false
	for _, f := range files {
		total += f.Changed()
		switch {
		case matchAny(p.ForbiddenPaths, f.Path):
			v = append(v, fmt.Sprintf("%s: path is forbidden", f.Path))
		case !matchAny(p.AllowedPaths, f.Path):
			v = append(v, fmt.Sprintf("%s: outside the allowed paths %v", f.Path, p.AllowedPaths))
		}
		if f.IsBinary {
			v = append(v, fmt.Sprintf("%s: binary changes are not allowed", f.Path))
		}
		if f.IsDelete {
			v = append(v, fmt.Sprintf("%s: deleting files is not allowed", f.Path))
		}
		if f.IsRename {
			v = append(v, fmt.Sprintf("%s: renames are not allowed", f.Path))
		}
		if f.IsTest() {
			// 测试文件只能新增内容：不能删改已有的断言，否则"让测试通过"就太容易了
			if len(f.RemovedLines) > 0 && !f.IsNew {
				v = append(v, fmt.Sprintf("%s: existing test lines must not be removed or rewritten (%d lines removed)", f.Path, len(f.RemovedLines)))
			}
			for _, l := range f.AddedLines {
				if skipPattern.MatchString(l) {
					v = append(v, fmt.Sprintf("%s: adds a test skip / lint suppression: %s", f.Path, strings.TrimSpace(l)))
				}
				if m := newTestFunc.FindStringSubmatch(l); m != nil {
					hasNewTest = true
				}
			}
		} else {
			hasSource = true
			for _, l := range f.AddedLines {
				if suspiciousAdded.MatchString(l) {
					v = append(v, fmt.Sprintf("%s: adds a risky call: %s", f.Path, strings.TrimSpace(l)))
				}
				if skipPattern.MatchString(l) {
					v = append(v, fmt.Sprintf("%s: adds a lint suppression / skip: %s", f.Path, strings.TrimSpace(l)))
				}
			}
		}
	}
	if p.MaxChangedLines > 0 && total > p.MaxChangedLines {
		v = append(v, fmt.Sprintf("changes %d lines (max %d)", total, p.MaxChangedLines))
	}
	if !hasNewTest {
		v = append(v, "does not add a new Test function: a fix must come with a test that reproduces the problem")
	}
	if !hasSource {
		v = append(v, "does not change any non-test file: nothing was fixed")
	}
	return v
}

// NewTests 返回补丁新增的测试函数名。
func NewTests(files []FileChange) []string {
	var out []string
	for _, f := range files {
		if !f.IsTest() {
			continue
		}
		for _, l := range f.AddedLines {
			if m := newTestFunc.FindStringSubmatch(l); m != nil {
				out = append(out, m[1])
			}
		}
	}
	return out
}

// globToRegexp：** 匹配任意层目录，* 匹配一层内的任意字符。
func globToRegexp(g string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(g); i++ {
		switch {
		case strings.HasPrefix(g[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(g[i:], "**"):
			b.WriteString(".*")
			i++
		case g[i] == '*':
			b.WriteString("[^/]*")
		case g[i] == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(g[i])))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

func matchAny(globs []string, path string) bool {
	for _, g := range globs {
		if globToRegexp(g).MatchString(path) {
			return true
		}
	}
	return false
}
