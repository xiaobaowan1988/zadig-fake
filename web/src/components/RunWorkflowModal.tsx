import { useEffect, useState } from "react";
import { Alert, Divider, Form, Input, Modal, Select, Skeleton, Typography, message } from "antd";
import { useRegistries, useRunWorkflow, useWorkflowPreset } from "../api/hooks";
import type { PresetParam } from "../api/types";
import { buildAllInputs, initJobState, type JobState } from "../lib/jobInputs";
import { buildParameters, initialValues, type ParamFormValue } from "../lib/runForm";
import JobInputsForm from "./JobInputsForm";
import RepoRefInput from "./RepoRefInput";

interface Props { project: string; workflow: string | null; onClose: () => void }

function ParamField({ p, i }: { p: PresetParam; i: number }) {
  const label = p.description ? `${p.name}（${p.description}）` : p.name;
  switch (p.type) {
    case "text":
      return <Form.Item label={label} name={["params", i, "value"]}><Input.TextArea rows={3} /></Form.Item>;
    case "choice":
    case "multi-select":
      return (
        <Form.Item label={label} name={["params", i, "choice"]}>
          <Select mode={p.type === "multi-select" ? "multiple" : undefined} allowClear
            options={(p.choice_option ?? []).map((o) => ({ value: o, label: o }))} />
        </Form.Item>
      );
    case "repo": {
      const r = p.repo;
      return (
        <Form.Item label={label}>
          <Typography.Text type="secondary">{[r?.codehost_name, r?.repo_namespace, r?.repo_name].filter(Boolean).join(" / ") || "未配置仓库"}</Typography.Text>
          <Form.Item name={["params", i, "repo"]} noStyle><RepoRefInput /></Form.Item>
        </Form.Item>
      );
    }
    case "file":
      return <Alert type="warning" showIcon style={{ marginBottom: 16 }} message={`参数 ${p.name} 是文件类型，暂不支持，本次不会提交该参数`} />;
    case "string":
      return <Form.Item label={label} name={["params", i, "value"]}><Input /></Form.Item>;
    default:
      return <Alert type="warning" showIcon style={{ marginBottom: 16 }} message={`参数 ${p.name} 的类型 ${p.type} 暂不支持，将按原值提交`} />;
  }
}

export default function RunWorkflowModal({ project, workflow, onClose }: Props) {
  const open = workflow !== null;
  const { data, isLoading, error } = useWorkflowPreset(project, workflow ?? "", open);
  const hasBuild = (data?.stages ?? []).some((st) => (st.jobs ?? []).some((j) => j.type === "zadig-build"));
  const regs = useRegistries(project, open && hasBuild);
  const regsReady = !hasBuild || !regs.isLoading; // 仓库列表加载结束（成功或失败）后再初始化，避免覆盖用户输入
  const run = useRunWorkflow(project);
  const [form] = Form.useForm<{ params: ParamFormValue[]; remark?: string }>();
  const [jobStates, setJobStates] = useState<Record<string, JobState>>({});
  const [errors, setErrors] = useState<string[]>([]);
  const params = data?.params ?? [];
  const jobs = (data?.stages ?? []).flatMap((s) => s.jobs ?? []);

  useEffect(() => {
    if (!data || !regsReady) return;
    form.setFieldsValue({ params: initialValues(params), remark: "" });
    setJobStates(Object.fromEntries(jobs.map((j) => [j.name, initJobState(j, regs.data ?? [])])));
    setErrors([]);
  }, [data, regsReady]); // eslint-disable-line react-hooks/exhaustive-deps

  const submit = async () => {
    const v = await form.validateFields();
    const p = buildParameters(params, v.params ?? []);
    const j = buildAllInputs(jobs, jobStates);
    const all = [...p.errors, ...j.errors];
    setErrors(all);
    if (all.length) return;
    run.mutate(
      { project_key: project, workflow_key: workflow!, remark: v.remark, parameters: p.parameters, inputs: j.inputs },
      { onSuccess: () => { message.success("已触发"); onClose(); }, onError: (e) => message.error(String(e)) },
    );
  };

  return (
    <Modal title={`执行流水线 ${workflow ?? ""}`} open={open} onCancel={onClose} onOk={submit} okText="执行"
      confirmLoading={run.isPending} okButtonProps={{ disabled: isLoading || !!error }} destroyOnHidden width={760}>
      {error && <Alert type="error" message={String(error)} />}
      {(isLoading || (data && !regsReady)) && <Skeleton active />}
      {data && regsReady && (
        <Form form={form} layout="vertical">
          {params.length === 0 && <Typography.Paragraph type="secondary">该流水线没有全局参数。</Typography.Paragraph>}
          {params.map((p, i) => <ParamField key={p.name} p={p} i={i} />)}
          <Form.Item label="备注" name="remark"><Input /></Form.Item>
          {jobs.length > 0 && <Divider orientation="left" plain>Job 配置</Divider>}
        </Form>
      )}
      {data && regsReady && jobs.length > 0 && <JobInputsForm jobs={jobs} states={jobStates} onChange={setJobStates} registries={regs.data ?? []} />}
      {errors.length > 0 && <Alert type="error" showIcon style={{ marginTop: 12 }} message="请先修正以下问题" description={<ul style={{ margin: 0, paddingLeft: 18 }}>{errors.map((e) => <li key={e}>{e}</li>)}</ul>} />}
    </Modal>
  );
}
