import { useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { Alert, Button, Input, Table, Tag, Tooltip, message } from "antd";
import { CloudOutlined, CloudUploadOutlined, EditOutlined, FileTextOutlined, ReloadOutlined, SearchOutlined, UploadOutlined, DownOutlined, AppstoreOutlined, StarOutlined } from "@ant-design/icons";
import { useEnvDetail, useEnvs, useRegistries, useRestartService } from "../api/hooks";
import type { EnvService } from "../api/types";
import { ENV_STATUS, fmtTime } from "../lib/format";

const NA = "该功能暂未接入本控制台";

/** 与 Zadig 文档「K8s YAML 环境」页面对应：环境 Tab + 基本信息 + 服务列表 */
export default function EnvPage({ project }: { project: string }) {
  const { name } = useParams();
  const nav = useNavigate();
  const envs = useEnvs(project);
  const regs = useRegistries(project, true);
  const [kw, setKw] = useState("");
  const restart = useRestartService(project);

  const list = envs.data ?? [];
  const cur = list.find((e) => e.env_key === name) ?? list[0];
  const detail = useEnvDetail(project, cur?.env_key ?? "", !!cur?.production);

  const reg = regs.data?.find((r) => r.registry_id === detail.data?.registry_id);
  const services = useMemo(() => (detail.data?.services ?? []).filter((s) => s.service_name.includes(kw.trim())), [detail.data, kw]);
  const running = (detail.data?.services ?? []).filter((s) => s.status === "Running").length;
  const total = detail.data?.services?.length ?? 0;
  const [stText, stKind] = ENV_STATUS[detail.data?.status ?? ""] ?? [detail.data?.status ?? "-", "mute" as const];

  if (envs.error) return <Alert type="error" message={String(envs.error)} />;
  if (!envs.isLoading && !cur) return <Alert type="info" message="该项目下还没有环境" />;

  const svcLink = (s: EnvService) => `/envs/${cur!.env_key}/services/${s.service_name}${cur!.production ? "?prod=1" : ""}`;
  const doRestart = (s: EnvService) =>
    restart.mutate({ env: cur!.env_key, service: s.service_name, production: cur!.production }, {
      onSuccess: () => message.success(`已重启 ${s.service_name}`), onError: (e) => message.error(String(e)),
    });

  return (
    <>
      <div className="zd-envtabs">
        {list.map((e) => (
          <div key={`${e.production}-${e.env_key}`} className={`zd-envtab ${e.env_key === cur?.env_key ? "active" : ""}`} onClick={() => nav(`/envs/${e.env_key}`)}>
            <CloudOutlined />{e.envName || e.env_key}{e.production && <Tag color="blue" style={{ margin: 0 }}>生产</Tag>}
            <StarOutlined style={{ marginLeft: 36, color: "#c0c4cc" }} />
          </div>
        ))}
        <span style={{ flex: 1 }} />
        <Tooltip title={NA}><Button disabled style={{ alignSelf: "center", marginRight: 8 }}>＋ 新建环境 <DownOutlined /></Button></Tooltip>
      </div>

      <div className="zd-card" style={{ marginBottom: 20 }}>
        <div className="zd-info">
          <div className="row"><span className="label">K8s 集群</span>{detail.data?.cluster_id ?? "-"}</div>
          <div className="row"><span className="label">更新时间</span>{fmtTime(detail.data?.update_time, "YYYY-MM-DD HH:mm")}
            <span style={{ flex: 1 }} /><Tooltip title="变更记录（暂未接入）"><FileTextOutlined style={{ color: "#c0c4cc", fontSize: 18 }} /></Tooltip></div>
          <div className="row"><span className="label">K8s 命名空间</span>{detail.data?.namespace ?? "-"}</div>
          <div className="row"><span className="label">环境状态</span>{stText}{stKind === "warn" && <Tag color="orange" style={{ marginLeft: 8 }}>{running}/{total}</Tag>}</div>
          <div className="row"><span className="label">镜像仓库</span>{reg ? `${reg.address}/${reg.namespace}` : detail.data?.registry_id ?? "-"}{" "}<EditOutlined style={{ marginLeft: 8, color: "#c0c4cc" }} /></div>
          <div className="row zd-ops"><span className="label">基本操作</span>
            {["更新全局变量", "管理服务", "环境配置", "更多"].map((t, i) => (
              <Tooltip key={t} title={NA}><Button disabled>{t}{i > 0 && <> <DownOutlined /></>}</Button></Tooltip>
            ))}
          </div>
        </div>
      </div>

      <div className="zd-toolbar">
        <Input allowClear prefix={<SearchOutlined style={{ color: "#c0c4cc" }} />} placeholder="搜索服务" style={{ width: 340 }} value={kw} onChange={(e) => setKw(e.target.value)} />
        <span className="total">服务总数 <b>{total}</b> 个</span>
        <div className="zd-seg"><span className="on">服务视图</span><Tooltip title="资源视图暂未接入"><span className="off">资源视图</span></Tooltip></div>
      </div>

      <Table<EnvService> className="zd-table" rowKey="service_name" loading={detail.isLoading} dataSource={services} pagination={false}
        columns={[
          { title: "服务名称", dataIndex: "service_name", width: "22%", render: (n, s) => <Link className="zd-svc-link" to={svcLink(s)}><AppstoreOutlined /> {n}</Link> },
          { title: <>状态({running}/{total})</>, width: "16%", render: (_, s) => <span className={`zd-status ${s.status === "Running" ? "" : s.status === "Unstable" ? "warn" : "mute"}`}>{s.status}</span> },
          { title: "镜像", width: "34%", render: (_, s) => s.containers.map((c) => <div key={c.name} style={{ lineHeight: 1.7 }}>{c.image.split("/").pop()}</div>) },
          { title: "服务入口", width: "14%", render: () => "N/A" },
          { title: "操作", render: (_, s) => (
            <span className="zd-icons">
              <Tooltip title="更新服务（暂未接入）"><UploadOutlined className="disabled" /></Tooltip>
              <Tooltip title="重启服务"><ReloadOutlined onClick={() => doRestart(s)} /></Tooltip>
              <Tooltip title={`${NA}：镜像请进入服务详情更新`}><CloudUploadOutlined className="disabled" /></Tooltip>
            </span>) },
        ]} />
    </>
  );
}
