import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Alert, Button, Card, Descriptions, Popconfirm, Space, Tag, Timeline, Typography, message } from "antd";
import { isActiveStatus, useApproveStage, useCancelTask, useManualExec, useTaskDetail } from "../api/hooks";
import type { JobTask } from "../api/types";
import { duration, fmtTime } from "../lib/format";
import { jobTypeLabel } from "../lib/jobTypes";
import JobLogDrawer from "../components/JobLogDrawer";

const COLOR: Record<string, string> = { passed: "green", failed: "red", timeout: "red", reject: "red", running: "blue", prepare: "blue", cancelled: "default", skipped: "default", created: "default", queued: "default", waiting: "orange", wait_approval: "orange", waitforapprove: "orange", pause: "orange" };
const DOT: Record<string, string> = { passed: "green", failed: "red", timeout: "red", running: "blue", cancelled: "gray" };

/** 工作流任务详情：整体信息、各阶段与任务的状态和耗时、任务日志 */
export default function TaskDetail({ project }: { project: string }) {
  const { name = "", id = "" } = useParams();
  const taskId = Number(id);
  const { data, isLoading, error } = useTaskDetail(project, name, taskId);
  const cancel = useCancelTask(project);
  const approve = useApproveStage(project);
  const manual = useManualExec(project);
  const [log, setLog] = useState<JobTask | null>(null);

  if (error) return <Alert type="error" message={String(error)} />;
  if (isLoading || !data) return null;
  const active = isActiveStatus(data.status);
  const cost = data.start_time && data.end_time ? duration(data.end_time - data.start_time) : active ? "运行中" : "-";

  return (
    <Space direction="vertical" size={16} style={{ width: "100%" }}>
      <Card>
        <Descriptions title={<Space>{data.workflow_name || name} · #{data.task_id}<Tag color={COLOR[data.status] ?? "default"}>{data.status}</Tag></Space>} column={3}
          extra={<Space><Link to={`/workflows/${name}`}><Button>任务历史</Button></Link>
            {active && <Popconfirm title="确认取消该任务？" okButtonProps={{ danger: true }} onConfirm={() => cancel.mutate({ wf: name, id: taskId }, { onSuccess: () => message.success("已取消"), onError: (e) => message.error(String(e)) })}><Button danger loading={cancel.isPending}>取消任务</Button></Popconfirm>}</Space>}>
          <Descriptions.Item label="触发人">{data.task_creator}</Descriptions.Item>
          <Descriptions.Item label="开始时间">{fmtTime(data.start_time, "YYYY-MM-DD HH:mm:ss")}</Descriptions.Item>
          <Descriptions.Item label="耗时">{cost}</Descriptions.Item>
          {data.remark && <Descriptions.Item label="备注" span={3}>{data.remark}</Descriptions.Item>}
        </Descriptions>
      </Card>

      <Card title="阶段与任务">
        <Timeline items={data.stages.map((s) => ({
          color: DOT[s.status] ?? "gray",
          children: (
            <div>
              <Space><b>{s.name}</b><Tag color={COLOR[s.status] ?? "default"}>{s.status || "未开始"}</Tag>
                <Typography.Text type="secondary">{s.start_time && s.end_time ? duration(s.end_time - s.start_time) : ""}</Typography.Text></Space>
              {s.status === "waitforapprove" && <Space style={{ margin: "6px 0" }}>
                <Typography.Text type="warning">等待审批</Typography.Text>
                <Button size="small" type="primary" loading={approve.isPending} onClick={() => approve.mutate({ wf: name, id: taskId, stage: s.name, approve: true }, { onSuccess: () => message.success("已通过"), onError: (e) => message.error(String(e)) })}>通过</Button>
                <Button size="small" danger loading={approve.isPending} onClick={() => approve.mutate({ wf: name, id: taskId, stage: s.name, approve: false }, { onSuccess: () => message.success("已拒绝"), onError: (e) => message.error(String(e)) })}>拒绝</Button>
              </Space>}
              {s.status === "pause" && <Space style={{ margin: "6px 0" }}>
                <Typography.Text type="warning">该阶段需要手动执行</Typography.Text>
                <Button size="small" type="primary" loading={manual.isPending} onClick={() => manual.mutate({ wf: name, id: taskId, stage: s.name }, { onSuccess: () => message.success("已继续执行"), onError: (e) => message.error(String(e)) })}>继续执行</Button>
              </Space>}
              {s.error && <Alert type="error" message={s.error} style={{ margin: "6px 0" }} />}
              <div style={{ marginTop: 8 }}>
                {s.jobs.map((j) => (
                  <div key={j.name} style={{ display: "flex", alignItems: "center", gap: 12, padding: "8px 12px", background: "#fafafa", marginBottom: 6, borderRadius: 4 }}>
                    <span style={{ minWidth: 220 }}>{j.display_name || j.key || j.name}</span>
                    <Tag>{jobTypeLabel(j.type)}</Tag>
                    <Tag color={COLOR[j.status] ?? "default"}>{j.status || "未开始"}</Tag>
                    <Typography.Text type="secondary">{j.cost_seconds ? duration(j.cost_seconds) : ""}</Typography.Text>
                    {j.error && <Typography.Text type="danger" style={{ maxWidth: 360 }} ellipsis={{ tooltip: j.error }}>{j.error}</Typography.Text>}
                    <span style={{ flex: 1 }} />
                    <Button size="small" disabled={!j.status} onClick={() => setLog(j)}>查看日志</Button>
                  </div>))}
              </div>
            </div>),
        }))} />
      </Card>
      <JobLogDrawer project={project} wf={name} id={taskId} job={log?.name ?? ""} running={isActiveStatus(log?.status)} open={!!log} onClose={() => setLog(null)} />
    </Space>
  );
}
