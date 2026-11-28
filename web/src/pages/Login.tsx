import { useState } from "react";
import { Alert, Button, Form, Input } from "antd";
import { LockOutlined, UserOutlined } from "@ant-design/icons";

/** 用 Zadig 现有的用户名密码登录 */
export default function Login({ onDone }: { onDone: (u: { account: string; name: string }) => void }) {
  const [err, setErr] = useState(""), [busy, setBusy] = useState(false);
  const submit = async (v: { account: string; password: string }) => {
    setBusy(true); setErr("");
    try {
      const res = await fetch("/api/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(v) });
      const j = await res.json().catch(() => ({}));
      if (!res.ok) setErr(j.message ?? `登录失败（${res.status}）`); else onDone(j);
    } catch { setErr("无法连接服务器"); } finally { setBusy(false); }
  };
  return (
    <div style={{ minHeight: "100vh", display: "grid", placeItems: "center", background: "#f5f7fa" }}>
      <div style={{ width: 360, padding: 32, background: "#fff", borderRadius: 6, boxShadow: "0 2px 12px rgba(0,0,0,.08)" }}>
        <h2 style={{ textAlign: "center", marginBottom: 24 }}>登录</h2>
        {err && <Alert type="error" message={err} showIcon style={{ marginBottom: 16 }} />}
        <Form layout="vertical" onFinish={submit} autoComplete="on">
          <Form.Item name="account" rules={[{ required: true, message: "请输入用户名" }]}><Input prefix={<UserOutlined />} placeholder="用户名" autoFocus /></Form.Item>
          <Form.Item name="password" rules={[{ required: true, message: "请输入密码" }]}><Input.Password prefix={<LockOutlined />} placeholder="密码" /></Form.Item>
          <Button type="primary" htmlType="submit" block loading={busy}>登录</Button>
        </Form>
      </div>
    </div>
  );
}
