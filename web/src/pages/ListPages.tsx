import { useMemo, useState } from "react";
import { Alert, Input, Table, Tag } from "antd";
import { SearchOutlined } from "@ant-design/icons";
import { useBuilds, useReleases, useServiceCatalog } from "../api/hooks";
import type { BuildBrief, ReleaseBrief, ServiceBrief } from "../api/types";
import { fmtTime } from "../lib/format";

const search = (kw: string, set: (v: string) => void, ph: string) => (
  <div className="zd-toolbar"><Input allowClear prefix={<SearchOutlined style={{ color: "#c0c4cc" }} />} placeholder={ph} style={{ width: 340 }} value={kw} onChange={(e) => set(e.target.value)} /></div>
);

export function ServicesPage({ project }: { project: string }) {
  const { data, isLoading, error } = useServiceCatalog(project);
  const [kw, setKw] = useState("");
  const rows = useMemo(() => (data ?? []).filter((s) => s.service_name.includes(kw.trim())), [data, kw]);
  if (error) return <Alert type="error" message={String(error)} />;
  return (<>
    {search(kw, setKw, "搜索服务")}
    <Table<ServiceBrief> className="zd-table" rowKey="service_name" loading={isLoading} dataSource={rows} pagination={false}
      columns={[
        { title: "服务名称", dataIndex: "service_name", width: "22%" },
        { title: "类型", dataIndex: "type", width: "12%", render: (t) => <Tag>{t}</Tag> },
        { title: "来源", dataIndex: "source", width: "14%" },
        { title: "服务组件 / 镜像", render: (_, s) => s.containers?.map((c) => <div key={c.name} style={{ lineHeight: 1.7 }}><b>{c.name}</b> {c.image?.split("/").pop()}</div>) },
      ]} />
  </>);
}

export function BuildsPage({ project }: { project: string }) {
  const { data, isLoading, error } = useBuilds(project);
  const [kw, setKw] = useState("");
  const rows = useMemo(() => (data?.builds ?? []).filter((b) => b.name.includes(kw.trim())), [data, kw]);
  if (error) return <Alert type="error" message={String(error)} />;
  return (<>
    {search(kw, setKw, "搜索构建")}
    <Table<BuildBrief> className="zd-table" rowKey="name" loading={isLoading} dataSource={rows} pagination={false}
      columns={[
        { title: "构建名称", dataIndex: "name", width: "22%" },
        { title: "来源", dataIndex: "source", width: "12%" },
        { title: "关联服务", render: (_, b) => (b.target_services ?? []).map((s) => <Tag key={`${s.service_name}/${s.service_module}`}>{s.service_name}/{s.service_module}</Tag>) },
        { title: "更新人", dataIndex: "update_by", width: 120 },
        { title: "更新时间", dataIndex: "update_time", width: 180, render: (t) => fmtTime(t) },
      ]} />
  </>);
}

const STATUS_COLOR: Record<string, string> = { success: "green", failed: "red", creating: "blue", retrying: "blue" };
export function VersionsPage({ project }: { project: string }) {
  const { data, isLoading, error } = useReleases(project);
  const [kw, setKw] = useState("");
  const rows = useMemo(() => (data?.list ?? []).filter((v) => v.version_name.includes(kw.trim())), [data, kw]);
  if (error) return <Alert type="error" message={String(error)} />;
  return (<>
    {search(kw, setKw, "搜索版本")}
    <Table<ReleaseBrief> className="zd-table" rowKey="id" loading={isLoading} dataSource={rows} pagination={false}
      columns={[
        { title: "版本名称", dataIndex: "version_name", width: "16%" },
        { title: "类型", dataIndex: "type", width: 90 },
        { title: "来源", dataIndex: "source", width: 100 },
        { title: "状态", dataIndex: "status", width: 100, render: (s) => <Tag color={STATUS_COLOR[s]}>{s}</Tag> },
        { title: "标签", dataIndex: "labels", render: (l: string[]) => (l ?? []).map((x) => <Tag key={x}>{x}</Tag>) },
        { title: "描述", dataIndex: "description" },
        { title: "创建人", dataIndex: "created_by", width: 110 },
        { title: "创建时间", dataIndex: "create_time", width: 170, render: (t) => fmtTime(t) },
      ]} />
  </>);
}
