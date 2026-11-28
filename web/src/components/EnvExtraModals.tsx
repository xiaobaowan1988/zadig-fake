import { useEffect, useState } from "react";
import { Alert, Button, Checkbox, Drawer, Form, Input, Modal, Space, Switch, Table, Tag, Typography, message } from "antd";
import { useDeleteEnv, useEnvSleep, useOperationLogs, useSaveSleepCron, useSleepCron, type SleepCron } from "../api/hooks";
import { fmtTime } from "../lib/format";

const fail = (e: unknown) => message.error(String(e));
/** 标准 5 段 cron 表达式（分 时 日 月 周）的粗校验 */
const CRON = /^(\S+\s+){4}\S+$/;

/** 睡眠与唤醒：立即睡眠/唤醒 + 定时睡眠/唤醒（cron） */
export function SleepModal({ project, env, production, sleeping, open, onClose }: { project: string; env: string; production: boolean; sleeping: boolean; open: boolean; onClose: () => void }) {
  const sleep = useEnvSleep(project);
  const cron = useSleepCron(project, env, production, open);
  const save = useSaveSleepCron(project);
  const [draft, setDraft] = useState<SleepCron>({ sleep_cron_enable: false, sleep_cron: "", awake_cron_enable: false, awake_cron: "" });
  useEffect(() => { if (cron.data) setDraft(cron.data); }, [cron.data]);

  const bad = (draft.sleep_cron_enable && !CRON.test(draft.sleep_cron.trim())) || (draft.awake_cron_enable && !CRON.test(draft.awake_cron.trim()));
  return (
    <Modal title={`睡眠与唤醒 · ${env}`} open={open} onCancel={onClose} footer={null} destroyOnHidden width={560}>
      <Typography.Paragraph type="secondary">将环境睡眠可节省环境占用的云资源成本，唤醒后服务恢复运行。</Typography.Paragraph>
      <Space style={{ marginBottom: 16 }}>
        <span>当前状态：</span><Tag color={sleeping ? "default" : "green"}>{sleeping ? "已睡眠" : "运行中"}</Tag>
        <Button type="primary" danger={!sleeping} loading={sleep.isPending}
          onClick={() => sleep.mutate({ env, production, sleep: !sleeping }, { onSuccess: () => { message.success(sleeping ? "已唤醒" : "已睡眠"); onClose(); }, onError: fail })}>
          {sleeping ? "立即唤醒" : "立即睡眠"}</Button>
      </Space>
      <Form layout="vertical">
        <Form.Item label={<Space>定时睡眠<Switch size="small" checked={draft.sleep_cron_enable} onChange={(v) => setDraft({ ...draft, sleep_cron_enable: v })} /></Space>}
          validateStatus={draft.sleep_cron_enable && !CRON.test(draft.sleep_cron.trim()) ? "error" : undefined} help="Cron 表达式：分 时 日 月 周，如 0 22 * * *（每天 22:00）">
          <Input disabled={!draft.sleep_cron_enable} value={draft.sleep_cron} onChange={(e) => setDraft({ ...draft, sleep_cron: e.target.value })} />
        </Form.Item>
        <Form.Item label={<Space>定时唤醒<Switch size="small" checked={draft.awake_cron_enable} onChange={(v) => setDraft({ ...draft, awake_cron_enable: v })} /></Space>}
          validateStatus={draft.awake_cron_enable && !CRON.test(draft.awake_cron.trim()) ? "error" : undefined} help="如 0 8 * * 1-5（工作日 08:00）">
          <Input disabled={!draft.awake_cron_enable} value={draft.awake_cron} onChange={(e) => setDraft({ ...draft, awake_cron: e.target.value })} />
        </Form.Item>
        <Button loading={save.isPending} disabled={bad || cron.isLoading}
          onClick={() => save.mutate({ env, production, cron: { ...draft, sleep_cron: draft.sleep_cron.trim(), awake_cron: draft.awake_cron.trim() } }, { onSuccess: () => message.success("定时策略已保存"), onError: fail })}>保存定时策略</Button>
      </Form>
    </Modal>
  );
}

/** 变更记录：环境的操作日志 */
export function OperationLogDrawer({ project, env, production, open, onClose }: { project: string; env: string; production: boolean; open: boolean; onClose: () => void }) {
  const [page, setPage] = useState(1);
  useEffect(() => { if (open) setPage(1); }, [open, env]);
  const logs = useOperationLogs(project, env, production, page, open);
  return (
    <Drawer title={`变更记录 · ${env}`} open={open} onClose={onClose} width={760} destroyOnHidden>
      <Table size="small" rowKey={(r, i) => r.id ?? String(i)} loading={logs.isLoading} dataSource={logs.data?.operation_logs ?? []}
        locale={{ emptyText: logs.error ? String(logs.error) : "暂无变更记录" }}
        pagination={{ current: page, pageSize: 20, total: logs.data?.total ?? 0, onChange: setPage, showSizeChanger: false }}
        columns={[
          { title: "时间", dataIndex: "created_at", width: 160, render: (t) => fmtTime(t, "YYYY-MM-DD HH:mm:ss") },
          { title: "操作人", dataIndex: "username", width: 110 },
          { title: "操作", render: (_, r) => `${r.method}${r.function ? " · " + r.function : ""}` },
          { title: "对象", dataIndex: "name", width: 120 },
          { title: "结果", dataIndex: "status", width: 80, render: (s: number) => <Tag color={s >= 200 && s < 300 ? "green" : s ? "red" : "default"}>{s || "-"}</Tag> },
        ]} />
    </Drawer>
  );
}

/** 删除环境：可选是否同时删除集群里的资源（对应服务端的 isDelete 参数） */
export function DeleteEnvModal({ project, env, production, open, onClose, onDeleted }: { project: string; env: string; production: boolean; open: boolean; onClose: () => void; onDeleted: () => void }) {
  const del = useDeleteEnv(project);
  const [deleteResources, setDeleteResources] = useState(true);
  useEffect(() => { if (open) setDeleteResources(true); }, [open]);
  return (
    <Modal title={`删除环境 ${env}`} open={open} onCancel={onClose} okText="删除" okButtonProps={{ danger: true }} confirmLoading={del.isPending} destroyOnHidden
      onOk={() => del.mutate({ env, production, deleteResources }, { onSuccess: () => { message.success("环境已删除"); onClose(); onDeleted(); }, onError: fail })}>
      <Alert type="warning" showIcon style={{ marginBottom: 12 }} message="环境删除后不可恢复。" />
      <Checkbox checked={deleteResources} onChange={(e) => setDeleteResources(e.target.checked)}>同时删除 K8s 集群中该环境的资源（命名空间及其中的服务）</Checkbox>
    </Modal>
  );
}
