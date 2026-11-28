import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Alert, Button, Card, Checkbox, Input, Select, Skeleton, Space, Switch, Typography, message } from "antd";
import { ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined, PlusOutlined } from "@ant-design/icons";
import { useSaveWorkflow, useWorkflowDetail } from "../api/hooks";
import type { EditJob, EditParam } from "../api/types";
import { JOB_TYPES } from "../lib/jobTypes";

/** 编辑态：保留原始 job 对象里编辑器不认识的字段（run_policy、error_policy 等），保存时合并回去 */
interface JobDraft { raw: EditJob; name: string; type: string; specText: string }
interface StageDraft { name: string; parallel: boolean; jobs: JobDraft[] }

const move = <T,>(a: T[], i: number, d: number): T[] => {
  const j = i + d; if (j < 0 || j >= a.length) return a;
  const n = [...a]; [n[i], n[j]] = [n[j], n[i]]; return n;
};
const newJob = (): JobDraft => ({ raw: { name: "", type: "zadig-build", spec: {} }, name: "", type: "zadig-build", specText: "{}" });

/** 新建 / 编辑工作流：基本信息、全局参数、阶段与任务。任务的 spec 因类型而异，用 JSON 编辑 */
export default function WorkflowEditor({ project }: { project: string }) {
  const { name } = useParams();
  const isNew = !name;
  const nav = useNavigate();
  const detail = useWorkflowDetail(project, name ?? "");
  const save = useSaveWorkflow(project);
  const [key, setKey] = useState(""), [displayName, setDisplayName] = useState(""), [desc, setDesc] = useState("");
  const [params, setParams] = useState<EditParam[]>([]);
  // 并发运行：基础版只接受 -1（允许并发）或 1（串行），其它值是专业版的并发数量。0 / 缺省按 1 处理，否则服务端会拒绝
  const [limit, setLimit] = useState(1);
  const [stages, setStages] = useState<StageDraft[]>([{ name: "构建", parallel: false, jobs: [] }]);
  const [errors, setErrors] = useState<string[]>([]);

  useEffect(() => {
    const d = detail.data; if (isNew || !d) return;
    setKey(d.workflow_key); setDisplayName(d.workflow_name); setDesc(d.description ?? ""); setLimit(d.concurrency_limit ? d.concurrency_limit : 1); setParams((d.params ?? []).map((p) => ({ ...p })));
    setStages((d.stages ?? []).map((s) => ({ name: s.name, parallel: !!s.parallel, jobs: (s.jobs ?? []).map((j) => ({ raw: j, name: j.name, type: j.type, specText: JSON.stringify(j.spec ?? {}, null, 2) })) })));
  }, [detail.data, isNew]);

  const setStage = (i: number, p: Partial<StageDraft>) => setStages((a) => a.map((s, j) => (j === i ? { ...s, ...p } : s)));
  const setJob = (si: number, ji: number, p: Partial<JobDraft>) => setStage(si, { jobs: stages[si].jobs.map((j, k) => (k === ji ? { ...j, ...p } : j)) });

  const submit = () => {
    const errs: string[] = [];
    if (isNew && !/^[a-z0-9-]+$/.test(key)) errs.push("工作流标识仅支持小写字母、数字和中划线");
    if (!displayName.trim()) errs.push("请填写工作流名称");
    if (!stages.length) errs.push("至少需要一个阶段");
    const stageNames = new Set<string>(), jobNames = new Set<string>();
    const outStages = stages.map((s, si) => {
      if (!s.name.trim()) errs.push(`第 ${si + 1} 个阶段缺少名称`);
      if (stageNames.has(s.name)) errs.push(`阶段名称重复：${s.name}`); stageNames.add(s.name);
      return {
        name: s.name.trim(), parallel: s.parallel,
        jobs: s.jobs.map((j) => {
          if (!j.name.trim()) errs.push(`阶段「${s.name}」里有任务缺少名称`);
          if (jobNames.has(j.name)) errs.push(`任务名称重复：${j.name}`); jobNames.add(j.name);
          let spec: unknown = {};
          try { spec = JSON.parse(j.specText || "{}"); } catch { errs.push(`任务「${j.name || "?"}」的 spec 不是合法 JSON`); }
          return { ...j.raw, name: j.name.trim(), type: j.type, spec };
        }),
      };
    });
    const ps = params.filter((p) => p.name.trim());
    if (new Set(ps.map((p) => p.name)).size !== ps.length) errs.push("全局参数名称重复");
    setErrors(errs); if (errs.length) return;
    save.mutate({ key, displayName: displayName.trim(), description: desc, params: ps, stages: outStages, isNew, concurrencyLimit: limit },
      { onSuccess: () => { message.success(isNew ? "工作流已创建" : "工作流已保存"); nav("/workflows"); }, onError: (e) => message.error(String(e)) });
  };

  if (!isNew && detail.isLoading) return <Skeleton active />;
  if (!isNew && detail.error) return <Alert type="error" message={String(detail.error)} />;

  return (
    <Space direction="vertical" size={16} style={{ width: "100%" }}>
      <Card title="基本信息">
        <Space direction="vertical" style={{ width: "100%" }}>
          <Space.Compact style={{ width: "100%" }}><Input readOnly style={{ width: 110 }} value="工作流名称" /><Input value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="支持中文，项目内唯一" /></Space.Compact>
          <Space.Compact style={{ width: "100%" }}><Input readOnly style={{ width: 110 }} value="工作流标识" /><Input value={key} disabled={!isNew} onChange={(e) => setKey(e.target.value)} placeholder="小写字母、数字、中划线；创建后不可修改" /></Space.Compact>
          <Input.TextArea rows={2} value={desc} onChange={(e) => setDesc(e.target.value)} placeholder="描述" />
          <Space>
            <span>并发运行</span>
            <Switch checked={limit !== 1} onChange={(on) => setLimit(on ? -1 : 1)} />
            <Typography.Text type="secondary">{limit > 1 ? `当前并发上限 ${limit}（专业版设置）` : limit === -1 ? "同一工作流的多个任务可以同时运行" : "关闭时同一工作流的任务排队串行执行"}</Typography.Text>
          </Space>
        </Space>
      </Card>

      <Card title="全局参数" extra={<Button size="small" icon={<PlusOutlined />} onClick={() => setParams([...params, { name: "", type: "string", value: "" }])}>添加参数</Button>}>
        {params.length === 0 && <Typography.Text type="secondary">暂无全局参数；执行工作流时可在弹窗里填写。</Typography.Text>}
        <Space direction="vertical" style={{ width: "100%" }}>
          {params.map((p, i) => (
            <Space.Compact key={i} style={{ width: "100%" }}>
              <Input style={{ width: 200 }} placeholder="参数名" value={p.name} onChange={(e) => setParams(params.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} />
              <Select style={{ width: 120 }} value={p.type} onChange={(type) => setParams(params.map((x, j) => (j === i ? { ...x, type } : x)))}
                options={[{ value: "string", label: "字符串" }, { value: "text", label: "多行文本" }, { value: "choice", label: "枚举" }]} />
              {p.type === "choice" && <Input style={{ width: 240 }} placeholder="可选值，逗号分隔" value={(p.choice_option ?? []).join(",")}
                onChange={(e) => setParams(params.map((x, j) => (j === i ? { ...x, choice_option: e.target.value.split(",").map((s) => s.trim()).filter(Boolean) } : x)))} />}
              <Input placeholder="默认值" value={p.value} onChange={(e) => setParams(params.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)))} />
              <Button icon={<DeleteOutlined />} onClick={() => setParams(params.filter((_, j) => j !== i))} />
            </Space.Compact>
          ))}
        </Space>
      </Card>

      {stages.map((s, si) => (
        <Card key={si} title={<Space><span>阶段 {si + 1}</span><Input style={{ width: 200 }} value={s.name} onChange={(e) => setStage(si, { name: e.target.value })} placeholder="阶段名称" />
          <Checkbox checked={s.parallel} onChange={(e) => setStage(si, { parallel: e.target.checked })}>任务并行执行</Checkbox></Space>}
          extra={<Space><Button size="small" icon={<ArrowUpOutlined />} disabled={si === 0} onClick={() => setStages(move(stages, si, -1))} />
            <Button size="small" icon={<ArrowDownOutlined />} disabled={si === stages.length - 1} onClick={() => setStages(move(stages, si, 1))} />
            <Button size="small" danger icon={<DeleteOutlined />} onClick={() => setStages(stages.filter((_, j) => j !== si))} /></Space>}>
          <Space direction="vertical" style={{ width: "100%" }}>
            {s.jobs.length === 0 && <Typography.Text type="secondary">该阶段还没有任务</Typography.Text>}
            {s.jobs.map((j, ji) => (
              <Card key={ji} size="small" type="inner" title={<Space><Input style={{ width: 180 }} value={j.name} placeholder="任务名称" onChange={(e) => setJob(si, ji, { name: e.target.value })} />
                <Select style={{ width: 200 }} value={j.type} showSearch optionFilterProp="label" onChange={(type) => setJob(si, ji, { type })}
                  options={Array.from(new Set(JOB_TYPES.map((t) => t.group))).map((g) => ({ label: g, options: JOB_TYPES.filter((t) => t.group === g).map((t) => ({ value: t.value, label: t.label })) }))} /></Space>}
                extra={<Space><Button size="small" icon={<ArrowUpOutlined />} disabled={ji === 0} onClick={() => setStage(si, { jobs: move(s.jobs, ji, -1) })} />
                  <Button size="small" icon={<ArrowDownOutlined />} disabled={ji === s.jobs.length - 1} onClick={() => setStage(si, { jobs: move(s.jobs, ji, 1) })} />
                  <Button size="small" danger icon={<DeleteOutlined />} onClick={() => setStage(si, { jobs: s.jobs.filter((_, k) => k !== ji) })} /></Space>}>
                <Typography.Text type="secondary">任务配置（spec，JSON）。字段因任务类型而异，可先在 Zadig 里配置一个同类型任务作参考。</Typography.Text>
                <Input.TextArea rows={5} value={j.specText} onChange={(e) => setJob(si, ji, { specText: e.target.value })} style={{ fontFamily: "monospace", marginTop: 6 }} />
              </Card>
            ))}
            <Button type="dashed" icon={<PlusOutlined />} onClick={() => setStage(si, { jobs: [...s.jobs, newJob()] })}>添加任务</Button>
          </Space>
        </Card>
      ))}
      <Button icon={<PlusOutlined />} onClick={() => setStages([...stages, { name: "", parallel: false, jobs: [] }])}>添加阶段</Button>

      {errors.length > 0 && <Alert type="error" showIcon message="请先修正以下问题" description={<ul style={{ margin: 0, paddingLeft: 18 }}>{errors.map((e) => <li key={e}>{e}</li>)}</ul>} />}
      <Space><Button type="primary" loading={save.isPending} onClick={submit}>保存</Button><Button onClick={() => nav("/workflows")}>取消</Button></Space>
    </Space>
  );
}
