import { Link } from "react-router-dom";
import { Alert, Button, Space, Table, message } from "antd";
import { useRunWorkflow, useWorkflows } from "../api/hooks";

export default function WorkflowList({ project }: { project: string }) {
  const { data, isLoading, error } = useWorkflows(project);
  const run = useRunWorkflow(project);
  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <Table rowKey="name" loading={isLoading} dataSource={data?.workflows ?? []} pagination={false}
      columns={[
        { title: "名称", dataIndex: "displayName", render: (_: string, r) => <Link to={`/workflows/${r.name}`}>{r.displayName || r.name}</Link> },
        { title: "标识", dataIndex: "name" },
        { title: "阶段", dataIndex: "stages", render: (s?: string[]) => s?.join(" → ") },
        { title: "操作", render: (_: unknown, r) => (
          <Space><Button size="small" type="primary" loading={run.isPending}
            onClick={() => run.mutate(r.name, { onSuccess: () => message.success("已触发"), onError: (e) => message.error(String(e)) })}>执行</Button></Space>) },
      ]} />
  );
}
