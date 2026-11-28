#!/bin/bash
# 造 Agent 修复链路的端到端测试环境（全在本机，不碰真实仓库）：
#   - 一个"远端"裸仓库，里面是带 bug 的 Go 模块（backend/internal/x.Double 多加了 1）
#   - 假的 GitHub API（记录 PR 请求）和假的 zadig-lite（创建环境返回 500）
#   - 三个"Agent"：好的（先写失败测试再修）、坏的（改了 operator/ 目录）、第一次坏第二次好的（看到被拒绝的反馈才改对）
set -e
E=/tmp/e2e; rm -rf $E; mkdir -p $E/seed/backend/internal/x $E/bin
cd $E/seed
cat > backend/go.mod <<'M'
module example.com/m

go 1.21
M
cat > backend/internal/x/x.go <<'M'
package x

// Double 应该返回两倍，但有个 bug：多加了 1。
func Double(n int) int { return n + n + 1 }

func Name(s string) string { return "n:" + s }
M
cat > backend/internal/x/x_test.go <<'M'
package x

import "testing"

func TestName(t *testing.T) {
	if Name("a") != "n:a" {
		t.Fatal("name")
	}
}
M
git init -q -b main . && git add -A && git -c user.name=t -c user.email=t@t commit -qm "base (with a bug)"
git clone -q --bare . $E/remote.git
# 好补丁：新增能复现的测试 + 最小修复（用 git 生成，和 Agent 的输出格式一致）
git checkout -q -b good
sed -i 's/n + n + 1/n + n/' backend/internal/x/x.go
cat > backend/internal/x/double_test.go <<'M'
package x

import "testing"

func TestDoubleIsTwice(t *testing.T) {
	if got := Double(3); got != 6 {
		t.Fatalf("Double(3) = %d, want 6", got)
	}
}
M
git add -A && git diff --cached > $E/good.patch
git reset -q --hard && git checkout -q main
# 坏补丁：顺手改了 operator 自己的代码（策略必须拦住）
mkdir -p operator/internal/triage && echo "package triage" > operator/internal/triage/triage.go
sed -i 's/n + n + 1/n + n/' backend/internal/x/x.go
cp $E/seed/../seed/backend/internal/x/x.go /dev/null
git add -A && git diff --cached > $E/bad.patch
git reset -q --hard
# 三种 Agent
cat > $E/agent-good.sh <<'S'
#!/bin/sh
git apply "$E_PATCH_DIR/good.patch"
echo "applied the good patch"
S
cat > $E/agent-bad.sh <<'S'
#!/bin/sh
git apply "$E_PATCH_DIR/bad.patch"
echo "applied the bad patch"
S
cat > $E/agent-learns.sh <<'S'
#!/bin/sh
# 第一次交坏补丁；看到 prompt 里有"被拒绝"的反馈后才交好补丁
if grep -q "previous attempt was rejected" "$FIX_PROMPT_FILE"; then git apply "$E_PATCH_DIR/good.patch"; echo "learned from the feedback"; else git apply "$E_PATCH_DIR/bad.patch"; echo "first try (bad)"; fi
S
chmod +x $E/agent-*.sh
echo "fixture ready: $(git -C $E/remote.git rev-parse main)"
