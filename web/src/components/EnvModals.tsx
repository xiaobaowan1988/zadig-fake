import { useEffect, useState } from "react";
import { Alert, Button, Checkbox, Form, Input, Modal, Popconfirm, Radio, Select, Space, Table, Typography, message } from "antd";
import { useAddEnvServices, useClusters, useCreateEnv, useCreateEnvCfg, useDeleteEnvCfg, useDeleteEnvServices, useEnvCfgs, useRegistries, useServiceCatalog, useUpdateEnvInfo, useUpdateGlobalVars, useUpdateServiceVars, fetchEnvCfg } from "../api/hooks";
import type { CfgType, EnvDetail, Kv } from "../api/types";
import { fmtTime } from "../lib/format";
import KvEditor from "./KvEditor";

const fail = (e: unknown) => message.error(String(e));

interface Base { project: string; env: string; production: boolean; open: boolean; onClose: () => void }

/** 更新全局变量 */
export function GlobalVarsModal({ project, env, production, open, onClose, vars }: Base & { vars: Kv[] }) {
  const [draft, setDraft] = useState<Kv[]>([]);
  const upd = useUpdateGlobalVars(project);
  useEffect(() => { if (open) setDraft(vars.map((v) => ({ ...v }))); }, [open]); // eslint-disable-line react-hooks/exhaustive-deps
  const save = () => {
    if (draft.some((v) => !v.key.trim())) return message.error("变量名不能为空");
    if (new Set(draft.map((v) => v.key)).size !== draft.length) return message.error("变量名不能重复");
    upd.mutate({ env, production, vars: draft }, { onSuccess: () => { message.success("全局变量已更新"); onClose(); }, onError: fail });
  };
  return (
    <Modal title={`更新全局变量 · ${env}`} open={open} onCancel={onClose} onOk={save} okText="更新" confirmLoading={upd.isPending} destroyOnHidden width={640}>
      <Typography.Paragraph type="secondary">全局变量用于在多个服务间共享配置，更新后引用它的服务会按新值重新部署。</Typography.Paragraph>
      <KvEditor value={draft} onChange={setDraft} />
    </Modal>
  );
}

/** 修改环境使用的镜像仓库 */
export function RegistryModal({ project, env, production, open, onClose, current }: Base & { current?: string }) {
  const regs = useRegistries(project, open);
  const [id, setId] = useState<string>();
  const upd = useUpdateEnvInfo(project);
  useEffect(() => { if (open) setId(current); }, [open, current]);
  return (
    <Modal title="修改镜像仓库" open={open} onCancel={onClose} okText="保存" confirmLoading={upd.isPending} okButtonProps={{ disabled: !id || id === current }}
      onOk={() => upd.mutate({ env, production, registryId: id }, { onSuccess: () => { message.success("镜像仓库已更新"); onClose(); }, onError: fail })}>
      <Typography.Paragraph type="secondary">使用工作流构建部署服务、修改服务镜像时，都会使用这里指定的镜像仓库。</Typography.Paragraph>
      <Select style={{ width: "100%" }} value={id} onChange={setId} loading={regs.isLoading}
        options={(regs.data ?? []).map((r) => ({ value: r.registry_id, label: `${r.address}/${r.namespace}${r.is_default ? "（默认）" : ""}` }))} />
    </Modal>
  );
}

type ManageMode = "add" | "update" | "delete";
const MANAGE_TITLE: Record<ManageMode, string> = { add: "添加服务", update: "更新服务", delete: "删除服务" };

/** 管理服务：添加 / 更新（变量）/ 删除 */
export function ManageServicesModal({ project, env, production, open, onClose, mode, detail, presetService }: Base & { mode: ManageMode; detail?: EnvDetail; presetService?: string }) {
  const catalog = useServiceCatalog(project, open && mode === "add");
  const add = useAddEnvServices(project), del = useDeleteEnvServices(project), upd = useUpdateServiceVars(project);
  const inEnv = (detail?.services ?? []).map((s) => s.service_name);
  const [picked, setPicked] = useState<string[]>([]);
  const [keep, setKeep] = useState(false);
  const [svc, setSvc] = useState<string>();
  const [vars, setVars] = useState<Kv[]>([]);
  useEffect(() => { if (open) { setPicked([]); setKeep(false); setSvc(presetService ?? inEnv[0]); } }, [open, mode]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { setVars((detail?.services.find((s) => s.service_name === svc)?.variable_kvs ?? []).map((v) => ({ ...v }))); }, [svc, detail, open]);

  const done = (t: string) => ({ onSuccess: () => { message.success(t); onClose(); }, onError: fail });
  const submit = () => {
    if (mode === "add") add.mutate({ env, production, services: picked }, done(`已添加 ${picked.length} 个服务`));
    else if (mode === "delete") del.mutate({ env, production, services: picked, keepResource: keep }, done(`已删除 ${picked.length} 个服务`));
    else if (svc) upd.mutate({ env, production, service: svc, vars }, done(`已更新 ${svc}`));
  };
  const ready = mode === "update" ? !!svc : picked.length > 0;
  const options = mode === "add"
    ? (catalog.data ?? []).filter((s) => !inEnv.includes(s.service_name)).map((s) => ({ value: s.service_name, label: s.service_name }))
    : inEnv.map((n) => ({ value: n, label: n }));

  return (
    <Modal title={`${MANAGE_TITLE[mode]} · ${env}`} open={open} onCancel={onClose} onOk={submit} destroyOnHidden width={640}
      okText={MANAGE_TITLE[mode].slice(0, 2)} okButtonProps={{ disabled: !ready, danger: mode === "delete" }} confirmLoading={add.isPending || del.isPending || upd.isPending}>
      {mode === "add" && <Typography.Paragraph type="secondary">要添加的服务需要事先在「服务」中定义。已在环境中的服务不会出现在列表里。</Typography.Paragraph>}
      {mode === "update" ? (
        <Space direction="vertical" style={{ width: "100%" }}>
          <Select style={{ width: "100%" }} placeholder="选择要更新的服务" value={svc} onChange={setSvc} options={options} />
          <Typography.Text type="secondary">服务变量（修改后服务会按新值重新部署）</Typography.Text>
          <KvEditor value={vars} onChange={setVars} readOnlyKeys />
        </Space>
      ) : (
        <Space direction="vertical" style={{ width: "100%" }}>
          <Select mode="multiple" style={{ width: "100%" }} placeholder={mode === "add" ? "选择要添加的服务" : "选择要删除的服务"} value={picked} onChange={setPicked} options={options}
            loading={catalog.isLoading} notFoundContent={mode === "add" ? "没有可添加的服务" : "环境中没有服务"} />
          {mode === "delete" && <>
            <Checkbox checked={keep} onChange={(e) => setKeep(e.target.checked)}>仅从环境中移除，保留 K8s 集群里已部署的资源</Checkbox>
            <Alert type="warning" showIcon message="删除后服务将不再由 Zadig 管理，此操作不可恢复。" />
          </>}
        </Space>
      )}
    </Modal>
  );
}

const CFG_HINT: Record<CfgType, string> = {
  Ingress: "为环境配置 Ingress，对外暴露服务", ConfigMap: "为环境配置 ConfigMap；服务引用的 ConfigMap 变更后会触发重启",
  Secret: "为环境配置 Secret，用于存放敏感信息", PVC: "为环境配置 PersistentVolumeClaim 存储资源",
};
const CFG_TEMPLATE: Record<CfgType, (n: string) => string> = {
  ConfigMap: (n) => `apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: ${n}\ndata:\n  key: value\n`,
  Secret: (n) => `apiVersion: v1\nkind: Secret\nmetadata:\n  name: ${n}\ntype: Opaque\nstringData:\n  key: value\n`,
  Ingress: (n) => `apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata:\n  name: ${n}\nspec:\n  rules: []\n`,
  PVC: (n) => `apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: ${n}\nspec:\n  accessModes: [ReadWriteOnce]\n  resources:\n    requests:\n      storage: 1Gi\n`,
};

/** 环境配置：按类型列出 / 查看 / 新建 / 删除 */
export function EnvCfgModal({ project, env, production, open, onClose, type }: Base & { type: CfgType }) {
  const list = useEnvCfgs(project, env, production, type, open);
  const create = useCreateEnvCfg(project), del = useDeleteEnvCfg(project);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState(""), [yaml, setYaml] = useState("");
  const [view, setView] = useState<{ name: string; yaml: string } | null>(null);
  useEffect(() => { if (open) { setCreating(false); setView(null); } }, [open]);
  useEffect(() => { if (creating) { setName(""); setYaml(CFG_TEMPLATE[type]("")); } }, [creating, type]);

  const show = async (n: string) => {
    try { const d = await fetchEnvCfg(project, env, production, type, n); setView({ name: n, yaml: d.yaml_data ?? "" }); } catch (e) { fail(e); }
  };
  return (
    <Modal title={view ? `${type} · ${view.name}` : `${type} · ${env}`} open={open} onCancel={onClose} footer={null} destroyOnHidden width={720}>
      {view ? (
        <>
          {/* 在同一个弹窗里切换到详情，不再叠加第二层弹窗（嵌套弹窗按 Esc 会一起关闭） */}
          <pre style={{ background: "#f5f7fa", padding: 12, maxHeight: 420, overflow: "auto", margin: 0 }}>{view.yaml}</pre>
          <Button style={{ marginTop: 12 }} onClick={() => setView(null)}>返回列表</Button>
        </>
      ) : (<>
      <Typography.Paragraph type="secondary">{CFG_HINT[type]}</Typography.Paragraph>
      {creating ? (
        <Form layout="vertical">
          <Form.Item label="名称" required><Input value={name} onChange={(e) => { setName(e.target.value); setYaml(yaml.replace(/(name: ).*$/m, `$1${e.target.value}`)); }} /></Form.Item>
          <Form.Item label="YAML" required><Input.TextArea rows={10} value={yaml} onChange={(e) => setYaml(e.target.value)} style={{ fontFamily: "monospace" }} /></Form.Item>
          <Space>
            <Button type="primary" loading={create.isPending} disabled={!name.trim() || !yaml.trim()}
              onClick={() => create.mutate({ env, production, type, name: name.trim(), yaml }, { onSuccess: () => { message.success("已创建"); setCreating(false); }, onError: fail })}>创建</Button>
            <Button onClick={() => setCreating(false)}>取消</Button>
          </Space>
        </Form>
      ) : (
        <>
          <Table size="small" rowKey="name" loading={list.isLoading} dataSource={list.data ?? []} pagination={false} locale={{ emptyText: `暂无 ${type}` }}
            columns={[
              { title: "名称", dataIndex: "name" },
              { title: "更新人", dataIndex: "update_by" },
              { title: "更新时间", dataIndex: "update_time", render: (t) => fmtTime(t) },
              { title: "操作", render: (_, c) => (
                <Space>
                  <a onClick={() => show(c.name)}>查看</a>
                  <Popconfirm title={`确认删除 ${c.name}？`} okButtonProps={{ danger: true }} disabled={production}
                    onConfirm={() => del.mutate({ env, production, type, name: c.name }, { onSuccess: () => message.success("已删除"), onError: fail })}>
                    <a style={{ color: production ? "#c0c4cc" : "#f56c6c" }}>删除</a></Popconfirm>
                </Space>) },
            ]} />
          <Button type="primary" style={{ marginTop: 12 }} onClick={() => setCreating(true)} disabled={production}>＋ 新建 {type}</Button>
        </>
      )}
      </>)}
    </Modal>
  );
}

/** 新建环境（测试 / 生产） */
export function CreateEnvModal({ project, production, open, onClose, onCreated }: { project: string; production: boolean; open: boolean; onClose: () => void; onCreated: (name: string) => void }) {
  const clusters = useClusters(project, open), regs = useRegistries(project, open), catalog = useServiceCatalog(project, open);
  const create = useCreateEnv(project);
  const [form] = Form.useForm();
  const [vars, setVars] = useState<Kv[]>([]);
  useEffect(() => { if (open) { form.resetFields(); setVars([]); } }, [open]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!open) return;
    const reg = regs.data?.find((r) => r.is_default) ?? regs.data?.[0];
    if (reg && !form.getFieldValue("registry")) form.setFieldValue("registry", reg.registry_id);
    if (catalog.data && !form.getFieldValue("services")) form.setFieldValue("services", production ? [] : catalog.data.map((s) => s.service_name)); // 文档：默认选中项目下所有服务
  }, [open, regs.data, catalog.data]); // eslint-disable-line react-hooks/exhaustive-deps

  const submit = async () => {
    const v = await form.validateFields();
    create.mutate({ production, env: v.name, alias: v.alias, clusterId: v.cluster, namespace: v.namespace, registryId: v.registry, deployMode: v.deployMode, services: v.services ?? [], vars: vars.filter((k) => k.key.trim()) },
      { onSuccess: () => { message.success("环境创建成功"); onCreated(v.name); onClose(); }, onError: fail });
  };
  return (
    <Modal title={production ? "新建生产环境" : "新建测试环境"} open={open} onCancel={onClose} onOk={submit} okText="创建" confirmLoading={create.isPending} destroyOnHidden width={680}>
      <Form form={form} layout="vertical" initialValues={{ mode: "new" }}>
        <Form.Item label="环境名称" name="name" rules={[{ required: true, message: "请输入环境名称" }, { pattern: /^[a-z0-9-]+$/, message: "仅支持小写字母、数字和中划线" }]}>
          <Input placeholder="如 dev、pre-release" onChange={(e) => !form.isFieldTouched("namespace") && form.setFieldValue("namespace", `${project}-env-${e.target.value}`)} />
        </Form.Item>
        {production && <Form.Item label="别名" name="alias"><Input placeholder="用于在环境列表页显示，非必填" /></Form.Item>}
        {!production && <Form.Item label="创建方式" name="mode"><Radio.Group options={[{ value: "new", label: "新建" }, { value: "copy", label: "复制", disabled: true }, { value: "rollback", label: "回溯", disabled: true }]} /></Form.Item>}
        <Form.Item label="K8s 集群" name="cluster" rules={[{ required: true, message: "请选择集群" }]}>
          <Select loading={clusters.isLoading} options={(clusters.data ?? []).filter((c) => !!c.production === production || !production).map((c) => ({ value: c.cluster_id, label: c.name }))}
            notFoundContent={clusters.isError ? "获取集群列表失败（可能没有权限）" : "暂无可用集群"} />
        </Form.Item>
        <Form.Item label="K8s 命名空间" name="namespace" rules={[{ required: true, message: "请输入命名空间" }]}><Input /></Form.Item>
        <Form.Item label="镜像仓库" name="registry" rules={[{ required: true, message: "请选择镜像仓库" }]}>
          <Select loading={regs.isLoading} options={(regs.data ?? []).map((r) => ({ value: r.registry_id, label: `${r.address}/${r.namespace}${r.is_default ? "（默认）" : ""}` }))} />
        </Form.Item>
        <Form.Item label="部署方式" name="deployMode" initialValue="">
          <Radio.Group options={[{ value: "", label: "直接部署" }, { value: "argocd", label: "Argo CD（GitOps）" }]} />
        </Form.Item>
        <Form.Item label="服务选择" name="services"><Select mode="multiple" loading={catalog.isLoading} options={(catalog.data ?? []).map((s) => ({ value: s.service_name, label: s.service_name }))} /></Form.Item>
        <Form.Item label="全局变量"><KvEditor value={vars} onChange={setVars} /></Form.Item>
      </Form>
    </Modal>
  );
}
