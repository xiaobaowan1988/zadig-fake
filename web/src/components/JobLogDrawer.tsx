import { useEffect, useRef, useState } from "react";
import { Alert, Button, Drawer, Space, Tag } from "antd";
import { fetchJobLog } from "../api/hooks";

const MAX = 5000;

/**
 * 工作流任务的日志。运行中的任务走 SSE 实时推送，结束的任务读保存下来的日志（纯文本）。
 * 保存的日志在对象存储（MinIO）里，任务刚结束时可能还没写入，所以读不到会重试几次。
 */
export default function JobLogDrawer({ project, wf, id, job, running, open, onClose }: { project: string; wf: string; id: number; job: string; running: boolean; open: boolean; onClose: () => void }) {
  const [lines, setLines] = useState<string[]>([]);
  const [state, setState] = useState<"loading" | "live" | "done" | "error">("loading");
  const [err, setErr] = useState<string>();
  const box = useRef<HTMLPreElement>(null);

  useEffect(() => {
    if (!open) return;
    setLines([]); setErr(undefined); setState("loading");
    let cancelled = false, es: EventSource | undefined;
    if (running) {
      es = new EventSource(`/api/logs/sse/v4/workflow/${encodeURIComponent(wf)}/${id}/${encodeURIComponent(job)}/500?projectKey=${encodeURIComponent(project)}`);
      es.onopen = () => setState("live");
      es.onmessage = (e) => setLines((l) => [...l, e.data].slice(-MAX));
      es.onerror = () => { setState("done"); es?.close(); }; // 服务端在任务结束时关闭流
    } else {
      (async () => {
        for (let i = 0; i < 4 && !cancelled; i++) {
          try { const t = await fetchJobLog(project, wf, id, job); if (cancelled) return; setLines(String(t).split("\n")); setState("done"); return; }
          catch (e) { if (i === 3) { setErr(String(e)); setState("error"); } else await new Promise((r) => setTimeout(r, 1500)); }
        }
      })();
    }
    return () => { cancelled = true; es?.close(); };
  }, [open, project, wf, id, job, running]);

  useEffect(() => { if (state === "live" && box.current) box.current.scrollTop = box.current.scrollHeight; }, [lines, state]);

  return (
    <Drawer title={`任务日志 · ${job}`} open={open} onClose={onClose} width={860} destroyOnHidden
      extra={<Space><Tag color={state === "live" ? "green" : state === "error" ? "red" : "default"}>{{ loading: "加载中", live: "实时", done: running ? "已结束" : "完整日志", error: "失败" }[state]}</Tag>
        <Button size="small" onClick={() => setLines([])}>清屏</Button></Space>}>
      {err && <Alert type="error" message={err} style={{ marginBottom: 8 }} />}
      <pre ref={box} data-testid="job-log" style={{ background: "#1e1e1e", color: "#d4d4d4", padding: 12, height: "calc(100vh - 150px)", overflow: "auto", margin: 0, fontSize: 12, lineHeight: 1.6, whiteSpace: "pre-wrap" }}>
        {lines.length ? lines.join("\n") : state === "loading" ? "加载中…" : "（没有日志）"}
      </pre>
    </Drawer>
  );
}
