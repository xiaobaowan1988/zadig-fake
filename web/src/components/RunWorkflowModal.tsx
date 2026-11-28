import { useEffect, useState } from "react";
import { Alert, Collapse, Form, Input, Modal, Select, Skeleton, Typography, message } from "antd";
import { useRunWorkflow, useWorkflowPreset } from "../api/hooks";
import type { PresetParam } from "../api/types";
import { buildParameters, initialValues, parseInputs, type ParamFormValue } from "../lib/runForm";

interface Props { project: string; workflow: string | null; onClose: () => void }

function ParamField({ p, i }: { p: PresetParam; i: number }) {
  const label = p.description ? `${p.name}（${p.description}）` : p.name;
  switch (p.type) {
    case "text":
      return <Form.Item label={label} name={["params", i, "value"]}><Input.TextArea rows={3} /></Form.Item>;
    case "choice":
      return (
        <Form.Item label={label} name={["params", i, "choice"]}>
          <Select mode={p.is_multi_select ? "multiple" : undefined} allowClear
            options={(p.choice_option ?? []).map((o) => ({ value: o, label: o }))} />
        </Form.Item>
      );
    case "repo": {
      const r = p.repo;
      return (
        <Form.Item label={label} style={{ marginBottom: 0 }}>
          <Typography.Text type="secondary">{[r?.codehost_name, r?.repo_namespace, r?.repo_name].filter(Boolean).join(" / ") || "未配置仓库"}</Typography.Text>
          <Form.Item name={["params", i, "repo", "branch"]} label="分支" style={{ marginTop: 8 }}><Input /></Form.Item>
          <Form.Item name={["params", i, "repo", "tag"]} label="Tag"><Input /></Form.Item>
          <Form.Item name={["params", i, "repo", "commit_id"]} label="Commit ID"><Input /></Form.Item>
        </Form.Item>
      );
    }
    case "string":
      return <Form.Item label={label} name={["params", i, "value"]}><Input /></Form.Item>;
    default:
      return <Alert type="warning" showIcon style={{ marginBottom: 16 }} message={`参数 ${p.name} 的类型 ${p.type} 暂不支持，将按原值提交`} />;
  }
}

export default function RunWorkflowModal({ project, workflow, onClose }: Props) {
  const open = workflow !== null;
  const { data, isLoading, error } = useWorkflowPreset(project, workflow ?? "", open);
  const run = useRunWorkflow(project);
  const [form] = Form.useForm<{ params: ParamFormValue[]; remark?: string; inputs?: string }>();
  const [inputsErr, setInputsErr] = useState<string>();
  const params = data?.params ?? [];

  useEffect(() => {
    if (data) form.setFieldsValue({ params: initialValues(params), remark: "", inputs: "" });
    setInputsErr(undefined);
  }, [data]); // eslint-disable-line react-hooks/exhaustive-deps

  const submit = async () => {
    const v = await form.validateFields();
    let inputs: unknown[];
    try { inputs = parseInputs(v.inputs ?? ""); } catch (e) { setInputsErr(String(e)); return; }
    setInputsErr(undefined);
    run.mutate(
      { project_key: project, workflow_key: workflow!, remark: v.remark, parameters: buildParameters(params, v.params ?? []), inputs },
      { onSuccess: () => { message.success("已触发"); onClose(); }, onError: (e) => message.error(String(e)) },
    );
  };

  const jobs = (data?.stages ?? []).flatMap((s) => (s.jobs ?? []).map((j) => `${s.name}/${j.name}(${j.type})`));

  return (
    <Modal title={`执行流水线 ${workflow ?? ""}`} open={open} onCancel={onClose} onOk={submit} okText="执行"
      confirmLoading={run.isPending} okButtonProps={{ disabled: isLoading || !!error }} destroyOnClose width={640}>
      {error && <Alert type="error" message={String(error)} />}
      {isLoading && <Skeleton active />}
      {data && (
        <Form form={form} layout="vertical">
          {params.length === 0 && <Typography.Paragraph type="secondary">该流水线没有全局参数。</Typography.Paragraph>}
          {params.map((p, i) => <ParamField key={p.name} p={p} i={i} />)}
          <Form.Item label="备注" name="remark"><Input /></Form.Item>
          <Collapse ghost items={[{
            key: "adv", label: "高级：Job inputs（JSON 数组）",
            children: (
              <>
                <Typography.Paragraph type="secondary">
                  各 job 的运行时参数（构建镜像、部署服务等），格式因 job 类型而异，暂以 JSON 填写。留空表示全部使用默认值。
                  {jobs.length > 0 && <><br />本流水线的 job：{jobs.join("、")}</>}
                </Typography.Paragraph>
                <Form.Item name="inputs" validateStatus={inputsErr ? "error" : undefined} help={inputsErr}>
                  <Input.TextArea rows={6} placeholder='[{"job_name":"build","job_type":"zadig-build","parameters":{...}}]' />
                </Form.Item>
              </>
            ),
          }]} />
        </Form>
      )}
    </Modal>
  );
}
