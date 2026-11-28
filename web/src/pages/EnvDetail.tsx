import { useParams } from "react-router-dom";
import { Alert, Descriptions, Table, Tag } from "antd";
import { useEnv } from "../api/hooks";

export default function EnvDetail({ project }: { project: string }) {
  const { name = "" } = useParams();
  const { data, isLoading, error } = useEnv(project, name);
  if (error) return <Alert type="error" message={String(error)} />;
  if (isLoading || !data) return null;
  return (
    <>
      <Descriptions title={`环境 ${data.name}`} bordered column={2} style={{ marginBottom: 24 }}>
        <Descriptions.Item label="命名空间">{data.namespace}</Descriptions.Item>
        <Descriptions.Item label="集群">{data.clusterID}</Descriptions.Item>
        <Descriptions.Item label="状态"><Tag>{data.status}</Tag></Descriptions.Item>
      </Descriptions>
      <Table rowKey="serviceName" dataSource={data.services ?? []} pagination={false}
        columns={[{ title: "服务", dataIndex: "serviceName" }, { title: "状态", dataIndex: "status" }, { title: "副本数", dataIndex: "replicas" }]} />
    </>
  );
}
