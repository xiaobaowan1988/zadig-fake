import { useMemo, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { Alert, Button, Input, Modal, Table, Tag, Tooltip, message } from "antd";
import { DownOutlined, EditOutlined, ExportOutlined, CloudDownloadOutlined, LinkOutlined, ReloadOutlined, CodeOutlined, FileTextOutlined } from "@ant-design/icons";
import { DEBUG_CONTAINER, fetchServiceYaml, useStartDebug, useRestartPod, useRestartService, useScale, useServicePods, useUpdateImage } from "../api/hooks";
import type { PodInfo } from "../api/types";
import { age } from "../lib/format";
import { EnvCfgModal } from "../components/EnvModals";
import { EventsModal, LogsDrawer, downloadText } from "../components/ServiceModals";
import TerminalModal from "../components/Terminal";



interface Workload { name: string; type: string; pods: PodInfo[] }

/** 与 Zadig 文档「服务详情」页面对应：基本信息 / 基本操作 / 服务实例（副本数、重启、镜像更新）/ 实例与容器 */
export default function ServiceDetail({ project }: { project: string }) {
  const { name: env = "", service = "" } = useParams();
  const [sp] = useSearchParams();
  const production = sp.get("prod") === "1"; // 生产服务只读（文档：查看生产服务时只允许做读操作）
  const pods = useServicePods(project, env, service, production);
  const startDebug = useStartDebug(project);
  const [debugStarted, setDebugStarted] = useState<Set<string>>(new Set()); // 本次已启动调试容器的 Pod：Pod 接口未必回显临时容器，这里本地补一行
  const [term, setTerm] = useState<{ pod: string; container: string } | null>(null);
  const scale = useScale(project), restartSvc = useRestartService(project), restartPod = useRestartPod(project), updImg = useUpdateImage(project);
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set()); // 默认全部展开，用户手动收起的记在这里
  const [events, setEvents] = useState<{ type: string; name: string } | null>(null);
  const [logs, setLogs] = useState<{ pod: string; container: string } | null>(null);
  const [cfgOpen, setCfgOpen] = useState(false);
  const [edit, setEdit] = useState<{ w: Workload; container: string; image: string } | null>(null);

  const workloads = useMemo<Workload[]>(() => {
    const m = new Map<string, Workload>();
    for (const p of pods.data?.pods ?? []) {
      const k = `${p.workload_type}/${p.workload_name}`;
      if (!m.has(k)) m.set(k, { name: p.workload_name, type: p.workload_type, pods: [] });
      m.get(k)!.pods.push(p);
    }
    return [...m.values()];
  }, [pods.data]);

  const ok = (t: string) => ({ onSuccess: () => message.success(t), onError: (e: unknown) => message.error(String(e)) });
  const setReplicas = (w: Workload, replicas: number) =>
    scale.mutate({ env, service, workload: w.name, type: w.type, replicas }, ok(`${w.name} 副本数已调整为 ${replicas}`));

  if (pods.error) return <Alert type="error" message={String(pods.error)} />;

  return (
    <>
      <div className="zd-sec" style={{ marginTop: 0 }}>基本信息</div>
      <div className="zd-kv"><div><span className="label">外网访问</span>无</div><div><span className="label">内网访问</span>{service}</div></div>

      <div className="zd-sec">基本操作</div>
      <div className="zd-ops">
        <Button icon={<ExportOutlined />} onClick={() => setCfgOpen(true)}>配置管理</Button>{" "}
        <Button icon={<CloudDownloadOutlined />} onClick={() => fetchServiceYaml(project, env, production, service).then((y) => downloadText(`${service}.yaml`, y), (e) => message.error(String(e)))}>Yaml 导出</Button>{" "}
        <Link to="/services"><Button icon={<LinkOutlined />}>服务管理</Button></Link>
      </div>

      <div className="zd-sec">服务实例<span className="spacer" />
        <Button type="link" icon={<ReloadOutlined />} onClick={() => pods.refetch()}>刷新</Button></div>

      <Table<Workload> className="zd-table" rowKey={(w) => `${w.type}/${w.name}`} loading={pods.isLoading} dataSource={workloads} pagination={false}
        expandable={{
          expandedRowKeys: workloads.map((w) => `${w.type}/${w.name}`).filter((k) => !collapsed.has(k)),
          onExpand: (open, w) => setCollapsed((c) => { const n = new Set(c); const k = `${w.type}/${w.name}`; open ? n.delete(k) : n.add(k); return n; }),
          expandIcon: ({ expanded, onExpand, record }) => <DownOutlined rotate={expanded ? 180 : 0} onClick={(e) => onExpand(record, e)} style={{ cursor: "pointer", color: "#909399" }} />,
          expandedRowRender: (w) => w.pods.map((p) => <PodBlock key={p.pod_name} pod={p} readonly={production}
            onRestart={() => restartPod.mutate({ env, pod: p.pod_name, production }, ok(`已重启 ${p.pod_name}`))}
            onEvents={() => setEvents({ type: "Pod", name: p.pod_name })} onLogs={(container) => setLogs({ pod: p.pod_name, container })}
            onExec={(container) => setTerm({ pod: p.pod_name, container })}
            onDebug={() => startDebug.mutate({ env, production, pod: p.pod_name, targetContainer: p.containers[p.containers.length - 1]?.name ?? "" },
              { onSuccess: () => { setDebugStarted((d) => new Set(d).add(p.pod_name)); message.success("调试容器已启动，可在下方登录 zadig-debug"); }, onError: (e) => message.error(String(e)) })}
            debugging={startDebug.isPending} debugStarted={debugStarted.has(p.pod_name)} />),
          columnTitle: "详情", columnWidth: 90,
        }}
        columns={[
          { title: "名称", width: "16%", render: (_, w) => w.name },
          { title: "镜像", render: (_, w) => w.pods[0]?.containers.map((c, i) => (
            <div key={c.name} style={{ lineHeight: 2 }}><b>{c.name}</b> {w.pods[0].images[i]?.split("/").pop()}{" "}
              <Tooltip title={production ? "生产服务只读" : "更新镜像"}>
                <Button shape="circle" size="small" icon={<EditOutlined />} disabled={production} style={{ marginLeft: 6 }}
                  onClick={() => setEdit({ w, container: c.name, image: w.pods[0].images[i] ?? "" })} /></Tooltip></div>)) },
          { title: "副本数量", width: 190, render: (_, w) => (
            <span className="zd-stepper">
              <button disabled={production || w.pods.length <= 0 || scale.isPending} onClick={() => setReplicas(w, w.pods.length - 1)}>−</button>
              <span>{w.pods.length}</span>
              <button disabled={production || scale.isPending} onClick={() => setReplicas(w, w.pods.length + 1)}>＋</button>
            </span>) },
          { title: "操作", width: 260, render: () => (
            <><Button disabled={production} loading={restartSvc.isPending} style={{ marginRight: 8 }}
              onClick={() => restartSvc.mutate({ env, service, production }, ok(`已重启 ${service}`))}>重启实例</Button>
              <Button onClick={() => setEvents({ type: workloads[0]?.type ?? "Deployment", name: service })}>查看事件</Button></>) },
          Table.EXPAND_COLUMN,
        ]} />

      <EventsModal project={project} env={env} production={production} type={events?.type ?? ""} name={events?.name ?? ""} open={!!events} onClose={() => setEvents(null)} />
      <LogsDrawer project={project} env={env} pod={logs?.pod ?? ""} container={logs?.container ?? ""} open={!!logs} onClose={() => setLogs(null)} />
      <TerminalModal target={term ? { project, env, production, ...term } : null} onClose={() => setTerm(null)} />
      <EnvCfgModal project={project} env={env} production={production} open={cfgOpen} onClose={() => setCfgOpen(false)} type="ConfigMap" />

      <Modal title={`更新镜像：${edit?.container ?? ""}`} open={!!edit} onCancel={() => setEdit(null)} okText="更新" confirmLoading={updImg.isPending}
        onOk={() => edit && updImg.mutate({ env, service, workload: edit.w.name, workloadType: edit.w.type, container: edit.container, image: edit.image.trim() },
          { onSuccess: () => { message.success("镜像已更新，容器将重启"); setEdit(null); }, onError: (e) => message.error(String(e)) })}>
        <p style={{ color: "#909399" }}>新镜像生效后，容器会自动拉取并重启。</p>
        <Input value={edit?.image} onChange={(e) => edit && setEdit({ ...edit, image: e.target.value })} placeholder="registry/ns/app:tag" />
      </Modal>
    </>
  );
}

function PodBlock({ pod, readonly, onRestart, onEvents, onLogs, onExec, onDebug, debugging, debugStarted }: { pod: PodInfo; readonly: boolean; onRestart: () => void; onEvents: () => void; onLogs: (container: string) => void; onExec: (container: string) => void; onDebug: () => void; debugging: boolean; debugStarted: boolean }) {
  const containers = [...pod.containers, ...(debugStarted && !pod.containers.some((c) => c.name === DEBUG_CONTAINER) ? [{ name: DEBUG_CONTAINER }] : [])];
  const hasDebug = containers.some((c) => c.name === DEBUG_CONTAINER);
  return (
    <>
      <div className="zd-pod">
        <div><div>实例名称: {pod.pod_name}</div><div>实例 IP: {pod.ip}</div><div>健康探测: {pod.pod_ready && pod.containers_ready ? "ready" : "not ready"}</div></div>
        <div><div>运行时长: {age(pod.create_time)}</div><div>状态: {pod.status}</div></div>
        <div className="act">
          <Tooltip title={readonly ? "生产服务只读" : hasDebug ? "调试容器已启动" : "在 Pod 里启动 zadig-debug 调试容器（需要 K8s ≥ 1.23）"}>
            <span><Button disabled={readonly || hasDebug} loading={debugging} onClick={onDebug}>启动调试容器 <Tag color="blue" style={{ marginInlineEnd: 0 }}>alpha</Tag></Button></span></Tooltip>
          <Button disabled={readonly} onClick={onRestart}>重启</Button>
          <Button onClick={onEvents}>查看事件</Button>
        </div>
      </div>
      {containers.map((c, i) => (
        <div key={c.name} className="zd-pod ctr">
          <div><div>容器名称: {c.name}</div><div>当前镜像: {(pod.images[i] ?? (c.name === DEBUG_CONTAINER ? "zadig-debug" : "")).split("/").pop()}</div></div>
          <div><div>状态: {pod.pod_ready ? "running" : "waiting"}</div></div>
          <div className="act">
            <Button icon={<CodeOutlined />} onClick={() => onExec(c.name)}>调试</Button>
            <Button icon={<FileTextOutlined />} onClick={() => onLogs(c.name)}>实时日志</Button>
          </div>
        </div>
      ))}
    </>
  );
}
