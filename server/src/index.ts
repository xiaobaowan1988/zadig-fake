import { authRoutes, requireLogin, sessionOf } from "./auth.js";
import express, { type Request, type Response } from "express";
import { WebSocket, WebSocketServer } from "ws";
import { mockHandle } from "./mock.js";

const PORT = Number(process.env.PORT ?? 8080);
const BASE = (process.env.ZADIG_BASE_URL ?? "").replace(/\/+$/, "");
const TOKEN = process.env.ZADIG_API_TOKEN ?? "";
const MOCK = !BASE;
// 没有网关、直接连 aslan 时（本地测试）设为 true：网关会把 /api/aslan/<模块> 改写成 /api/<模块>，直连时要自己去掉 aslan
const DIRECT_ASLAN = process.env.ZADIG_DIRECT_ASLAN === "true";

// 只放行：环境和流水线两类 OpenAPI，外加几个只读（GET）接口：镜像仓库、集群、服务列表、构建列表、版本列表、Pod 日志流、测试/代码扫描查询。其他一律拒绝
const ALLOW = /^\/(environments|workflows)(\/|$)/;
const GET_ONLY = [
  /^\/system\/registry\/project$/, /^\/system\/cluster$/, /^\/service\/yaml\/services$/, /^\/build$/, /^\/delivery\/releases$/,
  /^\/logs\/sse\/pods\/[^/]+\/containers\/[^/]+$/,
  /^\/logs\/log\/v4\/workflow\/[^/]+\/\d+\/[^/]+$/, /^\/logs\/sse\/v4\/workflow\/[^/]+\/\d+\/[^/]+\/\d+$/,
  /^\/quality\/testing\/[^/]+$/, /^\/quality\/testing\/[^/]+\/task\/\d+$/, /^\/quality\/codescan\/[^/]+\/task\/\d+$/,
];
const isAllowed = (method: string, path: string) => ALLOW.test(path) || (method === "GET" && GET_ONLY.some((r) => r.test(path)));
const LOG_SSE = /^\/logs\/sse\/(?:pods\/([^/]+)\/containers\/([^/]+)|v4\/workflow\/([^/]+)\/(\d+)\/([^/]+)\/\d+)$/;

/**
 * 内部接口：OpenAPI 没有的功能（睡眠/唤醒、变更记录、调试容器）。这些是 Zadig 自己的前端使用的 /api/aslan/... 接口，
 * 网关对 API Token 和登录 Token 一视同仁，所以同一个 Token 可以调用。
 * 它们不属于对外承诺的 OpenAPI，字段和路径可能随版本变化。同样只放行精确匹配的几个路径。
 * 客户端用 /api/_internal/<路径> 访问，BFF 转成 <Zadig>/api/<路径>。
 */
const ENV = "[\\w-]+";
const INTERNAL: [string, RegExp][] = [
  ["POST", new RegExp(`^/aslan/environment/environments/${ENV}/sleep$`)],
  ["GET", new RegExp(`^/aslan/environment/environments/${ENV}/sleep/cron$`)],
  ["PUT", new RegExp(`^/aslan/environment/environments/${ENV}/sleep/cron$`)],
  ["GET", /^\/aslan\/environment\/operations$/],
  ["POST", new RegExp(`^/aslan/environment/kube/${ENV}/pods/[\\w.-]+/debugcontainer$`)],
];
const isInternalAllowed = (method: string, path: string) => INTERNAL.some(([m, r]) => m === method && r.test(path));

const app = express();
app.use(express.json({ limit: "2mb" }));
app.use(requireLogin);
authRoutes(app);

app.get("/api/health", (_req, res) => res.json({ ok: true, mode: MOCK ? "mock" : "proxy" }));

app.all(/^\/api\/(.*)/, async (req: Request, res: Response) => {
  const raw = "/" + (req.params as Record<string, string>)[0];
  const internal = raw.startsWith("/_internal/");
  const path = internal ? raw.slice("/_internal".length) : raw;
  if (!(internal ? isInternalAllowed(req.method, path) : isAllowed(req.method, path))) return res.status(403).json({ message: "path not allowed" });

  if (MOCK && LOG_SSE.test(path)) {
    const m = LOG_SSE.exec(path)!;
    const pod = m[1] ?? `${m[3]}#${m[4]}`, container = m[2] ?? m[5];
    res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", Connection: "keep-alive" });
    let i = 0;
    const t = setInterval(() => {
      res.write(`data: ${new Date().toISOString()} [${container}] ${pod} request handled id=${++i}\n\n`);
      if (i >= 50) { clearInterval(t); res.end(); }
    }, 400);
    req.on("close", () => clearInterval(t));
    return;
  }
  if (MOCK) {
    const r = mockHandle(req.method, path, req.body, req.query as Record<string, unknown>);
    return r ? res.status(r.status).json(r.data) : res.status(404).json({ message: "no mock for " + req.method + " " + path });
  }

  const qs = req.originalUrl.includes("?") ? req.originalUrl.slice(req.originalUrl.indexOf("?")) : "";
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), 30_000); // 只限制等待响应头；日志流建立后不再限制
  // 客户端中途断开（如关闭日志流）时中止上游请求。注意不能用 req 的 close：Node 里请求体读完它就会触发，会误杀所有带 body 的请求
  res.on("close", () => { if (!res.writableFinished) ac.abort(); });
  try {
    const upstream = await fetch(`${BASE}${internal ? "/api" + (DIRECT_ASLAN ? path.replace(/^\/aslan/, "") : path) : "/openapi" + path}${qs}`, {
      method: req.method,
      headers: { Authorization: `Bearer ${TOKEN}`, "Content-Type": "application/json", "X-Zlite-User": ((req as Request & { user?: { account: string } }).user?.account ?? "admin") },
      body: ["GET", "HEAD"].includes(req.method) ? undefined : JSON.stringify(req.body ?? {}),
      signal: ac.signal,
    });
    clearTimeout(timer);
    const ct = upstream.headers.get("content-type") ?? "";
    if (ct.includes("text/event-stream") && upstream.body) {
      res.writeHead(upstream.status, { "Content-Type": ct, "Cache-Control": "no-cache", Connection: "keep-alive" });
      for await (const chunk of upstream.body as unknown as AsyncIterable<Uint8Array>) res.write(chunk);
      return void res.end();
    }
    res.status(upstream.status);
    if (ct) res.type(ct);
    res.send(Buffer.from(await upstream.arrayBuffer()));
  } catch (e) {
    clearTimeout(timer);
    if (!res.headersSent) res.status(502).json({ message: "upstream error", detail: String(e) });
    else res.end();
  }
});

// 生产部署：BFF 同时托管前端静态文件（WEB_DIR 指向 web/dist），非 /api 的路径都回到 index.html
const WEB_DIR = process.env.WEB_DIR;
if (WEB_DIR) {
  app.use(express.static(WEB_DIR));
  app.get(/^\/(?!api\/).*/, (_req, res) => res.sendFile("index.html", { root: WEB_DIR }));
}

const server = app.listen(PORT, () => console.log(`BFF on :${PORT} (${MOCK ? "mock mode" : "proxy → " + BASE})`));

/**
 * 容器终端：浏览器 ↔ BFF ↔ Zadig 的 WebSocket（/api/podexec/...）。
 * Zadig 的终端协议是 JSON 文本帧：{operation: "stdin"|"resize"|"stdout", data, rows, cols}。
 * BFF 用 Token 去连上游，所以 Token 不会到浏览器；参数严格校验后才拼进上游路径。
 */
const wss = new WebSocketServer({ noServer: true });
const SAFE = /^[\w.-]+$/;
server.on("upgrade", (req, socket, head) => {
  if (!sessionOf(req)) { socket.write("HTTP/1.1 401 Unauthorized\r\n\r\n"); return socket.destroy(); }
  const url = new URL(req.url ?? "", "http://x");
  if (url.pathname !== "/api/_ws/exec") return socket.destroy();
  const q = (k: string) => url.searchParams.get(k) ?? "";
  const [project, env, pod, container] = ["project", "env", "pod", "container"].map(q);
  if (![project, env, pod, container].every((v) => SAFE.test(v))) { socket.write("HTTP/1.1 400 Bad Request\r\n\r\n"); return socket.destroy(); }
  const production = q("production") === "true";
  const cols = String(parseInt(q("cols")) || 80), rows = String(parseInt(q("rows")) || 24);
  wss.handleUpgrade(req, socket, head, (client) => (MOCK ? mockShell(client, pod, container) : pipeExec(client, { project, env, pod, container, production, cols, rows })));
});

function pipeExec(client: WebSocket, a: { project: string; env: string; pod: string; container: string; production: boolean; cols: string; rows: string }) {
  const base = BASE.replace(/^http/, "ws");
  const upstream = new WebSocket(`${base}/api/podexec${a.production ? "/production" : ""}/${a.project}/${a.pod}/${a.container}/podExec/${a.env}?projectName=${a.project}&cols=${a.cols}&rows=${a.rows}`, {
    headers: { Authorization: `Bearer ${TOKEN}` },
  });
  const pending: string[] = [];
  client.on("message", (d) => (upstream.readyState === WebSocket.OPEN ? upstream.send(d.toString()) : pending.push(d.toString())));
  upstream.on("open", () => pending.splice(0).forEach((m) => upstream.send(m)));
  upstream.on("message", (d) => client.readyState === WebSocket.OPEN && client.send(d.toString()));
  upstream.on("close", () => client.close());
  upstream.on("error", (e) => { if (client.readyState === WebSocket.OPEN) client.send(JSON.stringify({ operation: "stdout", data: `\r\n[BFF] 连接 Zadig 失败：${e.message}\r\n` })); client.close(); });
  client.on("close", () => upstream.close());
}

/** mock 模式下的假终端，行为足够演示：echo / ls / pwd / whoami / env / exit */
function mockShell(ws: WebSocket, pod: string, container: string) {
  const out = (data: string) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify({ operation: "stdout", data }));
  const prompt = () => out(`/ # `);
  let line = "";
  out(`[mock] connected to ${pod}/${container}\r\n`); prompt();
  ws.on("message", (raw) => {
    let m: { operation?: string; data?: string };
    try { m = JSON.parse(raw.toString()); } catch { return; }
    if (m.operation !== "stdin" || typeof m.data !== "string") return;
    for (const ch of m.data) {
      if (ch === "\r") {
        out("\r\n");
        const [cmd, ...args] = line.trim().split(/\s+/);
        line = "";
        if (cmd === "exit") { out("logout\r\n"); return void ws.close(); }
        if (cmd === "echo") out(args.join(" ") + "\r\n");
        else if (cmd === "ls") out("bin  etc  home  usr  var\r\n");
        else if (cmd === "pwd") out("/\r\n");
        else if (cmd === "whoami") out("root\r\n");
        else if (cmd === "env") out(`HOSTNAME=${pod}\r\nPATH=/usr/local/bin:/usr/bin\r\n`);
        else if (cmd) out(`sh: ${cmd}: not found\r\n`);
        prompt();
      } else if (ch === "\x7f") { if (line) { line = line.slice(0, -1); out("\b \b"); } }
      else if (ch >= " ") { line += ch; out(ch); }
    }
  });
}
