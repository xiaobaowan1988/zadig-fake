import { createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import type { NextFunction, Request, Response } from "express";
import bcrypt from "bcryptjs";
import mysql from "mysql2/promise";

/**
 * 用 Zadig 现有的账号密码登录：直接读 Zadig user 库（user / user_login 表，bcrypt 哈希），
 * 不经过 Zadig 的登录接口（那个接口还要回调 aslan 解密密码，aslan 换掉之后就不可用了）。
 * 登录成功后下发签名 Cookie（HttpOnly，12 小时）；只配置了 ZADIG_USER_DB_HOST 才启用，没配置（mock 模式）就不拦截。
 */
const env = process.env;
export const AUTH_ENABLED = !!env.ZADIG_USER_DB_HOST;
const TTL = 12 * 3600;
const COOKIE = "zl_session";
const SECRET = env.AUTH_SECRET || randomBytes(32).toString("hex");
if (AUTH_ENABLED && !env.AUTH_SECRET) console.warn("AUTH_SECRET 未设置：使用随机密钥，重启后所有人需要重新登录");

let pool: mysql.Pool | undefined;
const db = () => (pool ??= mysql.createPool({
  host: env.ZADIG_USER_DB_HOST, port: Number(env.ZADIG_USER_DB_PORT || 3306), user: env.ZADIG_USER_DB_USER || "root",
  password: env.ZADIG_USER_DB_PASSWORD, database: env.ZADIG_USER_DB_NAME || "user", connectionLimit: 4,
}));

export interface Session { uid: string; account: string; name: string; exp: number }
const b64 = (s: string) => Buffer.from(s).toString("base64url");
const sign = (payload: string) => createHmac("sha256", SECRET).update(payload).digest("base64url");

export function makeToken(s: Omit<Session, "exp">): string {
  const p = b64(JSON.stringify({ ...s, exp: Math.floor(Date.now() / 1000) + TTL }));
  return `${p}.${sign(p)}`;
}
export function readToken(tok?: string): Session | null {
  if (!tok) return null;
  const [p, sig] = tok.split(".");
  if (!p || !sig) return null;
  const want = Buffer.from(sign(p)), got = Buffer.from(sig);
  if (want.length !== got.length || !timingSafeEqual(want, got)) return null;
  try {
    const s = JSON.parse(Buffer.from(p, "base64url").toString()) as Session;
    return s.exp > Date.now() / 1000 ? s : null;
  } catch { return null; }
}
const cookieOf = (req: { headers: { cookie?: string } }) => /(?:^|;\s*)zl_session=([^;]+)/.exec(req.headers.cookie ?? "")?.[1];
export const sessionOf = (req: { headers: { cookie?: string } }) => (AUTH_ENABLED ? readToken(cookieOf(req)) : { uid: "anonymous", account: "admin", name: "admin", exp: 0 });

// 连续输错 5 次锁 1 分钟（按账号）
const fails = new Map<string, { n: number; until: number }>();

export async function verify(account: string, password: string): Promise<{ uid: string; name: string; account: string } | string> {
  const f = fails.get(account);
  if (f && f.until > Date.now()) return "登录失败次数过多，请 1 分钟后再试";
  const [users] = await db().query<mysql.RowDataPacket[]>("SELECT uid, name, account FROM `user` WHERE account = ? AND identity_type = 'system' LIMIT 1", [account]);
  const u = users[0];
  let ok = false;
  if (u) {
    const [logins] = await db().query<mysql.RowDataPacket[]>("SELECT password FROM user_login WHERE uid = ? AND login_id = ? AND login_type = 0 LIMIT 1", [u.uid, account]);
    const hash = String(logins[0]?.password ?? "").replace(/^\$2y\$/, "$2a$");
    ok = !!hash && (await bcrypt.compare(password, hash));
  } else {
    await bcrypt.compare(password, "$2a$10$0000000000000000000000000000000000000000000000000000"); // 账号不存在也花同样的时间
  }
  if (!ok) {
    const n = (f?.n ?? 0) + 1;
    fails.set(account, { n, until: n >= 5 ? Date.now() + 60_000 : 0 });
    return "用户名或密码错误";
  }
  fails.delete(account);
  return { uid: u.uid, name: u.name || account, account };
}

export function setCookie(res: Response, tok: string, secure: boolean) {
  res.setHeader("Set-Cookie", `${COOKIE}=${tok}; Path=/; HttpOnly; SameSite=Lax; Max-Age=${TTL}${secure ? "; Secure" : ""}`);
}

/** 拦住所有没登录的 /api 请求（健康检查和登录接口除外） */
export function requireLogin(req: Request, res: Response, next: NextFunction) {
  if (!AUTH_ENABLED || req.path === "/api/health" || req.path.startsWith("/api/auth/")) return next();
  const s = sessionOf(req);
  if (!s) return res.status(401).json({ message: "请先登录", code: "unauthorized" });
  (req as Request & { user?: Session }).user = s;
  next();
}

export function authRoutes(app: import("express").Express) {
  app.post("/api/auth/login", async (req, res) => {
    if (!AUTH_ENABLED) return res.json({ account: "admin", name: "admin" });
    const { account, password } = (req.body ?? {}) as { account?: string; password?: string };
    if (!account || !password || typeof account !== "string" || typeof password !== "string") return res.status(400).json({ message: "请输入用户名和密码" });
    try {
      const r = await verify(account.trim(), password);
      if (typeof r === "string") return res.status(401).json({ message: r });
      setCookie(res, makeToken(r), req.secure || req.headers["x-forwarded-proto"] === "https");
      res.json({ account: r.account, name: r.name });
    } catch (e) {
      console.error("login error", e);
      res.status(502).json({ message: "无法连接 Zadig 用户库" });
    }
  });
  app.post("/api/auth/logout", (_req, res) => { res.setHeader("Set-Cookie", `${COOKIE}=; Path=/; HttpOnly; Max-Age=0`); res.json({ message: "success" }); });
  app.get("/api/auth/me", (req, res) => {
    const s = sessionOf(req);
    if (!s) return res.status(401).json({ message: "请先登录", code: "unauthorized" });
    res.json({ account: s.account, name: s.name, auth: AUTH_ENABLED });
  });
}
