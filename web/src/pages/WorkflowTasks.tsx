import { useParams } from "react-router-dom";
import { Alert, Table, Tag } from "antd";
import { useWorkflowTasks } from "../api/hooks";

const color: Record<string, string> = { passed: "green", failed: "red", running: "blue", cancelled: "default" };
const fmt = (t: number) => (t ? new Date(t * 1000).toLocaleString() : "-");

export default function WorkflowTasks({ project }: { project: string }) {
  const { name = "" } = useParams();
  const { data, isLoading, error } = useWorkflowTasks(project, name);
  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <Table rowKey="taskID" loading={isLoading} dataSource={data?.workflowTasks ?? []} pagination={false}
      columns={[
        { title: "#", dataIndex: "taskID" },
        { title: "状态", dataIndex: "status", render: (s: string) => <Tag color={color[s]}>{s}</Tag> },
        { title: "触发人", dataIndex: "creator" },
        { title: "创建时间", dataIndex: "createTime", render: fmt },
        { title: "结束时间", dataIndex: "endTime", render: fmt },
      ]} />
  );
}
