import { useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Alert, Button, Dropdown, Input, Modal, Select, Tooltip, message } from "antd";
import { CheckCircleFilled, PlayCircleOutlined, RightOutlined, SearchOutlined, SettingOutlined, StarFilled, StarOutlined, MoreOutlined, PlusOutlined, CloseCircleFilled, SyncOutlined, EditOutlined, MinusOutlined } from "@ant-design/icons";
import { useDeleteView, useDeleteWorkflow, useSaveView, useWorkflowDetail, useWorkflowViews, useWorkflows, useWorkflowTasks } from "../api/hooks";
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

function Row({ project, w, starred, onStar, onRun, onDelete }: { project: string; w: Workflow; starred: boolean; onStar: () => void; onRun: () => void; onDelete: () => void }) {
  const nav = useNavigate();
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
          <Tooltip title="编辑工作流"><SettingOutlined style={{ cursor: "pointer" }} onClick={() => nav(`/workflows/${w.workflow_key}/edit`)} /></Tooltip>
          <Dropdown menu={{ items: [{ key: "h", label: <Link to={`/workflows/${w.workflow_key}`}>任务历史</Link> }, { key: "d", label: "删除", danger: true }], onClick: ({ key }) => key === "d" && onDelete() }} trigger={["click"]}><MoreOutlined style={{ cursor: "pointer" }} /></Dropdown>
        </div>
      </div>
    </div>
  );
}

/** 与 Zadig 文档「工作流视图」页面对应：视图标签 + 工作流行 */
export default function WorkflowList({ project }: { project: string }) {
  const nav = useNavigate();
  const { data, isLoading, error } = useWorkflows(project);
  const views = useWorkflowViews(project);
  const del = useDeleteWorkflow(project), saveView = useSaveView(project), delView = useDeleteView(project);
  const [kw, setKw] = useState("");
  const [view, setView] = useState("所有");
  const [running, setRunning] = useState<string | null>(null);
  const [viewModal, setViewModal] = useState<null | { isNew: boolean; name: string; keys: string[] }>(null);
  const [stars, setStars] = useState<Set<string>>(() => { try { return new Set(JSON.parse(localStorage.getItem("wfStars") ?? "[]")); } catch { return new Set(); } });
  const toggle = (k: string) => setStars((s) => { const n = new Set(s); n.has(k) ? n.delete(k) : n.add(k); try { localStorage.setItem("wfStars", JSON.stringify([...n])); } catch { /* ignore */ } return n; });

  const all = data?.workflows ?? [];
  const cur = (views.data ?? []).find((v) => v.name === view);
  const shown = useMemo(() => all.filter((w) => (!cur || cur.workflows.some((x) => x.workflow_key === w.workflow_key)) && `${w.workflow_key}${w.workflow_name}`.toLowerCase().includes(kw.trim().toLowerCase())), [all, cur, kw]);

  const confirmDelete = (w: Workflow) => Modal.confirm({
    title: `删除工作流「${w.workflow_name || w.workflow_key}」`, content: "删除后不可恢复，历史任务记录也将一并删除。", okText: "删除", okButtonProps: { danger: true }, cancelText: "取消",
    onOk: () => del.mutateAsync(w.workflow_key).then(() => message.success("已删除"), (e) => { message.error(String(e)); }),
  });
  const confirmDeleteView = () => cur && Modal.confirm({
    title: `删除视图「${cur.name}」`, content: "只删除视图，不会删除其中的工作流。", okText: "删除", okButtonProps: { danger: true }, cancelText: "取消",
    onOk: () => delView.mutateAsync(cur.name).then(() => { message.success("视图已删除"); setView("所有"); }, (e) => { message.error(String(e)); }),
  });
  const submitView = () => {
    const m = viewModal!; if (!m.name.trim()) return message.error("请输入视图名称");
    saveView.mutate({ name: m.name.trim(), isNew: m.isNew, workflows: all.filter((w) => m.keys.includes(w.workflow_key)).map((w) => ({ workflow_key: w.workflow_key, workflow_name: w.workflow_name })) },
      { onSuccess: () => { message.success("视图已保存"); setView(m.name.trim()); setViewModal(null); }, onError: (e) => message.error(String(e)) });
  };

  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <>
      <div className="zd-chips">
        <span className="zd-chiprow">
          {["所有", ...(views.data ?? []).map((v) => v.name)].map((n) => (
            <span key={n} className={`zd-chip ${n === view ? "on" : ""}`} style={{ cursor: "pointer" }} onClick={() => setView(n)}>{n}</span>))}
        </span>
        <Tooltip title="新建视图"><Button shape="circle" size="small" icon={<PlusOutlined />} onClick={() => setViewModal({ isNew: true, name: "", keys: [] })} /></Tooltip>
        <Tooltip title="编辑视图"><Button shape="circle" size="small" icon={<EditOutlined />} disabled={!cur} onClick={() => cur && setViewModal({ isNew: false, name: cur.name, keys: cur.workflows.map((w) => w.workflow_key) })} /></Tooltip>
        <Tooltip title="删除视图"><Button shape="circle" size="small" danger icon={<MinusOutlined />} disabled={!cur} onClick={confirmDeleteView} /></Tooltip>
        <span style={{ flex: 1 }} />
        <Input allowClear prefix={<SearchOutlined style={{ color: "#c0c4cc" }} />} placeholder="搜索工作流" style={{ width: 300 }} value={kw} onChange={(e) => setKw(e.target.value)} />
        <Button icon={<PlusOutlined />} style={{ borderColor: "#0066ff", color: "#0066ff" }} onClick={() => nav("/workflows/new")}>新建工作流</Button>
      </div>
      {isLoading && <div style={{ padding: 24, color: "#909399" }}>加载中…</div>}
      {!isLoading && shown.length === 0 && <Alert type="info" message={all.length ? "没有符合条件的工作流" : "该项目下还没有工作流，点击右上角「新建工作流」创建"} />}
      {shown.map((w) => <Row key={w.workflow_key} project={project} w={w} starred={stars.has(w.workflow_key)} onStar={() => toggle(w.workflow_key)} onRun={() => setRunning(w.workflow_key)} onDelete={() => confirmDelete(w)} />)}
      <RunWorkflowModal project={project} workflow={running} onClose={() => setRunning(null)} />

      <Modal title={viewModal?.isNew ? "新建视图" : "编辑视图"} open={!!viewModal} onCancel={() => setViewModal(null)} onOk={submitView} okText="保存" confirmLoading={saveView.isPending} destroyOnHidden>
        <Input placeholder="视图名称" value={viewModal?.name} disabled={!viewModal?.isNew} onChange={(e) => viewModal && setViewModal({ ...viewModal, name: e.target.value })} style={{ marginBottom: 12 }} />
        <Select mode="multiple" style={{ width: "100%" }} placeholder="选择要放进视图的工作流" value={viewModal?.keys} onChange={(keys) => viewModal && setViewModal({ ...viewModal, keys })}
          options={all.map((w) => ({ value: w.workflow_key, label: w.workflow_name || w.workflow_key }))} />
      </Modal>
    </>
  );
}
