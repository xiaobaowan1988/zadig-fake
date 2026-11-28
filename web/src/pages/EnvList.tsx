import { Link } from "react-router-dom";
import { Alert, Table, Tag } from "antd";
import { useEnvs } from "../api/hooks";

export default function EnvList({ project }: { project: string }) {
  const { data, isLoading, error } = useEnvs(project);
  if (error) return <Alert type="error" message={String(error)} />;
  return (
    <Table rowKey="name" loading={isLoading} dataSource={data ?? []} pagination={false}
      columns={[
        { title: "名称", dataIndex: "name", render: (n: string) => <Link to={`/envs/${n}`}>{n}</Link> },
        { title: "命名空间", dataIndex: "namespace" },
        { title: "集群", dataIndex: "clusterID" },
        { title: "类型", dataIndex: "production", render: (p: boolean) => (p ? <Tag color="red">生产</Tag> : <Tag>测试</Tag>) },
        { title: "状态", dataIndex: "status", render: (s: string) => <Tag color={s === "Running" ? "green" : "orange"}>{s}</Tag> },
      ]} />
  );
}
