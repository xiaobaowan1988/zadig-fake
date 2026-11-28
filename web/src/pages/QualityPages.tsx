import { useState } from "react";
import { Alert, Button, Card, Input, Space, Typography } from "antd";
import { api } from "../api/client";

/**
 * Zadig OpenAPI 对「测试」「代码扫描」没有提供列表接口，只能按名称查询。
 * 所以这两个页面是查询页：输入名称（和任务 ID）后展示接口返回的内容。
 */
function Lookup({ project, title, hint, byName, byTask }: { project: string; title: string; hint: string; byName?: (n: string) => string; byTask: (n: string, id: string) => string }) {
  const [name, setName] = useState(""), [taskId, setTaskId] = useState("");
  const [out, setOut] = useState<{ label: string; data: unknown } | null>(null);
  const [err, setErr] = useState<string>();
  const go = async (label: string, url: string) => {
    setErr(undefined);
    try { setOut({ label, data: await api(`${url}${url.includes("?") ? "&" : "?"}projectKey=${encodeURIComponent(project)}`) }); } catch (e) { setOut(null); setErr(String(e)); }
  };
  return (
    <Card title={title}>
      <Alert type="info" showIcon style={{ marginBottom: 16 }} message={hint} />
      <Space wrap>
        <Input placeholder="名称" style={{ width: 240 }} value={name} onChange={(e) => setName(e.target.value)} />
        {byName && <Button disabled={!name.trim()} onClick={() => go("配置信息", byName(name.trim()))}>查询配置</Button>}
        <Input placeholder="任务 ID" style={{ width: 140 }} value={taskId} onChange={(e) => setTaskId(e.target.value.replace(/\D/g, ""))} />
        <Button type="primary" disabled={!name.trim() || !taskId} onClick={() => go(`任务 #${taskId}`, byTask(name.trim(), taskId))}>查询任务结果</Button>
      </Space>
      {err && <Alert type="error" style={{ marginTop: 16 }} message={err} />}
      {out && <div style={{ marginTop: 16 }}><Typography.Text type="secondary">{out.label}</Typography.Text>
        <pre style={{ background: "#f5f7fa", padding: 12, maxHeight: 460, overflow: "auto" }}>{JSON.stringify(out.data, null, 2)}</pre></div>}
    </Card>
  );
}

export const TestingPage = ({ project }: { project: string }) => (
  <Lookup project={project} title="测试" hint="OpenAPI 没有提供测试列表接口，这里按测试名称查询配置和任务结果。"
    byName={(n) => `/quality/testing/${encodeURIComponent(n)}`} byTask={(n, id) => `/quality/testing/${encodeURIComponent(n)}/task/${id}`} />
);
export const CodeScanPage = ({ project }: { project: string }) => (
  <Lookup project={project} title="代码扫描" hint="OpenAPI 没有提供代码扫描列表接口，这里按扫描名称和任务 ID 查询任务结果。"
    byTask={(n, id) => `/quality/codescan/${encodeURIComponent(n)}/task/${id}`} />
);
