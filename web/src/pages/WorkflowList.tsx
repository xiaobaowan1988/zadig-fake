import { useState } from "react";
import { Link } from "react-router-dom";
import { Alert, Button, Table } from "antd";
import { useWorkflows } from "../api/hooks";
import RunWorkflowModal from "../components/RunWorkflowModal";

export default function WorkflowList({ project }: { project: string }) {
  const { data, isLoading, error } = useWorkflows(project);
  const [running, setRunning] = useState<string | null>(null);
  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <>
      <Table rowKey="name" loading={isLoading} dataSource={data?.workflows ?? []} pagination={false}
        columns={[
          { title: "名称", dataIndex: "displayName", render: (_: string, r) => <Link to={`/workflows/${r.name}`}>{r.displayName || r.name}</Link> },
          { title: "标识", dataIndex: "name" },
          { title: "阶段", dataIndex: "stages", render: (s?: string[]) => s?.join(" → ") },
          { title: "操作", render: (_: unknown, r) => <Button size="small" type="primary" onClick={() => setRunning(r.name)}>执行</Button> },
        ]} />
      <RunWorkflowModal project={project} workflow={running} onClose={() => setRunning(null)} />
    </>
  );
}
