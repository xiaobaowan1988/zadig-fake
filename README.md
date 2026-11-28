# Zadig Console

React 前端 + BFF 代理，覆盖 Zadig 的**环境**和**流水线**功能，界面对照 Zadig 官方文档（v4.2）。

```bash
npm install
npm run dev        # BFF :8080，前端 :5173
```

## 运行模式

- **mock 模式**：`.env` 里不填 `ZADIG_BASE_URL`，BFF 返回内置的假数据（含假终端、假日志流），不连任何外部服务。
- **代理模式**：复制 `.env.example` 为 `.env`，填 `ZADIG_BASE_URL` 和 `ZADIG_API_TOKEN`（Zadig 用户设置里生成）。Token 只在 BFF 里使用，不会到浏览器。

> BFF 本身没有登录和鉴权：所有访问者共用同一个 Token 的权限。只能部署在可信网络里，或者在前面加一层认证。

## 后端接口：两类

| | 路径（浏览器 → BFF） | BFF → Zadig | 稳定性 |
|---|---|---|---|
| OpenAPI | `/api/<path>` | `/openapi/<path>` | 官方对外接口 |
| 内部接口 | `/api/_internal/<path>` | `/api/<path>` | Zadig 自己前端用的接口，**随版本可能变化** |
| 终端 | WebSocket `/api/_ws/exec` | WebSocket `/api/podexec/...` | 同上 |

内部接口只用于 OpenAPI 没有的功能：睡眠与唤醒、变更记录、调试容器、容器终端。
Zadig 的网关对 API Token 和登录 Token 一视同仁（见 `pkg/microservice/user/server/grpc/server.go`），所以同一个 Token 可以调用。

BFF 对两类接口都用**精确的白名单**（方法 + 路径），其余一律 403，见 `server/src/index.ts`。

## 验证情况

- **mock 模式**：浏览器端到端测试，覆盖全部页面和操作。
- **假上游**：BFF 的真实代理路径（Token、查询串、请求体、错误透传、内部接口映射、SSE 流式、WebSocket）。
- **真实 Zadig**：本机真实 aslan + user + K8s 集群，浏览器 → BFF → aslan → 集群，并用 `kubectl` 核对结果，
  见 [test/real-zadig/](test/real-zadig/README.md)。这一步发现并修掉了 12 个问题。
  包括**构建流水线（在集群里起 Pod）和 MinIO 缓存**：缓存未命中 → 归档上传到 MinIO → 再次命中，已用界面验证。
- **没有验证**：测试/代码扫描类任务、需要代码仓库的构建（没有接入代码源）、镜像构建步骤（需要 DinD）、Helm 项目、需要许可证的功能、生产环境。

## 不覆盖的功能

「测试」「代码扫描」在 OpenAPI 里没有列表接口，页面只能按名称查询。
