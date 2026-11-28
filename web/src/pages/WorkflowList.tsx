import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Alert, Button, Dropdown, Input, Tooltip } from "antd";
import { CheckCircleFilled, PlayCircleOutlined, RightOutlined, SearchOutlined, SettingOutlined, StarFilled, StarOutlined, MoreOutlined, PlusOutlined, CloseCircleFilled, SyncOutlined } from "@ant-design/icons";
import { useWorkflowDetail, useWorkflows, useWorkflowTasks } from "../api/hooks";
import type { Workflow, WorkflowTask } from "../api/types";
import { duration, fmtTime } from "../lib/format";
import RunWorkflowModal from "../components/RunWorkflowModal";

const FINISHED = new Set(["passed", "failed", "timeout", "cancelled", "reject"]);
const BAR_COLOR: Record<string, string> = { passed: "#52c41a", failed: "#f56c6c", timeout: "#f56c6c", running: "#409eff", cancelled: "#c0c4cc", reject: "#f56c6c" };

/** 近期执行统计：OpenAPI 列表不带统计，这里用最近 20 次任务自行计算 */
function stats(tasks: WorkflowTask[]) {
  const done = tasks.filter((t) => FINISHED.has(t.status));
  const timed = done.filter((t) => t.start_time && t.end_time && t.end_time >= t.start_time);
  const avg = timed.length ? timed.reduce((a, t) => a + (t.end_time - t.start_time), 0) / timed.length : undefined;
  const rate = done.length ? (done.filter((t) => t.status === "passed").length / done.length) * 100 : undefined;
  return { avg, rate, last: tasks[0] };
}

function Row({ project, w, starred, onStar, onRun }: { project: string; w: Workflow; starred: boolean; onStar: () => void; onRun: () => void }) {
  const detail = useWorkflowDetail(project, w.workflow_key);
  const tasks = useWorkflowTasks(project, w.workflow_key, 20, 5000);
  const list = tasks.data?.workflow_tasks ?? [];
  const { avg, rate, last } = stats(list);
  const recent = list.slice(0, 10).reverse(); // 最新的在右边
  const maxDur = Math.max(1, ...recent.map((t) => (t.end_time ? t.end_time - t.start_time : 0)));
  const running = list.some((t) => t.status === "running");
  const failed = last && ["failed", "timeout", "reject"].includes(last.status);

  return (
    <div className="zd-wfgroup">
      <div className="zd-stagechain">
        {failed ? <CloseCircleFilled style={{ color: "#f56c6c" }} /> : running ? <SyncOutlined spin style={{ color: "#409eff" }} /> : <CheckCircleFilled className="ok" />}
        {(detail.data?.stages ?? []).map((s, i) => (<span key={s.name + i} style={{ display: "contents" }}>{i > 0 && <RightOutlined className="arrow" />}<span>{s.name}</span></span>))}
      </div>
      <div className="zd-wfrow">
        <div className="zd-wfname">
          <span onClick={onStar} style={{ cursor: "pointer" }}>{starred ? <StarFilled style={{ color: "#0066ff" }} /> : <StarOutlined />}</span>
          <Link to={`/workflows/${w.workflow_key}`}>{w.workflow_name || w.workflow_key}</Link>
        </div>
        <div className="zd-bars">
          {recent.map((t) => {
            const d = t.end_time ? t.end_time - t.start_time : maxDur * 0.5;
            return <Tooltip key={t.task_id} title={`#${t.task_id} ${t.status}`}><i style={{ height: `${Math.max(14, (d / maxDur) * 100)}%`, background: BAR_COLOR[t.status] ?? "#c0c4cc" }} /></Tooltip>;
          })}
        </div>
        <div className="zd-stat"><div className="k">平均执行时间</div><div className="v">{avg === undefined ? "-" : duration(avg)}</div></div>
        <div className="zd-stat"><div className="k">成功率</div><div className="v">{rate === undefined ? "-" : `${rate.toFixed(rate % 1 ? 2 : 0)}%`}</div></div>
        <div className="zd-stat last"><div className="k">最近执行</div><div className="v">{last ? `${last.task_creator} ${fmtTime(last.create_time, "MM-DD HH:mm")}` : "-"}</div></div>
        <div className="zd-run">
          <Button type="primary" icon={<PlayCircleOutlined />} onClick={onRun}>执行</Button>
          <Tooltip title="编辑工作流（暂未接入）"><SettingOutlined /></Tooltip>
          <Dropdown menu={{ items: [{ key: "h", label: <Link to={`/workflows/${w.workflow_key}`}>任务历史</Link> }] }} trigger={["click"]}><MoreOutlined style={{ cursor: "pointer" }} /></Dropdown>
        </div>
      </div>
    </div>
  );
}

/** 与 Zadig 文档「工作流视图」页面对应 */
export default function WorkflowList({ project }: { project: string }) {
  const { data, isLoading, error } = useWorkflows(project);
  const [kw, setKw] = useState("");
  const [running, setRunning] = useState<string | null>(null);
  const [stars, setStars] = useState<Set<string>>(() => { try { return new Set(JSON.parse(localStorage.getItem("wfStars") ?? "[]")); } catch { return new Set(); } });
  const toggle = (k: string) => setStars((s) => { const n = new Set(s); n.has(k) ? n.delete(k) : n.add(k); try { localStorage.setItem("wfStars", JSON.stringify([...n])); } catch { /* ignore */ } return n; });
  const shown = useMemo(() => (data?.workflows ?? []).filter((w) => `${w.workflow_key}${w.workflow_name}`.toLowerCase().includes(kw.trim().toLowerCase())), [data, kw]);

  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <>
      <div className="zd-chips">
        <span className="zd-chiprow"><span className="zd-chip on">所有</span></span>
        <span style={{ flex: 1 }} />
        <Input allowClear prefix={<SearchOutlined style={{ color: "#c0c4cc" }} />} placeholder="搜索工作流" style={{ width: 300 }} value={kw} onChange={(e) => setKw(e.target.value)} />
        <Tooltip title="新建工作流暂未接入"><Button disabled icon={<PlusOutlined />}>新建工作流</Button></Tooltip>
      </div>
      {isLoading && <div style={{ padding: 24, color: "#909399" }}>加载中…</div>}
      {shown.map((w) => <Row key={w.workflow_key} project={project} w={w} starred={stars.has(w.workflow_key)} onStar={() => toggle(w.workflow_key)} onRun={() => setRunning(w.workflow_key)} />)}
      <RunWorkflowModal project={project} workflow={running} onClose={() => setRunning(null)} />
    </>
  );
}
