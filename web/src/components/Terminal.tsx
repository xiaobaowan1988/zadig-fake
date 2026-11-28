import { useEffect, useRef, useState } from "react";
import { Modal, Tag } from "antd";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

interface Target { project: string; env: string; production: boolean; pod: string; container: string }

/** xterm 终端：连 BFF 的 /api/_ws/exec，由 BFF 带 Token 转发到 Zadig 的 /api/podexec（协议：{operation: stdin|resize|stdout, data, rows, cols}） */
function TerminalView({ t, onState }: { t: Target; onState: (s: "connecting" | "live" | "closed") => void }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const term = new Terminal({ cursorBlink: true, fontSize: 13, convertEol: false, theme: { background: "#1e1e1e" } });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(box.current!);
    try { fit.fit(); } catch { /* 容器尚未布局时忽略，ResizeObserver 会再次触发 */ }
    const qs = new URLSearchParams({ project: t.project, env: t.env, pod: t.pod, container: t.container, production: String(t.production), cols: String(term.cols), rows: String(term.rows) });
    const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/_ws/exec?${qs}`);
    const send = (m: object) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify(m));
    ws.onopen = () => { onState("live"); term.focus(); };
    ws.onmessage = (e) => { try { const m = JSON.parse(e.data); if (m.operation === "stdout") term.write(m.data); } catch { /* 忽略非 JSON 帧 */ } };
    ws.onclose = () => { onState("closed"); term.write("\r\n\x1b[33m[连接已关闭]\x1b[0m\r\n"); };
    ws.onerror = () => term.write("\r\n\x1b[31m[连接失败]\x1b[0m\r\n");
    const d1 = term.onData((data) => send({ operation: "stdin", data }));
    const d2 = term.onResize(({ cols, rows }) => send({ operation: "resize", cols, rows }));
    const ro = new ResizeObserver(() => { try { fit.fit(); } catch { /* ignore */ } });
    ro.observe(box.current!);
    return () => { ro.disconnect(); d1.dispose(); d2.dispose(); ws.close(); term.dispose(); };
  }, [t.project, t.env, t.production, t.pod, t.container]); // eslint-disable-line react-hooks/exhaustive-deps
  return <div ref={box} data-testid="terminal" style={{ height: 420, background: "#1e1e1e", padding: 6 }} />;
}

export default function TerminalModal({ target, onClose }: { target: Target | null; onClose: () => void }) {
  const [state, setState] = useState<"connecting" | "live" | "closed">("connecting");
  return (
    <Modal open={!!target} onCancel={onClose} footer={null} width={900} destroyOnHidden maskClosable={false}
      title={<>调试 · {target?.pod} / {target?.container} <Tag style={{ marginLeft: 8 }} color={state === "live" ? "green" : "default"}>{{ connecting: "连接中", live: "已连接", closed: "已断开" }[state]}</Tag></>}
      afterOpenChange={(o) => o && setState("connecting")}>
      {target && <TerminalView t={target} onState={setState} />}
    </Modal>
  );
}
