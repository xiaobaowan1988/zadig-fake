import { useEffect, useState, type ReactNode } from "react";
import { Spin } from "antd";
import Login from "./pages/Login";

export interface AuthUser { account: string; name: string }
type State = { st: "loading" } | { st: "out" } | { st: "in"; user: AuthUser };

/** 没登录显示登录页；接口返回 401（会话过期）时回到登录页 */
export default function AuthGate({ children }: { children: (user: AuthUser, logout: () => void) => ReactNode }) {
  const [s, setS] = useState<State>({ st: "loading" });
  useEffect(() => {
    fetch("/api/auth/me").then(async (r) => setS(r.ok ? { st: "in", user: await r.json() } : { st: "out" })).catch(() => setS({ st: "out" }));
    const out = () => setS({ st: "out" });
    window.addEventListener("zl-unauthorized", out);
    return () => window.removeEventListener("zl-unauthorized", out);
  }, []);
  if (s.st === "loading") return <div style={{ minHeight: "100vh", display: "grid", placeItems: "center" }}><Spin /></div>;
  if (s.st === "out") return <Login onDone={(user) => setS({ st: "in", user })} />;
  return <>{children(s.user, () => { fetch("/api/auth/logout", { method: "POST" }).finally(() => setS({ st: "out" })); })}</>;
}
