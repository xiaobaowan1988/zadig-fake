# zadig-operator（第 1 步：探针 + Incident）

盯着 zadig-lite 的 K8s operator。**这一步只发现问题、归因、记录，不修复，也不改代码。**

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

## 已验证（真实集群 + zadig-lite）
- 健康时：合成事务 7 步全过（建环境→running→扩容→删环境→命名空间清掉→记录清掉），一致性检查通过。
- 造一个残留命名空间 → 一致性 Incident（`consistency`），删掉后自动 Resolved。
- 停掉 zadig-lite → Incident `environment`（health 步骤），恢复后自动 Resolved。
- 探针配了不存在的仓库 ID → 失败并产生 Incident；**这次被错判成 `code`**，之后加了 `probe-config` 类别，用单元测试覆盖（`go test ./...`），没有再跑一遍真实集群。

## 已知限制
- 合成事务建环境、删命名空间要一分钟左右；探针周期别设得比它短太多。
- 合成事务执行到一半时 zadig-lite 或 operator 挂了，会留下 `probe-*` 环境；一致性检查会把它报成残留，但目前不会自动清理。
- 归因是规则（正则 + 状态码），不是理解代码；"工作流 job 失败"这类无法判断，会归为 unknown。
- operator 自己的可用性：开了选主，可以多副本；探针状态都在 CR 里，重启不丢。

## 后面几步（还没做）
2. 运维类自动修复：幂等、有次数和冷却限制（清残留、重试卡住的任务）。
3. Agent 针对 `code` 类 Incident：先写出能复现的失败测试，再改，跑回归，**只提 PR**。
4. 灰度发布和自动回滚；低风险类别才考虑自动合并。
