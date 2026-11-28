import { Table, Tabs, Tag } from "antd";
import { useQueries } from "@tanstack/react-query";
import { api } from "../api/client";
import ServiceImages from "./ServiceImages";
import { useEnvCfgs } from "../api/hooks";
import type { CfgType, EnvDetail, EnvCfgBrief, PodInfo, ServicePods } from "../api/types";
import { age, fmtTime, svcStatusClass } from "../lib/format";

const prod = (p: boolean) => (p ? "/production" : "");

/**
 * 资源视图：按 工作负载/容器组/网络/存储/配置 汇总。
 * 数据来自 OpenAPI（环境详情、各服务的 Pod、环境配置），只包含 Zadig 管理的资源，不等同于集群命名空间下的全部资源。
 */
export default function ResourceView({ project, env, production, detail }: { project: string; env: string; production: boolean; detail?: EnvDetail }) {
  const services = detail?.services ?? [];
  const podQs = useQueries({
    queries: services.map((s) => ({
      queryKey: ["pods", project, env, s.service_name, production],
      queryFn: () => api<ServicePods>(`/environments${prod(production)}/${env}/service/${s.service_name}/pods?projectKey=${encodeURIComponent(project)}`),
      refetchInterval: 10_000,
    })),
  });
  const pods: PodInfo[] = podQs.flatMap((q) => q.data?.pods ?? []);
  const ingress = useEnvCfgs(project, env, production, "Ingress"), pvc = useEnvCfgs(project, env, production, "PVC");
  const cm = useEnvCfgs(project, env, production, "ConfigMap"), secret = useEnvCfgs(project, env, production, "Secret");

  const cfgTable = (label: string, rows: EnvCfgBrief[], loading: boolean, type?: CfgType) => (
    <Table size="small" rowKey={(r) => `${r.common_env_cfg_type}/${r.name}`} loading={loading} dataSource={rows} pagination={false} className="zd-table"
      columns={[{ title: "名称", dataIndex: "name" }, { title: "类型", dataIndex: "common_env_cfg_type", render: (t) => <Tag>{type ?? t}</Tag> },
        { title: "更新人", dataIndex: "update_by" }, { title: "更新时间", dataIndex: "update_time", render: (t) => fmtTime(t) }]}
      locale={{ emptyText: `暂无${label}` }} />
  );

  return (
    <Tabs items={[
      { key: "wl", label: "工作负载", children: (
        <Table size="small" rowKey="service_name" className="zd-table" dataSource={services} pagination={false}
          columns={[{ title: "名称", dataIndex: "service_name" }, { title: "状态", dataIndex: "status", render: (s) => <span className={`zd-status ${svcStatusClass(s)}`}>{s}</span> },
            { title: "镜像", render: (_, s) => <ServiceImages project={project} env={env} production={production} svc={s} /> }]} />) },
      { key: "pod", label: "容器组", children: (
        <Table size="small" rowKey="pod_name" className="zd-table" loading={podQs.some((q) => q.isLoading)} dataSource={pods} pagination={false}
          columns={[{ title: "名称", dataIndex: "pod_name" }, { title: "状态", dataIndex: "status" }, { title: "IP", dataIndex: "ip" },
            { title: "工作负载", dataIndex: "workload_name" }, { title: "运行时长", dataIndex: "create_time", render: (t) => age(t) }]} />) },
      { key: "net", label: "网络", children: cfgTable("Ingress", ingress.data ?? [], ingress.isLoading, "Ingress") },
      { key: "store", label: "存储", children: cfgTable("PVC", pvc.data ?? [], pvc.isLoading, "PVC") },
      { key: "cfg", label: "配置", children: cfgTable("配置", [...(cm.data ?? []), ...(secret.data ?? [])], cm.isLoading || secret.isLoading) },
    ]} />
  );
}
