import type { JobInput, PresetJob, Registry } from "../api/types";
import { initRepoRef, repoRefFields, validateRepoRef, type RepoRefState } from "./repoRef";

/* eslint-disable @typescript-eslint/no-explicit-any */

export interface BuildKV { key: string; value: string; type?: string; is_credential?: boolean; choice_option?: string[]; description?: string }
export interface BuildRepo { meta: any; ref: RepoRefState }
export interface BuildSvc { name: string; module: string; selected: boolean; repos: BuildRepo[]; kvs: BuildKV[] }

export type JobState =
  | { kind: "build"; enabled: boolean; registry: string; svcs: BuildSvc[] }
  | { kind: "deploy"; enabled: boolean; env: string; picks: Record<string, { selected: boolean; image: string }> }
  | { kind: "generic"; enabled: boolean; json: string };

export const BUILD = "zadig-build";
export const DEPLOY = "zadig-deploy";
const svcKey = (s: string, m: string) => `${s}/${m}`;

/** 构建 job 的 registry 入参格式：地址/命名空间（服务端按此字符串匹配） */
export const registryValue = (r: Registry) => `${r.address}/${r.namespace}`;

/** 默认选中：job 配置里的仓库 → 项目默认仓库 → 唯一的仓库；都没有就留空让用户选 */
export function defaultRegistry(registryId: string | undefined, regs: Registry[] = []): string {
  const hit = regs.find((r) => r.registry_id === registryId) ?? regs.find((r) => r.is_default) ?? (regs.length === 1 ? regs[0] : undefined);
  return hit ? registryValue(hit) : "";
}

export function initJobState(job: PresetJob, registries: Registry[] = []): JobState {
  const spec = job.spec ?? {};
  const enabled = !job.skipped;

  if (job.type === BUILD) {
    // 真实预设里 service_and_builds（本次运行已选）常为空，工作流里配置的默认服务在 default_service_and_builds
    const defs: any[] = spec.service_and_builds?.length ? spec.service_and_builds : spec.default_service_and_builds ?? [];
    const defMap = new Map(defs.map((d) => [svcKey(d.service_name, d.service_module), d]));
    const opts: any[] = spec.service_and_builds_options?.length ? spec.service_and_builds_options : defs;
    const svcs = opts.map((o): BuildSvc => {
      const d = defMap.get(svcKey(o.service_name, o.service_module));
      const src = d ?? o;
      return {
        name: o.service_name, module: o.service_module, selected: !!d,
        repos: (src.repos ?? []).map((r: any) => ({ meta: r, ref: initRepoRef(r) })),
        kvs: (src.key_vals ?? []).map((kv: any) => ({
          key: kv.key, value: kv.value ?? "", type: kv.type, is_credential: kv.is_credential, choice_option: kv.choice_option, description: kv.description,
        })),
      };
    });
    return { kind: "build", enabled, registry: defaultRegistry(spec.docker_registry_id, registries), svcs };
  }

  if (job.type === DEPLOY) {
    const picks: Record<string, { selected: boolean; image: string }> = {};
    for (const s of spec.services ?? []) for (const m of s.modules ?? []) picks[svcKey(s.service_name, m.service_module)] = { selected: true, image: m.image ?? "" };
    return { kind: "deploy", enabled, env: spec.env || spec.env_options?.[0]?.env || "", picks };
  }

  return { kind: "generic", enabled, json: "" };
}

export interface DeployCandidate { service: string; module: string; image: string }

/** 部署 job 在指定环境下可选的服务组件；没有 env_options 时退回到预设里已配置的服务 */
export function deployCandidates(job: PresetJob, env: string): DeployCandidate[] {
  const spec = job.spec ?? {};
  const opt = (spec.env_options ?? []).find((e: any) => e.env === env);
  const services: any[] = opt?.services ?? spec.services ?? [];
  return services.flatMap((s) => (s.modules ?? []).map((m: any) => ({ service: s.service_name, module: m.service_module, image: m.image ?? "" })));
}

export const deployFromJob = (job: PresetJob): string | undefined =>
  job.spec?.source === "fromjob" ? job.spec.origin_job_name || job.spec.job_name || undefined : undefined;

export function buildJobInput(job: PresetJob, st: JobState): { input?: JobInput; errors: string[] } {
  const errors: string[] = [];
  const err = (m: string) => errors.push(`${job.name}：${m}`);
  let parameters: unknown;

  if (st.kind === "build") {
    const picked = st.svcs.filter((s) => s.selected);
    if (!st.registry.trim()) err("请填写镜像仓库（格式：地址/命名空间）");
    if (!picked.length) err("至少选择一个服务");
    parameters = {
      registry: st.registry.trim(),
      service_list: picked.map((s) => ({
        service_name: s.name, service_module: s.module,
        repo_info: s.repos.map((r) => {
          const e = validateRepoRef(r.ref);
          if (e) err(`${s.name}/${s.module} ${r.meta.repo_name ?? ""}：${e}`);
          return {
            codehost_name: r.meta.codehost_name, repo_namespace: r.meta.repo_namespace || r.meta.repo_owner, repo_name: r.meta.repo_name,
            remote_name: r.meta.remote_name, checkout_path: r.meta.checkout_path, submodules: r.meta.submodules, ...repoRefFields(r.ref),
          };
        }),
        // 敏感变量预设里是空值，没填就不提交，避免把已有值覆盖成空
        inputs: s.kvs.filter((kv) => !(kv.is_credential && kv.value === ""))
          .map((kv) => ({ key: kv.key, value: kv.value, type: kv.type, is_credential: kv.is_credential })),
      })),
    };
  } else if (st.kind === "deploy") {
    const fromJob = !!deployFromJob(job);
    if (!st.env) err("请选择环境");
    const picked = deployCandidates(job, st.env).filter((c) => st.picks[svcKey(c.service, c.module)]?.selected);
    if (!picked.length) err("至少选择一个服务");
    parameters = {
      env_name: st.env,
      service_list: picked.map((c) => {
        const image = st.picks[svcKey(c.service, c.module)].image.trim();
        if (!fromJob && !image) err(`${c.service}/${c.module} 请填写镜像`);
        return { service_name: c.service, service_module: c.module, image_name: fromJob ? "" : image, update_config: false };
      }),
    };
  } else {
    try { parameters = st.json.trim() ? JSON.parse(st.json) : {}; } catch (e) { err(`JSON 无效：${String(e)}`); }
  }
  return errors.length ? { errors } : { input: { job_name: job.name, job_type: job.type, parameters }, errors };
}

/**
 * 汇总所有 job 的 inputs。注意服务端语义：没有提供 input 的 job 会被整体跳过，
 * 所以这里只为勾选的 job 生成 input；并检查 fromjob 部署所引用的构建 job 必须被勾选。
 */
export function buildAllInputs(jobs: PresetJob[], states: Record<string, JobState>): { inputs: JobInput[]; errors: string[] } {
  const inputs: JobInput[] = [];
  const errors: string[] = [];
  for (const job of jobs) {
    const st = states[job.name];
    if (!st?.enabled) continue;
    const r = buildJobInput(job, st);
    errors.push(...r.errors);
    if (r.input) inputs.push(r.input);
    const src = job.type === DEPLOY ? deployFromJob(job) : undefined;
    if (src && !states[src]?.enabled) errors.push(`${job.name}：镜像来自上游 job「${src}」，请同时勾选该 job`);
  }
  return { inputs, errors };
}
