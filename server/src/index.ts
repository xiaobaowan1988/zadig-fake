import express, { type Request, type Response } from "express";
import { mockHandle } from "./mock.js";

const PORT = Number(process.env.PORT ?? 8080);
const BASE = (process.env.ZADIG_BASE_URL ?? "").replace(/\/+$/, "");
const TOKEN = process.env.ZADIG_API_TOKEN ?? "";
const MOCK = !BASE;

// 只放行环境和流水线两类 OpenAPI，外加按项目查询镜像仓库（只读）；其他一律拒绝
const ALLOW = /^\/(environments|workflows)(\/|$)/;
const isAllowed = (method: string, path: string) =>
  ALLOW.test(path) || (method === "GET" && path === "/system/registry/project");

const app = express();
app.use(express.json({ limit: "2mb" }));

app.get("/api/health", (_req, res) => res.json({ ok: true, mode: MOCK ? "mock" : "proxy" }));

app.all(/^\/api\/(.*)/, async (req: Request, res: Response) => {
  const path = "/" + (req.params as Record<string, string>)[0];
  if (!isAllowed(req.method, path)) return res.status(403).json({ message: "path not allowed" });

  if (MOCK) {
    const r = mockHandle(req.method, path, req.body, req.query as Record<string, unknown>);
    return r ? res.status(r.status).json(r.data) : res.status(404).json({ message: "no mock for " + req.method + " " + path });
  }

  const qs = req.originalUrl.includes("?") ? req.originalUrl.slice(req.originalUrl.indexOf("?")) : "";
  try {
    const upstream = await fetch(`${BASE}/openapi${path}${qs}`, {
      method: req.method,
      headers: { Authorization: `Bearer ${TOKEN}`, "Content-Type": "application/json" },
      body: ["GET", "HEAD"].includes(req.method) ? undefined : JSON.stringify(req.body ?? {}),
      signal: AbortSignal.timeout(30_000),
    });
    res.status(upstream.status);
    const ct = upstream.headers.get("content-type");
    if (ct) res.type(ct);
    res.send(Buffer.from(await upstream.arrayBuffer()));
  } catch (e) {
    res.status(502).json({ message: "upstream error", detail: String(e) });
  }
});

app.listen(PORT, () => console.log(`BFF on :${PORT} (${MOCK ? "mock mode" : "proxy → " + BASE})`));
