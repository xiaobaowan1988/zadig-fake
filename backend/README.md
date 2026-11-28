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
- 构建：脚本在集群里的 Job 跑；缓存走对象存储（预签名 URL，镜像里只要 curl）；`docker_build_step` 用 BuildKit 构建并推送到所选镜像仓库：连接**独立部署的 rootless buildkitd**（不是 privileged）（`BUILDKIT_ADDR`，清单见 `deploy/buildkitd.yaml`），构建 Pod 只带一个拷出 `buildctl` 的初始化容器（`BUILDKIT_IMAGE`），不需要特权也不需要 docker；支持工作目录、Dockerfile 路径、build-arg、platform；**镜像层缓存放在 MinIO/S3**（`type=s3,mode=max`，key 按 项目/服务/组件），buildkitd 重启也不丢
- 代码源：`/openapi/codehosts`（github/gitlab/gitee/gitea/通用 git，token 或用户名密码，通过环境变量注入，不进脚本）；仓库按 `codehost_name`+命名空间+仓库名解析，支持分支/Tag/Commit/PR（拉取 PR ref 并合并）
- 阶段：并行/串行、人工执行（`manual_exec`，`/manual-exec`）、原生审批（`/task/approve`，需要人数、超时、拒绝）
- 并发上限、取消、超时、重启后恢复

## Argo CD 部署（GitOps）
创建环境时带 `deploy_mode: "argocd"`（前端"部署方式"里选 Argo CD），这个环境里的服务就不再由 zadig-lite 直接下发，而是：
1. 把渲染好的 YAML 提交到配置仓库的 `<项目>/<环境>/<服务>/manifests.yaml`
2. 在 Argo CD 里为每个服务建一个 Application（`zl-<项目>-<环境>-<服务>`），指向这个目录，目标是环境的命名空间
3. 触发同步（prune + ServerSideApply）并等它完成

改镜像（含流水线的部署任务）、改变量、增删服务、删环境都走同样的路：改仓库 → 同步 / 删除 Application（级联删资源）。
扩缩容、睡眠、重启仍直接改集群，Application 对副本数和 restartedAt 做了 `ignoreDifferences`，不会因此显示 OutOfSync。
环境详情里每个服务多一个 `argo_app`（同步 / 健康状态）；另有 `GET /openapi/environments/:name/argocd` 和 `POST .../service/:svc/argocd/sync`。

配置（环境变量）：`ZLITE_ARGOCD_SERVER`、`ZLITE_ARGOCD_TOKEN` 或 `ZLITE_ARGOCD_USER`/`ZLITE_ARGOCD_PASSWORD`、`ZLITE_ARGOCD_INSECURE`、`ZLITE_ARGOCD_NAMESPACE`(argocd)、
`ZLITE_GITOPS_REPO`（Argo CD 拉取的地址）、`ZLITE_GITOPS_PUSH_URL`（zadig-lite 推送的地址，默认同上）、`ZLITE_GITOPS_BRANCH`(main)、`ZLITE_GITOPS_TOKEN`。
限制：配置仓库要能被 Argo CD 匿名拉取，或先在 Argo CD 里登记凭据；ConfigMap/Secret 等"环境配置"仍直接下发，不进仓库。

## 与真实 Zadig 的差异
- 镜像仓库对所有项目可见；没有 license 限制
- 审批只做原生审批（不接飞书/钉钉/企微审批）；通知只做 webhook 类（没有邮件、飞书应用）
- 没有的 job 类型：测试、代码扫描、镜像分发、蓝绿/灰度、Helm、Jenkins、Apollo、Nacos、SQL、MSE、JIRA 等
- 环境共享（依赖 Istio）和自测模式不支持，接口返回 400
- 构建机只有 Kubernetes 一种，没有主机（VM）构建和 Windows 构建
## 登录与部署
前端登录用 Zadig 现有账号密码：BFF 读 Zadig 的 `user` MySQL 库（bcrypt 校验），成功后发 12 小时的 HttpOnly 会话 Cookie；zadig-lite 本身只认 BFF 带来的 token，真实用户名通过 `X-Zlite-User` 传入，用于任务创建人和变更记录。
部署见 `../deploy/README.md`（Dockerfile + K8s 清单）。

## 验收
`test/zadig-lite/`：`setup.sh` / `pipelines.sh` 造数据，`runflow.sh` 触发并等待，`e2e-lite.js` 前端走一遍。
对 zadig-lite 跑通：env/internal 契约脚本、构建缓存 miss→hit、部署改镜像并滚动更新、取消（Pod 被清理）、docker build+push 并把镜像传给部署、git 拉代码和合并 PR、手动执行与审批（通过/拒绝）、webhook 通知、前端触发并查看 passed 任务。
