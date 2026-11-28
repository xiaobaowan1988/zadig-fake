import { Alert, Checkbox, Collapse, Input, Select, Space, Switch, Tag, Typography } from "antd";
import type { PresetJob, Registry } from "../api/types";
import { BUILD, DEPLOY, deployCandidates, deployFromJob, registryValue, type BuildSvc, type JobState } from "../lib/jobInputs";
import RepoRefInput from "./RepoRefInput";
import { jobTypeLabel } from "../lib/jobTypes";

interface Props {
  jobs: PresetJob[]
  states: Record<string, JobState>
  onChange: (states: Record<string, JobState>) => void
  /** 项目可用的镜像仓库；为空（无权限/获取失败）时退回手填 */
  registries?: Registry[]
}

const typeLabel = jobTypeLabel;

export default function JobInputsForm({ jobs, states, onChange, registries = [] }: Props) {
  const update = (name: string, st: JobState) => onChange({ ...states, [name]: st });

  return (
    <>
      <Alert type="info" showIcon style={{ marginBottom: 12 }}
        message="未勾选的 job 本次不会执行。已按流水线默认配置预填，可直接执行或按需修改。" />
      <Collapse
        items={jobs.map((job) => {
          const st = states[job.name];
          if (!st) return { key: job.name, label: job.name, children: null };
          return {
            key: job.name,
            label: (
              <Space>
                <Switch size="small" checked={st.enabled} onClick={(_, e) => e.stopPropagation()}
                  onChange={(enabled) => update(job.name, { ...st, enabled } as JobState)} />
                <span>{job.name}</span><Tag>{typeLabel(job.type)}</Tag>
              </Space>
            ),
            children: !st.enabled ? <Typography.Text type="secondary">已跳过</Typography.Text>
              : st.kind === "build" ? <BuildPanel st={st} registries={registries} onChange={(s) => update(job.name, s)} />
              : st.kind === "deploy" ? <DeployPanel job={job} st={st} onChange={(s) => update(job.name, s)} />
              : <GenericPanel st={st} onChange={(s) => update(job.name, s)} />,
          };
        })}
      />
    </>
  );
}

function BuildPanel({ st, registries, onChange }: { st: Extract<JobState, { kind: "build" }>; registries: Registry[]; onChange: (s: JobState) => void }) {
  const setSvc = (i: number, patch: Partial<BuildSvc>) => onChange({ ...st, svcs: st.svcs.map((s, j) => (j === i ? { ...s, ...patch } : s)) });
  return (
    <Space direction="vertical" style={{ width: "100%" }}>
      <Space.Compact style={{ width: "100%" }}>
        <Input style={{ width: 90 }} readOnly value="镜像仓库" />
        {registries.length > 0 ? (
          <Select style={{ flex: 1 }} placeholder="选择镜像仓库" value={st.registry || undefined} onChange={(registry) => onChange({ ...st, registry })}
            options={registries.map((r) => ({ value: registryValue(r), label: `${registryValue(r)}${r.is_default ? "（默认）" : ""}  ·  ${r.provider}` }))} />
        ) : (
          <Input placeholder="该项目没有可用的镜像仓库（需在 Zadig 系统设置里为项目启用），可手填：地址/命名空间" value={st.registry} onChange={(e) => onChange({ ...st, registry: e.target.value })} />
        )}
      </Space.Compact>
      {st.svcs.length === 0 && <Typography.Text type="secondary">该构建 job 没有可选服务。</Typography.Text>}
      {st.svcs.map((s, i) => (
        <div key={`${s.name}/${s.module}`} style={{ border: "1px solid #f0f0f0", borderRadius: 6, padding: 8 }}>
          <Checkbox checked={s.selected} onChange={(e) => setSvc(i, { selected: e.target.checked })}>{s.name} / {s.module}</Checkbox>
          {s.selected && (
            <Space direction="vertical" style={{ width: "100%", marginTop: 8 }}>
              {s.repos.map((r, k) => (
                <div key={k}>
                  <Typography.Text type="secondary">{[r.meta.codehost_name, r.meta.repo_namespace || r.meta.repo_owner, r.meta.repo_name].filter(Boolean).join(" / ")}</Typography.Text>
                  <RepoRefInput value={r.ref} onChange={(ref) => setSvc(i, { repos: s.repos.map((x, y) => (y === k ? { ...x, ref } : x)) })} />
                </div>
              ))}
              {s.kvs.map((kv, k) => {
                const setKV = (value: string) => setSvc(i, { kvs: s.kvs.map((x, y) => (y === k ? { ...x, value } : x)) });
                return (
                  <Space.Compact key={kv.key} style={{ width: "100%" }}>
                    <Input style={{ width: 160 }} readOnly value={kv.key} />
                    {kv.choice_option?.length ? (
                      <Select style={{ flex: 1 }} value={kv.value || undefined} onChange={setKV} options={kv.choice_option.map((o) => ({ value: o, label: o }))} />
                    ) : kv.is_credential ? (
                      <Input.Password style={{ flex: 1 }} placeholder="敏感变量，留空沿用已有值" value={kv.value} onChange={(e) => setKV(e.target.value)} />
                    ) : (
                      <Input style={{ flex: 1 }} value={kv.value} onChange={(e) => setKV(e.target.value)} />
                    )}
                  </Space.Compact>
                );
              })}
            </Space>
          )}
        </div>
      ))}
    </Space>
  );
}

function DeployPanel({ job, st, onChange }: { job: PresetJob; st: Extract<JobState, { kind: "deploy" }>; onChange: (s: JobState) => void }) {
  const envs: string[] = (job.spec?.env_options ?? []).map((e: { env: string }) => e.env);
  const fromJob = deployFromJob(job);
  const cands = deployCandidates(job, st.env);
  const setPick = (key: string, patch: Partial<{ selected: boolean; image: string }>) =>
    onChange({ ...st, picks: { ...st.picks, [key]: { ...(st.picks[key] ?? { selected: false, image: "" }), ...patch } } });
  return (
    <Space direction="vertical" style={{ width: "100%" }}>
      {envs.length ? (
        <Select style={{ width: "100%" }} placeholder="选择环境" value={st.env || undefined} options={envs.map((e) => ({ value: e, label: e }))}
          onChange={(env) => onChange({ ...st, env, picks: {} })} />
      ) : (
        <Space.Compact style={{ width: "100%" }}>
          <Input style={{ width: 90 }} readOnly value="环境" />
          <Input value={st.env} onChange={(e) => onChange({ ...st, env: e.target.value })} />
        </Space.Compact>
      )}
      {fromJob && <Alert type="info" showIcon message={`镜像来自上游 job「${fromJob}」，无需填写，但该 job 必须同时勾选。`} />}
      {cands.length === 0 && <Typography.Text type="secondary">该环境下没有可部署的服务。</Typography.Text>}
      {cands.map((c) => {
        const key = `${c.service}/${c.module}`;
        const pick = st.picks[key];
        return (
          <Space key={key} style={{ width: "100%" }} align="start">
            <Checkbox checked={!!pick?.selected} onChange={(e) => setPick(key, { selected: e.target.checked, image: pick?.image || c.image })} style={{ width: 200 }}>{key}</Checkbox>
            {!fromJob && <Input style={{ width: 340 }} placeholder="镜像，如 registry/ns/app:tag" disabled={!pick?.selected}
              value={pick?.image ?? ""} onChange={(e) => setPick(key, { image: e.target.value })} />}
          </Space>
        );
      })}
    </Space>
  );
}

function GenericPanel({ st, onChange }: { st: Extract<JobState, { kind: "generic" }>; onChange: (s: JobState) => void }) {
  return (
    <>
      <Typography.Paragraph type="secondary">该类型 job 暂无专用表单。留空表示使用默认配置，也可填写 JSON 格式的 parameters。</Typography.Paragraph>
      <Input.TextArea rows={4} value={st.json} onChange={(e) => onChange({ ...st, json: e.target.value })} placeholder="{}" />
    </>
  );
}
