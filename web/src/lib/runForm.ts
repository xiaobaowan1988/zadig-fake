import type { PresetParam, RunParam } from "../api/types";

/** 表单里每个参数的取值（以 params 下标为 key） */
export interface ParamFormValue {
  value?: string
  choice?: string | string[]
  repo?: { branch?: string; tag?: string; commit_id?: string }
}

/** 预设参数 → 表单初始值 */
export function initialValues(params: PresetParam[]): ParamFormValue[] {
  return params.map((p) => {
    if (p.type === "choice") {
      const sel = p.choice_value?.length ? p.choice_value : p.value ? [p.value] : [];
      return { choice: p.is_multi_select ? sel : sel[0] };
    }
    if (p.type === "repo") {
      return { repo: { branch: p.repo?.branch, tag: p.repo?.tag, commit_id: p.repo?.commit_id } };
    }
    return { value: p.value ?? "" };
  });
}

/** 表单取值 → 触发请求的 parameters */
export function buildParameters(params: PresetParam[], values: ParamFormValue[]): RunParam[] {
  return params.map((p, i) => {
    const v = values[i] ?? {};
    switch (p.type) {
      case "choice": {
        const c = v.choice;
        return { name: p.name, type: p.type, choice_value: Array.isArray(c) ? c : c ? [c] : [] };
      }
      case "repo": {
        const r = v.repo ?? {};
        return {
          name: p.name, type: p.type,
          repo: {
            codehost_name: p.repo?.codehost_name, repo_namespace: p.repo?.repo_namespace, repo_name: p.repo?.repo_name,
            branch: r.branch || undefined, tag: r.tag || undefined,
            commit_id: r.commit_id || undefined, enable_commit: !!r.commit_id,
          },
        };
      }
      default:
        return { name: p.name, type: p.type, value: v.value ?? "" };
    }
  });
}

/** 解析“高级：job inputs”文本框；空串视为 []，必须是数组 */
export function parseInputs(text: string): unknown[] {
  if (!text.trim()) return [];
  const v = JSON.parse(text);
  if (!Array.isArray(v)) throw new Error("inputs 必须是 JSON 数组");
  return v;
}
