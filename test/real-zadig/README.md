# 对真实 Zadig 的测试

前端和 BFF 先后在 mock 模式、假上游下验证过，**这里是对真实 Zadig 后端的验证**：
在本机用源码编译的 `aslan` + `user`，加上真实的 MongoDB / MySQL / Redis 和一个真实的 K8s 集群（单节点 kubeadm）。

## 怎么搭（在没有 Docker、没有 systemd 的沙箱里）

1. **K8s**：用 [myk8s](https://github.com/xiaobaowan1988/myk8s) 的 `scripts/install.sh`（kubeadm 单节点，已处理 cgroup v1 等沙箱限制）。
2. **数据库**：MongoDB 6、MySQL 8（`apt install mysql-server`）、Redis。MySQL 里建库 `user`、`dex`、`aslan_ai`。
3. **后端**：在 Zadig 源码里 `go build ./cmd/aslan ./cmd/user ./cmd/init`，环境变量见 `env.sh`。
4. 要补的几样（真实部署里由 Helm Chart 提供）：
   - `/etc/hosts`：`127.0.0.1 user aslan plutus-enterprise`
   - K8s：`zadig` 命名空间、一个 `dind` StatefulSet（0 副本即可）、in-cluster 凭据（见下）
   - `/etc/encryption/aes`：一个 32 字符的随机密钥
   - `stub-enterprise.js`：**企业版许可证服务的替身**。只回答健康检查并报告“没有许可证”，不声明任何专业版/企业版许可证，
     所以需要许可证的功能在这里会被服务端拒绝（见下）。
   - `user` 和 `aslan` 的 pprof 都硬编码占用 8888 端口，同机运行时要把 aslan 的改掉（本地改源码重编译即可，不影响测试结论）
5. 先 `aslan`，再 `zadig-init init`（写入系统设置、本地集群等默认数据），然后
   `POST /api/system/initialization/user` 创建管理员，用 `mktoken.js` 签一个登录令牌去调 user 服务的
   `POST /api/v1/users/:uid/token` 换取 API Token，写进仓库根目录的 `.env`：

   ```
   ZADIG_BASE_URL=http://127.0.0.1:25000
   ZADIG_API_TOKEN=<token>
   ZADIG_DIRECT_ASLAN=true   # 没有网关，内部接口路径是 /api/<模块>/，不带 aslan
   ```

   in-cluster 凭据：aslan 把本集群当“本地集群”用 in-cluster 方式连接，所以要设 `KUBERNETES_SERVICE_HOST/PORT`，
   并在 `/var/run/secrets/kubernetes.io/serviceaccount/` 放 `token`（`kubectl create token`）、`ca.crt`、`namespace`。

## 流水线（构建任务和 MinIO 缓存）要多搭的几样

只跑“部署”类任务时不需要这些（它们由 aslan 自己执行）。**构建、通用任务、测试**要在集群里起 Pod，缓存走 MinIO：

1. **MinIO**：官方二进制下载已下线，从源码编译 `go install github.com/minio/minio@latest`，监听 `0.0.0.0:9000`，建 bucket `zadig`。
2. **对象存储记录**：`zadig-init` 会把端点拼成 `<S3STORAGE_ENDPOINT>.<命名空间>.svc.cluster.local:9000`，
   改 Mongo 的 `s3storage` 里默认记录的 `endpoint` 为宿主机和 Pod 都能访问的 `<节点IP>:9000`。
   集群记录里 `cache.medium_type=object` 指向的就是这条记录，所以构建缓存存到 MinIO。
3. **executor 镜像**：见 `build-executor-image.py`（没有 Docker 时手工拼）。`EXECUTOR_IMAGE`、`IMAGE_PULL_POLICY` 见 `env.sh`。
4. **构建基础镜像**：`BUILD_BASE_IMAGE` 带 `${BuildOS}` 占位，指到能拉到、且带 `git` 的镜像
   （任务无论有没有代码仓库都会执行 git 步骤，没有 git 会失败）。
5. **K8s 资源**：`zadig` 命名空间里的 ServiceAccount `workflow-cm-sa`（任务把结果写回 ConfigMap，要有 configmaps 的读写权限）；
   `dind` StatefulSet 的资源（集群记录里 `dind_cfg.resources.limits`，默认 4 核 8Gi，节点放不下就会一直 Pending，
   任务准备阶段会同步它）。
6. 创建构建：`POST /openapi/build`，高级设置里要带 `cluster_name`；缓存是 `advanced_settings.cache_setting`（自定义目录）。

## 测试脚本

- `contract-env.sh` / `contract-internal.sh`：用前端发出的同样请求，经 BFF 打真实 Zadig，打印状态码和响应摘要
- `ws-test.js`：真实终端 WebSocket
- `e2e-real.js`、`e2e-real2.js`：Playwright，浏览器 → BFF → 真实 aslan → 真实 K8s，并用 `kubectl` 核对集群里的结果
- `e2e-real3.js`：**构建流水线 + MinIO 缓存**。先删掉 MinIO 里的缓存对象，用界面执行两次，在任务详情页的日志里确认
  第一次 `CACHE-MISS`（下载 `NoSuchKey`）并把缓存归档上传到 MinIO，第二次 `CACHE-HIT` 并还原内容
- `e2e-real4.js`：运行中的任务——实时日志（SSE）和取消（真实 K8s Job 被删除）

## 这轮真实测试发现并修掉的问题

| # | 现象 | 原因 | 修复 |
|---|---|---|---|
| 1 | BFF 对所有带请求体的请求报 `AbortError` | 用了 `req` 的 `close` 事件检测客户端断开，它在请求体读完时就触发 | 改用 `res` 的 `close` 且响应未写完才中止 |
| 2 | 环境状态显示成原始的 `success` | 真实取值是 `success/failed/creating/…`，我按文档词汇假设的 | 统一按小写映射到文档里的中文状态 |
| 3 | 服务“状态(x/y)”算成 0/N、显示告警色 | 环境详情里服务状态是小写 `running`，Pod 里才是 `Running` | 忽略大小写比较 |
| 4 | 服务列表“镜像”列为空 | 环境详情里 `containers` 是空数组 | 没有时改从 Pod 接口取运行中的镜像 |
| 5 | 导出 YAML 失败 | 响应是纯文本，客户端按 JSON 解析 | 客户端能解析 JSON 就解析，否则当文本 |
| 6 | 新建工作流被拒绝 | 缺 `concurrency_limit`；基础版只接受 `-1`（并发）或 `1`（串行） | 编辑器加“并发运行”开关，默认 `1` |
| 7 | 删除环境返回 400 | 服务端要求布尔查询参数 `isDelete` | 删除环境弹窗加“同时删除集群中的资源”选项 |
| 8 | 报错显示成一坨原始 JSON | 没解析 Zadig 的 `{code,message,description}` | 统一整理成可读文字；`7050` 说明需要许可证 |
| 9 | 仓库为空时提示“获取失败” | 请求成功但项目没启用任何仓库 | 改成准确的提示 |
| 10 | 执行表单里构建任务没有默认勾选服务 | 真实预设里 `service_and_builds`（本次已选）为空，默认服务在 `default_service_and_builds` | 前者为空时用后者 |
| 11 | 看不到流水线任务的阶段和日志 | 之前只有一个状态标签，没有任务详情页（验证缓存必须看构建日志） | 新增任务详情页：阶段/任务状态与耗时、取消、日志（运行中 SSE，结束后读保存的日志） |
| 12 | 任务详情接口取不到数据 | 查询参数是驼峰 `workflowKey`、`taskId`，我拼成了别的 | 按服务端参数名 |

## 需要许可证的功能（本地没有许可证，服务端会拒绝，返回 `7050`）

环境页的“更新全局变量”、新建环境配置、开启自测模式；生产环境列表；版本管理列表。
这是 Zadig 自己的许可证校验，不是前端问题；有许可证的 Zadig 上这些调用会正常工作（本地未验证）。
