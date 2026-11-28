import express, { type Request, type Response } from "express";
import { mockHandle } from "./mock.js";

const PORT = Number(process.env.PORT ?? 8080);
const BASE = (process.env.ZADIG_BASE_URL ?? "").replace(/\/+$/, "");
const TOKEN = process.env.ZADIG_API_TOKEN ?? "";
const MOCK = !BASE;

// 只放行：环境和流水线两类 OpenAPI，外加几个只读（GET）接口：镜像仓库、集群、服务列表、构建列表、版本列表、Pod 日志流、测试/代码扫描查询。其他一律拒绝
const ALLOW = /^\/(environments|workflows)(\/|$)/;
const GET_ONLY = [
  /^\/system\/registry\/project$/, /^\/system\/cluster$/, /^\/service\/yaml\/services$/, /^\/build$/, /^\/delivery\/releases$/,
  /^\/logs\/sse\/pods\/[^/]+\/containers\/[^/]+$/,
  /^\/quality\/testing\/[^/]+$/, /^\/quality\/testing\/[^/]+\/task\/\d+$/, /^\/quality\/codescan\/[^/]+\/task\/\d+$/,
];
const isAllowed = (method: string, path: string) => ALLOW.test(path) || (method === "GET" && GET_ONLY.some((r) => r.test(path)));
const LOG_SSE = /^\/logs\/sse\/pods\/([^/]+)\/containers\/([^/]+)$/;

const app = express();
app.use(express.json({ limit: "2mb" }));

app.get("/api/health", (_req, res) => res.json({ ok: true, mode: MOCK ? "mock" : "proxy" }));

app.all(/^\/api\/(.*)/, async (req: Request, res: Response) => {
  const path = "/" + (req.params as Record<string, string>)[0];
  if (!isAllowed(req.method, path)) return res.status(403).json({ message: "path not allowed" });

  if (MOCK && LOG_SSE.test(path)) {
    const [, pod, container] = LOG_SSE.exec(path)!;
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
  req.on("close", () => ac.abort());
  try {
    const upstream = await fetch(`${BASE}/openapi${path}${qs}`, {
      method: req.method,
      headers: { Authorization: `Bearer ${TOKEN}`, "Content-Type": "application/json" },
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

app.listen(PORT, () => console.log(`BFF on :${PORT} (${MOCK ? "mock mode" : "proxy → " + BASE})`));
