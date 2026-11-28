# zadig-operator（探针 + Incident → 运维类自动修复 → Agent 修代码并提 PR）

盯着 zadig-lite 的 K8s operator。**发现问题、归因、记录；对其中的"一致性"类问题可以按护栏自动修复。`code` 类问题可以交给 Agent 出补丁，但**只会产出一个经过独立验证的 draft PR，永远不会合并或部署**。**

```
HealthProbe（定期执行）──失败 ≥ N 次──► Incident（Detected → Triaged）──探针恢复──► Resolved
```

## 两种探针
- **synthetic（合成事务）**：真的把核心流程跑一遍——在测试项目里建一个临时环境 `probe-<时间戳>`、等它 running、扩容到 2 副本、
  （可选）跑一次指定工作流并要求 passed，最后**无论成败都删掉环境**，并确认命名空间和环境记录都清掉了。
  这类探针发现的是"语义错误"，比看进程存活有用得多。
- **consistency（一致性检查）**：对比 zadig-lite 记录和集群实际状态——环境的命名空间是否存在 / 是否卡在 Terminating、
  任务是否卡在 running 太久、合成事务有没有残留命名空间。

## 归因（internal/triage）
保守：拿不准就是 `unknown`，**只有 `code` 类才可能触发后续的"补丁"流程**（第 3 步，还没做）。
| 类别 | 含义 | 例子 |
|---|---|---|
| environment | 依赖或基础设施问题，不动代码 | zadig-lite 连不上、镜像拉不到、依赖超时、环境一直起不来 |
| code | 对合法请求的行为不符合契约 | 合法请求返回 5xx / 4xx、响应结构变了 |
| consistency | 记录和集群状态不一致、有残留 | 命名空间丢了、残留的 probe- 命名空间 |
| probe-config | 探针自己配错了 | 引用的仓库 / 集群不存在 |
| unknown | 无法判断，交给人 | 工作流跑了但 job 失败 |
每个 Incident 带 `reason`、`suggestion`、失败的步骤和每一步的耗时 / 错误，方便人工判断或交给后续的修复流程。

## 用法
```bash
kubectl apply -f config/crd/                 # 两个 CRD
kubectl apply -f config/manager/manager.yaml # operator（先改镜像）
# 改 config/samples/probes.yaml 里的 token / 地址 / 集群 ID，然后
kubectl apply -f config/samples/probes.yaml
kubectl -n zadig-ops get healthprobes,incidents
```
- 防抖：`failureThreshold`（默认 2）次连续失败才创建 Incident；恢复后自动关闭，并发 Event。
- 建议给 operator 用**单独的测试项目**，合成事务会创建并删除环境。
- 本地调试：`go run ./cmd/operator`（用当前 kubeconfig），探针的 `target.url` 填本机能访问的地址。

## 自动修复（第 2 步）
在 `HealthProbe.spec.remediation` 里配置。**只对 `consistency` 类的发现生效**，code / environment / unknown 不碰。
| 动作 | 做什么 |
|---|---|
| `cleanupProbeResidue` | 清合成事务残留的 `probe-*` 环境：优先调 zadig-lite 的删除环境 API（连记录、Argo Application 一起清）；只剩孤立命名空间时，要 `allowOrphanNamespaceDelete: true` 才会直接删 |
| `cancelStuckTasks` | 取消运行超过 `stuckAfterSeconds` 的任务（走 zadig-lite 的取消接口） |
**护栏（都在代码里强制）**
- **默认 dryRun**：`enabled: true` 之后也只记录"本来会做什么"，要显式 `dryRun: false` 才动手
- 只动自己创建的东西：命名空间必须匹配 `^probe-\d+$`，执行前重新读一遍确认还在、没在删除、年龄够大（`minResidueAgeSeconds`）
- 冷却（`cooldownSeconds`）、每小时总数（`maxActionsPerHour`）、每个 Incident 最多 `maxAttemptsPerIncident` 次
- **升级给人**：尝试次数用完，或者动手之后问题还在、又没有更多可做的事并且超过 `escalateAfterSeconds`（给删除命名空间留时间），Incident 变成 `Escalated` 并发 Warning 事件
- 每个动作的结果写在 Incident 的 `status.remediations`（`done / dry-run / skipped / waiting / failed`）和 Event 里；修复后下一轮探针通过，Incident 自动 Resolved——**用探针验证修复是否有效，而不是相信动作返回了成功**
- 没有环境记录的孤立命名空间需要额外的删除命名空间权限，清单里默认注释掉了

## Agent 修代码（第 3 步）
```
Incident(code) ─► FixProposal ─► ① agent Job ─► ② verify Job ─► ③ publish Job ─► draft PR
                                   │ 补丁不可信        │ 不通过 → 带着原因让 Agent 重试（maxAttempts）
                                   └ 有 Anthropic key  └ 没有 Anthropic key        └ 只有这一步有写 token
                                                                                    重试用完 → Incident 变成 Escalated
```
**核心原则：Agent 的输出是不可信输入。** 它只产出一个补丁；是否合格由 operator 这边独立判断，Agent 不能自己宣布"修好了"。
1. **agent**（`fixer agent`）：克隆仓库到基线 commit，把证据和规则（先写失败测试、再最小修复、不碰测试和 CI……）交给 Claude Code 无头模式，收集 `git diff` 当补丁。
2. **verify**（`fixer verify`，单独的 Job，**没有 Anthropic key**）：
   - 补丁策略：只能改 `backend/**`；不能碰 `operator/**`（Agent 不能改自己的护栏）、`deploy/`、`.github/`、`go.mod/go.sum`、Dockerfile、脚本；不能删文件、不能二进制；**已有测试文件只能新增，不能改删已有行**；不能 `t.Skip`、`//nolint`；不能新增 `os.Exit`/`exec.Command` 等；必须新增至少一个 `Test` 函数且改了非测试代码；总改动 ≤400 行、≤12 个文件
   - **复现**：只应用测试部分，新增的测试必须因为**断言失败**而失败（编译不过不算复现）
   - **修复**：应用完整补丁，新测试必须通过
   - **回归**：`go vet ./...` 和 `go test ./...`（已有测试原样跑）全部通过
3. **publish**（`fixer publish`）：只推 `auto-fix/<incident>` 分支（代码里强制，不会碰目标分支），开 **draft** PR，带上 `auto-fix`、`needs-human-review` 标签，正文里是证据和每一步验证结果。**从不合并。**
- 默认 `dryRun: true`：跑 Agent 和验证，通过后停在 `Verified`，不开 PR。
- **沙箱**（`config/manager/sandbox.yaml`、`internal/runner/kube.go`）：独立命名空间，restricted Pod Security；Job 不挂 ServiceAccount token（拿不到集群凭据）、非 root、丢掉全部 capabilities、有超时、不自动重试；Agent / 只读 / 写入三个 Secret 分开，只注入到需要它的那一步；NetworkPolicy 只放行 DNS 和 443（不能访问集群内网和云元数据）。
- 每次失败的原因会原样反馈给 Agent 重试；多次失败后 Incident 变 `Escalated`，交给人。
- `fixer` 镜像见 `Dockerfile.fixer`（fixer + Go + git + Claude Code）。

## 已验证（真实集群 + zadig-lite）
- 健康时：合成事务 7 步全过（建环境→running→扩容→删环境→命名空间清掉→记录清掉），一致性检查通过。
- 造一个残留命名空间 → 一致性 Incident（`consistency`），删掉后自动 Resolved。
- 停掉 zadig-lite → Incident `environment`（health 步骤），恢复后自动 Resolved。
- 探针配了不存在的仓库 ID → 失败并产生 Incident；**这次被错判成 `code`**，之后加了 `probe-config` 类别，用单元测试覆盖（`go test ./...`），没有再跑一遍真实集群。

第 2 步（自动修复）：
- dry-run：造一个残留环境，Incident 里只记录"would delete"，什么都没动。
- 真修复：关掉 dryRun 后，通过 zadig-lite API 删掉残留环境，下一轮探针通过，Incident 自动 Resolved（顺带清掉了之前我手动 kill zadig-lite 留下的一个真实残留）。
- 卡住的命名空间（里面放一个带 finalizer 的 ConfigMap）：先 `done`，之后 `waiting`，超过 escalateAfter 后 **Escalated**；去掉 finalizer 后自动 Resolved。
- 卡住的任务：把 `stuckAfterSeconds` 调小，一个 `sleep 300` 的任务被取消，Pod 被清理，Incident Resolved。
- 测试中发现并修了一个误报：删命名空间要花时间，第一版把"正在 Terminating"算成"没有更多可做的事"，会在正常清理中途误报 Escalated；现在是 `waiting`，并有 `escalateAfterSeconds` 宽限。
- 护栏用单元测试覆盖（`go test ./...`）：名字不合规拒绝、dryRun 不动、太年轻不动、动作未启用不动、孤立命名空间默认不删等。

第 3 步（Agent 修代码）——**本机端到端 + 单元测试，没有接真实的 Claude、真实的 GitHub，也没有在集群里跑 Job**：
- `test/operator-e2e/run.sh`：用一个带真实 bug 的 Go 模块（本地裸仓库）、假的 GitHub API 和一个对"创建环境"返回 500 的假 zadig-lite，跑三种"Agent"（用脚本代替）：
  - 第一次交坏补丁（顺手改了 `operator/`）、第二次看到反馈后交好补丁 → 第一次被策略拒绝，第二次 **Verified**（dry-run，不开 PR）
  - 一次交好补丁、`dryRun: false` → 推 `auto-fix/<incident>` 分支，**draft PR** + 两个标签，`main` 没动，Incident 上记录了 PR 地址
  - 一直交坏补丁 → 两次都被拒绝 → **Failed**，Incident 变 **Escalated**
- 验证逻辑有单元测试（用真实的 git + `go test`）：正确的修复通过；测试在没修复时也通过（没复现）被拒；测试编译不过被拒；修复没修好被拒；修复破坏了已有测试被回归抓到；改已有测试让它通过被策略拒；碰 `operator/` 被拒。
- 沙箱 Job 的安全属性有单元测试（不挂 token、非 root、无特权、有超时、凭据只能是 secretKeyRef、verify 阶段没有 Anthropic key）。
- 测试中发现并修了一个 bug：`git diff` 的输出被去掉了结尾换行，`git apply` 报 corrupt patch。

## 已知限制
- 合成事务建环境、删命名空间要一分钟左右；探针周期别设得比它短太多。
- 合成事务执行到一半时 zadig-lite 或 operator 挂了，会留下 `probe-*` 环境；一致性检查会把它报成残留，但目前不会自动清理。
- **只支持 Go 项目**（验证用 `go test` / `go vet`）。
- 验证证明的是"新测试复现了问题、修复后通过、已有测试没坏"，**不证明根因判断正确**；Agent 可能写出一个只复现表象的测试，所以必须人审 PR。
- 基线版本最好填线上正在运行的 commit；留空时用分支的 HEAD，可能和线上版本不一致。
- local 模式（`--fixer-runner=local`）没有沙箱，只用于调试和测试。
- 归因是规则（正则 + 状态码），不是理解代码；"工作流 job 失败"这类无法判断，会归为 unknown。
- operator 自己的可用性：开了选主，可以多副本；探针状态都在 CR 里，重启不丢。

## 后面几步（还没做）
2. ✅ 运维类自动修复（本文件上面）。还没做：`environment` 类（比如依赖挂了）的修复，例如重启 zadig-lite——需要先决定能动哪些 Deployment。
3. ✅ Agent 针对 `code` 类 Incident 出补丁、独立验证、只提 draft PR（上面）。**还没验证：真实的 Claude 修出来的质量、集群里的 Job 沙箱、真实的 GitHub。**
4. 灰度发布和自动回滚；低风险类别才考虑自动合并。
