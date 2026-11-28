import type { PresetParam, RunParam } from "../api/types";
import { initRepoRef, repoRefFields, validateRepoRef, type RepoRefState } from "./repoRef";

/** 表单里每个参数的取值（以 params 下标为 key） */
export interface ParamFormValue {
  value?: string
  choice?: string | string[]
  repo?: RepoRefState
}

/** 预设参数 → 表单初始值 */
export function initialValues(params: PresetParam[]): ParamFormValue[] {
  return params.map((p) => {
    if (p.type === "multi-select") return { choice: p.choice_value ?? [] };
    if (p.type === "choice") return { choice: p.value || p.choice_value?.[0] || undefined };
    if (p.type === "repo") return { repo: initRepoRef(p.repo) };
    return { value: p.value ?? "" };
  });
}

/**
 * 表单取值 → 触发请求的 parameters。
 * 服务端：choice 读 `value`（必须在选项内），multi-select 读 `choice_value`；file 类型暂不支持，直接不提交。
 */
export function buildParameters(params: PresetParam[], values: ParamFormValue[]): { parameters: RunParam[]; errors: string[] } {
  const errors: string[] = [];
  const parameters: RunParam[] = [];
  params.forEach((p, i) => {
    const v = values[i] ?? {};
    switch (p.type) {
      case "choice":
        parameters.push({ name: p.name, type: p.type, value: typeof v.choice === "string" ? v.choice : "" });
        break;
      case "multi-select":
        parameters.push({ name: p.name, type: p.type, choice_value: Array.isArray(v.choice) ? v.choice : [] });
        break;
      case "repo": {
        const r = v.repo ?? initRepoRef(p.repo);
        const err = validateRepoRef(r);
        if (err) errors.push(`参数 ${p.name}：${err}`);
        parameters.push({
          name: p.name, type: p.type,
          repo: { codehost_name: p.repo?.codehost_name, repo_namespace: p.repo?.repo_namespace, repo_name: p.repo?.repo_name, ...repoRefFields(r) },
        });
        break;
      }
      case "file":
        break;
      default:
        parameters.push({ name: p.name, type: p.type, value: v.value ?? "" });
    }
  });
  return { parameters, errors };
}
