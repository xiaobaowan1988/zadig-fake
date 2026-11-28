import { useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { Alert, Button, Dropdown, Input, Modal, Table, Tag, Tooltip, message } from "antd";
import { CloudOutlined, CloudUploadOutlined, DownOutlined, EditOutlined, FileTextOutlined, ReloadOutlined, SearchOutlined, StarOutlined, UploadOutlined, AppstoreOutlined, PlusOutlined } from "@ant-design/icons";
import { useDeleteEnv, useEnvDetail, useEnvs, useRegistries, useRestartService, useShareEnv } from "../api/hooks";
import type { CfgType, EnvService } from "../api/types";
import { ENV_STATUS, fmtTime } from "../lib/format";
import { CreateEnvModal, EnvCfgModal, GlobalVarsModal, ManageServicesModal, RegistryModal } from "../components/EnvModals";
import ResourceView from "../components/ResourceView";
import { OperationLogDrawer, SleepModal } from "../components/EnvExtraModals";

const CFG_TYPES: CfgType[] = ["Ingress", "ConfigMap", "Secret", "PVC"];

/** 与 Zadig 文档「K8s YAML 环境」页面对应：环境 Tab + 基本信息 + 基本操作 + 服务列表 / 资源视图 */
export default function EnvPage({ project }: { project: string }) {
  const { name } = useParams();
  const nav = useNavigate();
  const envs = useEnvs(project);
  const regs = useRegistries(project, true);
  const [kw, setKw] = useState("");
  const [view, setView] = useState<"service" | "resource">("service");
  const [modal, setModal] = useState<null | { k: "vars" } | { k: "registry" } | { k: "manage"; mode: "add" | "update" | "delete"; svc?: string } | { k: "cfg"; type: CfgType } | { k: "create"; production: boolean } | { k: "sleep" } | { k: "oplog" }>(null);
  const restart = useRestartService(project), del = useDeleteEnv(project), share = useShareEnv(project);

  const list = envs.data ?? [];
  const cur = list.find((e) => e.env_key === name) ?? list[0];
  const detail = useEnvDetail(project, cur?.env_key ?? "", !!cur?.production);

  const reg = regs.data?.find((r) => r.registry_id === detail.data?.registry_id);
  const services = useMemo(() => (detail.data?.services ?? []).filter((s) => s.service_name.includes(kw.trim())), [detail.data, kw]);
  const running = (detail.data?.services ?? []).filter((s) => s.status === "Running").length;
  const total = detail.data?.services?.length ?? 0;
  const [stText, stKind] = ENV_STATUS[detail.data?.status ?? ""] ?? [detail.data?.status ?? "-", "mute" as const];

  if (envs.error) return <Alert type="error" message={String(envs.error)} />;
  const createMenu = {
    items: [{ key: "t", label: "测试环境" }, { key: "p", label: "生产环境" }],
    onClick: ({ key }: { key: string }) => setModal({ k: "create", production: key === "p" }),
  };
  const createBtn = <Dropdown menu={createMenu} trigger={["click"]}><Button icon={<PlusOutlined />} style={{ alignSelf: "center", marginRight: 8, borderColor: "#0066ff", color: "#0066ff" }}>新建环境 <DownOutlined /></Button></Dropdown>;
  if (!envs.isLoading && !cur) return (<><div className="zd-envtabs"><span style={{ flex: 1 }} />{createBtn}</div><Alert style={{ marginTop: 16 }} type="info" message="该项目下还没有环境，点击右上角「新建环境」创建" />
    <CreateEnvModal project={project} production={modal?.k === "create" && modal.production} open={modal?.k === "create"} onClose={() => setModal(null)} onCreated={(n) => nav(`/envs/${n}`)} /></>);

  const production = !!cur?.production;
  const svcLink = (s: EnvService) => `/envs/${cur!.env_key}/services/${s.service_name}${production ? "?prod=1" : ""}`;
  const doRestart = (s: EnvService) =>
    restart.mutate({ env: cur!.env_key, service: s.service_name, production }, { onSuccess: () => message.success(`已重启 ${s.service_name}`), onError: (e) => message.error(String(e)) });
  const shared = !!detail.data?.shared;
  const confirmDelete = () => Modal.confirm({
    title: `删除环境 ${cur!.env_key}`, content: "环境删除后不可恢复，其中的服务和资源将一并删除。", okText: "删除", okButtonProps: { danger: true }, cancelText: "取消",
    onOk: () => del.mutateAsync({ env: cur!.env_key, production }).then(() => { message.success("环境已删除"); nav("/envs"); }, (e) => { message.error(String(e)); }),
  });
  const common = { project, env: cur?.env_key ?? "", production, onClose: () => setModal(null) };

  return (
    <>
      <div className="zd-envtabs">
        {list.map((e) => (
          <div key={`${e.production}-${e.env_key}`} className={`zd-envtab ${e.env_key === cur?.env_key ? "active" : ""}`} onClick={() => nav(`/envs/${e.env_key}`)}>
            <CloudOutlined />{e.envName || e.env_key}{e.production && <Tag color="blue" style={{ margin: 0 }}>生产</Tag>}
            <StarOutlined style={{ marginLeft: 36, color: "#c0c4cc" }} />
          </div>
        ))}
        <span style={{ flex: 1 }} />{createBtn}
      </div>

      <div className="zd-card" style={{ marginBottom: 20 }}>
        <div className="zd-info">
          <div className="row"><span className="label">K8s 集群</span>{detail.data?.cluster_id ?? "-"}</div>
          <div className="row"><span className="label">更新时间</span>{fmtTime(detail.data?.update_time, "YYYY-MM-DD HH:mm")}
            <span style={{ flex: 1 }} /><Tooltip title="变更记录"><FileTextOutlined style={{ color: "#0066ff", fontSize: 18, cursor: "pointer" }} onClick={() => setModal({ k: "oplog" })} /></Tooltip></div>
          <div className="row"><span className="label">K8s 命名空间</span>{detail.data?.namespace ?? "-"}</div>
          <div className="row"><span className="label">环境状态</span>{stText}{stKind === "warn" && <Tag color="orange" style={{ marginLeft: 8 }}>{running}/{total}</Tag>}{shared && <Tag color="purple" style={{ marginLeft: 8 }}>自测模式</Tag>}</div>
          <div className="row"><span className="label">镜像仓库</span>{reg ? `${reg.address}/${reg.namespace}` : detail.data?.registry_id ?? "-"}{" "}
            <EditOutlined style={{ marginLeft: 8, color: "#0066ff", cursor: "pointer" }} onClick={() => setModal({ k: "registry" })} /></div>
          <div className="row zd-ops"><span className="label">基本操作</span>
            <Button onClick={() => setModal({ k: "vars" })}>更新全局变量</Button>
            <Dropdown trigger={["click"]} menu={{ items: [{ key: "add", label: "添加服务" }, { key: "update", label: "更新服务" }, { key: "delete", label: "删除服务" }],
              onClick: ({ key }) => setModal({ k: "manage", mode: key as "add" | "update" | "delete" }) }}><Button>管理服务 <DownOutlined /></Button></Dropdown>
            <Dropdown trigger={["click"]} menu={{ items: CFG_TYPES.map((t) => ({ key: t, label: t })), onClick: ({ key }) => setModal({ k: "cfg", type: key as CfgType }) }}><Button>环境配置 <DownOutlined /></Button></Dropdown>
            <Dropdown trigger={["click"]} menu={{ items: [
              { key: "share", label: shared ? "关闭自测模式" : "开启自测模式", disabled: production },
              { key: "sleep", label: "睡眠与唤醒" },
              { key: "del", label: "删除环境", danger: true }],
              onClick: ({ key }) => key === "del" ? confirmDelete() : key === "sleep" ? setModal({ k: "sleep" })
                : key === "share" && share.mutate({ env: cur!.env_key, enable: !shared }, { onSuccess: () => message.success(shared ? "已关闭自测模式" : "已开启自测模式"), onError: (e) => message.error(String(e)) }) }}>
              <Button>更多 <DownOutlined /></Button></Dropdown>
          </div>
        </div>
      </div>

      <div className="zd-toolbar">
        <Input allowClear prefix={<SearchOutlined style={{ color: "#c0c4cc" }} />} placeholder="搜索服务" style={{ width: 340 }} value={kw} onChange={(e) => setKw(e.target.value)} />
        <span className="total">服务总数 <b>{total}</b> 个</span>
        <div className="zd-seg"><span className={view === "service" ? "on" : ""} onClick={() => setView("service")} style={{ cursor: "pointer" }}>服务视图</span>
          <span className={view === "resource" ? "on" : ""} onClick={() => setView("resource")} style={{ cursor: "pointer" }}>资源视图</span></div>
      </div>

      {view === "resource" ? <ResourceView project={project} env={cur!.env_key} production={production} detail={detail.data} /> : (
        <Table<EnvService> className="zd-table" rowKey="service_name" loading={detail.isLoading} dataSource={services} pagination={false}
          columns={[
            { title: "服务名称", dataIndex: "service_name", width: "22%", render: (n, s) => <Link className="zd-svc-link" to={svcLink(s)}><AppstoreOutlined /> {n}</Link> },
            { title: <>状态({running}/{total})</>, width: "16%", render: (_, s) => <span className={`zd-status ${s.status === "Running" ? "" : s.status === "Unstable" ? "warn" : "mute"}`}>{s.status}</span> },
            { title: "镜像", width: "34%", render: (_, s) => s.containers.map((c) => <div key={c.name} style={{ lineHeight: 1.7 }}>{c.image.split("/").pop()}</div>) },
            { title: "服务入口", width: "14%", render: () => "N/A" },
            { title: "操作", render: (_, s) => (
              <span className="zd-icons">
                <Tooltip title="更新服务（变量）"><UploadOutlined onClick={() => setModal({ k: "manage", mode: "update", svc: s.service_name })} /></Tooltip>
                <Tooltip title="重启服务"><ReloadOutlined onClick={() => doRestart(s)} /></Tooltip>
                <Tooltip title="更新镜像（进入服务详情）"><CloudUploadOutlined onClick={() => nav(svcLink(s))} /></Tooltip>
              </span>) },
          ]} />
      )}

      <GlobalVarsModal {...common} open={modal?.k === "vars"} vars={detail.data?.global_variables ?? []} />
      <RegistryModal {...common} open={modal?.k === "registry"} current={detail.data?.registry_id} />
      <ManageServicesModal {...common} open={modal?.k === "manage"} mode={modal?.k === "manage" ? modal.mode : "add"} detail={detail.data} presetService={modal?.k === "manage" ? modal.svc : undefined} />
      <EnvCfgModal {...common} open={modal?.k === "cfg"} type={modal?.k === "cfg" ? modal.type : "ConfigMap"} />
      <CreateEnvModal project={project} production={modal?.k === "create" && modal.production} open={modal?.k === "create"} onClose={() => setModal(null)} onCreated={(n) => nav(`/envs/${n}`)} />
      <SleepModal {...common} open={modal?.k === "sleep"} sleeping={detail.data?.status === "Sleeping"} />
      <OperationLogDrawer {...common} open={modal?.k === "oplog"} />
    </>
  );
}
