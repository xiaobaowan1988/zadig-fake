# zadig-lite

用 Go 自己实现的"类 Zadig"后端，只覆盖**环境**和**工作流（流水线）**。接口路径、JSON 结构、错误格式都和真实 Zadig 一致
（OpenAPI `/openapi/...` + 前端用到的内部接口 `/api/aslan/...`），所以本仓库的 BFF 和前端不改就能接上。

## 运行
```bash
cd backend
export GOFLAGS=-mod=mod GOTOOLCHAIN=go1.25.9
ZLITE_TOKEN=xxx KUBECONFIG=/etc/kubernetes/admin.conf \
S3_ENDPOINT=minio:9000 S3_AK=... S3_SK=... S3_BUCKET=zlite go run ./cmd/zlite
# BFF：ZADIG_BASE_URL=http://127.0.0.1:25100 ZADIG_API_TOKEN=xxx ZADIG_DIRECT_ASLAN=true
```
环境变量：`ZLITE_ADDR`(:25100) `ZLITE_DB`(sqlite 文件) `ZLITE_TOKEN`(必填，Bearer / `?token=`) `KUBECONFIG`
`ZLITE_NAMESPACE`(任务 Job 所在命名空间) `S3_*`(缓存/日志存储，不配则用本地目录) `S3_PUBLIC_ENDPOINT`(Pod 访问对象存储的地址)
`BUILD_BASE_IMAGE`(含 `${BuildOS}`) `ZLITE_CLUSTER_NAME` `DEBUG_IMAGE`。

## 架构
- `httpx`：极简路由（`:param`）、Zadig 风格错误 JSON、鉴权
- `store`：SQLite 文档库（kind/id/project），任务、环境、服务、构建都存这里
- `kube`：client-go；环境资源用 Server-Side Apply 下发（带 `zlite.io/*` 标签）
- `blob`：minio-go；Pod 里只需要 curl，缓存通过预签名 URL 读写
- 引擎：任务按阶段串行/并行执行；构建/通用任务 = 集群里一个 K8s Job，部署任务 = 改镜像并等滚动更新；
  每个工作流有并发槽位，支持取消、超时、日志实时 SSE + 落盘，重启后恢复未结束的任务

## 已实现
环境：创建/删除(`isDelete`)/详情/变量/服务增删/YAML 导出/扩缩容/改镜像/Pod/重启/事件/ConfigMap·Secret·Ingress·PVC/睡眠唤醒(+定时)/调试容器/终端 WebSocket/Pod 日志/变更记录。
工作流：CRUD/视图/运行预设/运行(参数+各 job 输入)/任务详情·列表/取消/重试/备注/日志。
- job 类型：`zadig-build`、`zadig-deploy`（运行时指定镜像，或 `fromjob` 用上游构建产出的镜像）、`freestyle`、`notification`（企业微信/钉钉/飞书机器人/通用 webhook）
- 构建：脚本在集群里的 Job 跑；缓存走对象存储（预签名 URL，镜像里只要 curl）；`docker_build_step` 通过 Pod 里的 dind 边车构建并推送到所选镜像仓库
- 代码源：`/openapi/codehosts`（github/gitlab/gitee/gitea/通用 git，token 或用户名密码，通过环境变量注入，不进脚本）；仓库按 `codehost_name`+命名空间+仓库名解析，支持分支/Tag/Commit/PR（拉取 PR ref 并合并）
- 阶段：并行/串行、人工执行（`manual_exec`，`/manual-exec`）、原生审批（`/task/approve`，需要人数、超时、拒绝）
- 并发上限、取消、超时、重启后恢复

## 与真实 Zadig 的差异
- 镜像仓库对所有项目可见；没有 license 限制
- 审批只做原生审批（不接飞书/钉钉/企微审批）；通知只做 webhook 类（没有邮件、飞书应用）
- 没有的 job 类型：测试、代码扫描、镜像分发、蓝绿/灰度、Helm、Jenkins、Apollo、Nacos、SQL、MSE、JIRA 等
- 环境共享（依赖 Istio）和自测模式不支持，接口返回 400
- 构建机只有 Kubernetes 一种，没有主机（VM）构建和 Windows 构建
## 验收
`test/zadig-lite/`：`setup.sh` / `pipelines.sh` 造数据，`runflow.sh` 触发并等待，`e2e-lite.js` 前端走一遍。
对 zadig-lite 跑通：env/internal 契约脚本、构建缓存 miss→hit、部署改镜像并滚动更新、取消（Pod 被清理）、docker build+push 并把镜像传给部署、git 拉代码和合并 PR、手动执行与审批（通过/拒绝）、webhook 通知、前端触发并查看 passed 任务。
