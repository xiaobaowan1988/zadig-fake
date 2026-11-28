import { Link, useParams } from "react-router-dom";
import { Alert, Table, Tag } from "antd";
import { useWorkflowTasks } from "../api/hooks";
import type { WorkflowTask } from "../api/types";
import { duration, fmtTime } from "../lib/format";

const color: Record<string, string> = { passed: "green", failed: "red", timeout: "red", running: "blue", cancelled: "default" };

export default function WorkflowTasks({ project }: { project: string }) {
  const { name = "" } = useParams();
  const { data, isLoading, error } = useWorkflowTasks(project, name, 20, 5000);
  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <Table<WorkflowTask> className="zd-table" rowKey="task_id" loading={isLoading} dataSource={data?.workflow_tasks ?? []} pagination={false}
      columns={[
        { title: "#", dataIndex: "task_id", width: 80, render: (id: number) => <Link to={`/workflows/${name}/tasks/${id}`}>#{id}</Link> },
        { title: "状态", dataIndex: "status", render: (s: string) => <Tag color={color[s]}>{s}</Tag> },
        { title: "触发人", dataIndex: "task_creator" },
        { title: "开始时间", dataIndex: "start_time", render: (t: number) => fmtTime(t) },
        { title: "耗时", render: (_, t) => (t.end_time && t.start_time ? duration(t.end_time - t.start_time) : "-") },
        { title: "结束时间", dataIndex: "end_time", render: (t: number) => fmtTime(t) },
      ]} />
  );
}
