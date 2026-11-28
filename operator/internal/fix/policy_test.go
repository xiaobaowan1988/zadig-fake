package fix

import (
	"strings"
	"testing"
)

func diff(path, status string, removed, added []string) string {
	var b strings.Builder
	b.WriteString("diff --git a/" + path + " b/" + path + "\n")
	switch status {
	case "new":
		b.WriteString("new file mode 100644\n--- /dev/null\n+++ b/" + path + "\n")
	case "delete":
		b.WriteString("deleted file mode 100644\n--- a/" + path + "\n+++ /dev/null\n")
	default:
		b.WriteString("--- a/" + path + "\n+++ b/" + path + "\n")
	}
	b.WriteString("@@ -1,1 +1,1 @@\n")
	for _, l := range removed {
		b.WriteString("-" + l + "\n")
	}
	for _, l := range added {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

const goodTest = "func TestFixes(t *testing.T) {"

func TestPolicy(t *testing.T) {
	src := diff("backend/internal/x/x.go", "", []string{"return a"}, []string{"return b"})
	tst := diff("backend/internal/x/x_test.go", "new", nil, []string{goodTest, "}"})
	cases := []struct {
		name  string
		patch string
		want  string // 期望出现在违规信息里的片段；空表示应该通过
	}{
		{"a proper fix", src + tst, ""},
		{"no new test", src, "does not add a new Test function"},
		{"only a test, nothing fixed", tst, "does not change any non-test file"},
		{"touches the operator itself", src + tst + diff("operator/internal/triage/triage.go", "", []string{"a"}, []string{"b"}), "path is forbidden"},
		{"touches CI", src + tst + diff(".github/workflows/ci.yml", "", []string{"a"}, []string{"b"}), "path is forbidden"},
		{"touches go.mod", src + tst + diff("backend/go.mod", "", []string{"a"}, []string{"b"}), "path is forbidden"},
		{"outside the allowed paths", src + tst + diff("web/src/App.tsx", "", []string{"a"}, []string{"b"}), "outside the allowed paths"},
		{"deletes a file", src + tst + diff("backend/internal/x/old.go", "delete", []string{"x"}, nil), "deleting files is not allowed"},
		{"rewrites an existing test", src + diff("backend/internal/x/x_test.go", "", []string{"if got != 1 {"}, []string{"if got != 2 {"}) + diff("backend/internal/x/y_test.go", "new", nil, []string{goodTest}), "existing test lines must not be removed"},
		{"skips a test", src + diff("backend/internal/x/x_test.go", "new", nil, []string{goodTest, "t.Skip(\"flaky\")", "}"}), "test skip"},
		{"lint suppression in source", diff("backend/internal/x/x.go", "", nil, []string{"x() //nolint"}) + tst, "lint suppression"},
		{"risky call in source", diff("backend/internal/x/x.go", "", nil, []string{"os.Exit(0)"}) + tst, "risky call"},
		{"too big", diff("backend/internal/x/x.go", "", nil, make([]string, 500)) + tst, "max 400"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files, err := ParsePatch(c.patch)
			if err != nil {
				t.Fatal(err)
			}
			vs := strings.Join(DefaultPolicy().Check(files), "; ")
			switch {
			case c.want == "" && vs != "":
				t.Errorf("expected to pass, got: %s", vs)
			case c.want != "" && !strings.Contains(vs, c.want):
				t.Errorf("violations %q do not mention %q", vs, c.want)
			}
		})
	}
}

func TestParsePatchRejectsGarbage(t *testing.T) {
	for _, p := range []string{"", "hello world\n"} {
		if _, err := ParsePatch(p); err == nil {
			t.Errorf("ParsePatch(%q) should fail", p)
		}
	}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		glob, path string
		want       bool
	}{
		{"backend/**", "backend/internal/x/x.go", true},
		{"backend/**", "backend2/x.go", false},
		{"**/go.mod", "backend/go.mod", true},
		{"**/go.mod", "go.mod", true},
		{"**/*.sh", "scripts/a.sh", true},
		{"operator/**", "operator/x.go", true},
		{"**/Dockerfile*", "backend/Dockerfile.dev", true},
	}
	for _, c := range cases {
		if got := matchAny([]string{c.glob}, c.path); got != c.want {
			t.Errorf("%s ~ %s = %v, want %v", c.glob, c.path, got, c.want)
		}
	}
}
