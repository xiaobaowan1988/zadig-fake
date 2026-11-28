import { useEffect, useRef, useState } from "react";
import { Button, Drawer, Modal, Space, Table, Tag, Typography } from "antd";
import { useKubeEvents } from "../api/hooks";
import { fmtTime } from "../lib/format";

/** 查看事件：type 为 Deployment / StatefulSet / Pod 等，name 为资源名 */
export function EventsModal({ project, env, production, type, name, open, onClose }: { project: string; env: string; production: boolean; type: string; name: string; open: boolean; onClose: () => void }) {
  const ev = useKubeEvents(project, env, production, type, name, open);
  return (
    <Modal title={`事件 · ${name}`} open={open} onCancel={onClose} footer={null} width={860} destroyOnHidden>
      <Table size="small" rowKey={(r) => `${r.reason}-${r.last_seen}-${r.message}`} loading={ev.isLoading} dataSource={ev.data ?? []} pagination={false}
        locale={{ emptyText: ev.error ? String(ev.error) : "暂无事件" }}
        columns={[
          { title: "类型", dataIndex: "type", width: 90, render: (t) => <Tag color={t === "Warning" ? "orange" : "default"}>{t ?? "-"}</Tag> },
          { title: "原因", dataIndex: "reason", width: 120 },
          { title: "信息", dataIndex: "message" },
          { title: "次数", dataIndex: "count", width: 70 },
          { title: "最近发生", dataIndex: "last_seen", width: 150, render: (t) => fmtTime(t, "MM-DD HH:mm:ss") },
        ]} />
    </Modal>
  );
}

const MAX_LINES = 2000;

/** 实时日志：走 BFF 转发的 SSE（/openapi/logs/sse/pods/:pod/containers/:container） */
export function LogsDrawer({ project, env, pod, container, open, onClose }: { project: string; env: string; pod: string; container: string; open: boolean; onClose: () => void }) {
  const [lines, setLines] = useState<string[]>([]);
  const [state, setState] = useState<"connecting" | "live" | "closed" | "error">("connecting");
  const [paused, setPaused] = useState(false);
  const box = useRef<HTMLPreElement>(null);
  const pausedRef = useRef(false);
  pausedRef.current = paused;

  useEffect(() => {
    if (!open) return;
    setLines([]); setState("connecting"); setPaused(false);
    const url = `/api/logs/sse/pods/${encodeURIComponent(pod)}/containers/${encodeURIComponent(container)}?projectKey=${encodeURIComponent(project)}&envName=${encodeURIComponent(env)}&tails=200`;
    const es = new EventSource(url);
    es.onopen = () => setState("live");
    es.onmessage = (e) => { if (!pausedRef.current) setLines((l) => [...l, e.data].slice(-MAX_LINES)); };
    es.onerror = () => { setState(es.readyState === EventSource.CLOSED ? "closed" : "error"); es.close(); }; // 服务端关闭流或出错后不再自动重连，避免重复拉取
    return () => es.close();
  }, [open, project, env, pod, container]);

  useEffect(() => { if (!paused && box.current) box.current.scrollTop = box.current.scrollHeight; }, [lines, paused]);

  const label = { connecting: "连接中…", live: "实时", closed: "已结束", error: "连接中断" }[state];
  return (
    <Drawer title={`实时日志 · ${pod} / ${container}`} open={open} onClose={onClose} width={820} destroyOnHidden
      extra={<Space><Tag color={state === "live" ? "green" : state === "error" ? "red" : "default"}>{label}</Tag>
        <Button size="small" onClick={() => setPaused((p) => !p)}>{paused ? "继续" : "暂停"}</Button>
        <Button size="small" onClick={() => setLines([])}>清屏</Button></Space>}>
      <pre ref={box} data-testid="log-box" style={{ background: "#1e1e1e", color: "#d4d4d4", padding: 12, height: "calc(100vh - 140px)", overflow: "auto", margin: 0, fontSize: 12, lineHeight: 1.6 }}>
        {lines.length ? lines.join("\n") : <Typography.Text style={{ color: "#888" }}>{state === "error" ? "无法获取日志，请确认 Pod 仍然存在" : "等待日志输出…"}</Typography.Text>}
      </pre>
    </Drawer>
  );
}

/** 把文本保存成文件（Yaml 导出） */
export function downloadText(filename: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/yaml;charset=utf-8" }));
  const a = document.createElement("a");
  a.href = url; a.download = filename; a.click();
  URL.revokeObjectURL(url);
}
