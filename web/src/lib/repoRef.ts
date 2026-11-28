import type { PresetRepo } from "../api/types";

/** Zadig 要求 分支/PR、Tag、Commit 三种模式互斥（见 validateOpenAPIRepositoryRef） */
export type RefMode = "branch" | "tag" | "commit" | "pr";

export interface RepoRefState { mode: RefMode; branch: string; tag: string; commit: string; prs: string }

export function initRepoRef(r?: PresetRepo): RepoRefState {
  const mode: RefMode = r?.enable_commit || r?.commit_id ? "commit" : r?.tag ? "tag" : r?.prs?.length ? "pr" : "branch";
  return { mode, branch: r?.branch ?? "", tag: r?.tag ?? "", commit: r?.commit_id ?? "", prs: (r?.prs ?? []).join(",") };
}

export function parsePRs(text: string): number[] {
  return text.split(/[,\s]+/).filter(Boolean).map(Number);
}

export function validateRepoRef(s: RepoRefState): string | undefined {
  switch (s.mode) {
    case "branch": return s.branch.trim() ? undefined : "请填写分支";
    case "tag": return s.tag.trim() ? undefined : "请填写 Tag";
    case "commit": return s.commit.trim() ? undefined : "请填写 Commit ID";
    case "pr": {
      if (!s.branch.trim()) return "PR 模式需要填写目标分支";
      const prs = parsePRs(s.prs);
      return prs.length && prs.every((n) => Number.isInteger(n) && n > 0) ? undefined : "PR 编号必须是正整数，多个用逗号分隔";
    }
  }
}

/** 只输出当前模式的字段，保证其余模式为空 */
export function repoRefFields(s: RepoRefState) {
  switch (s.mode) {
    case "branch": return { branch: s.branch.trim(), enable_commit: false };
    case "tag": return { tag: s.tag.trim(), enable_commit: false };
    case "commit": return { commit_id: s.commit.trim(), enable_commit: true };
    case "pr": return { branch: s.branch.trim(), prs: parsePRs(s.prs), enable_commit: false };
  }
}
