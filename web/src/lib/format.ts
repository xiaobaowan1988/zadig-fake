import dayjs from "dayjs";

export const fmtTime = (sec?: number, f = "YYYY-MM-DD HH:mm") => (sec ? dayjs.unix(sec).format(f) : "-");

/** 运行时长，如 4d / 3h / 12m */
export function age(sec?: number): string {
  if (!sec) return "-";
  const s = Math.max(0, Math.floor(Date.now() / 1000) - sec);
  if (s >= 86400) return `${Math.floor(s / 86400)}d`;
  if (s >= 3600) return `${Math.floor(s / 3600)}h`;
  return `${Math.max(1, Math.floor(s / 60))}m`;
}

/** 耗时，如 26.7s / 3m 12s */
export function duration(seconds: number): string {
  if (seconds < 60) return `${seconds.toFixed(1)}s`;
  const m = Math.floor(seconds / 60);
  return `${m}m ${Math.round(seconds - m * 60)}s`;
}

export type StatusKind = "ok" | "warn" | "bad" | "mute";

/**
 * 环境状态（真实 Zadig 的取值：success / failed / creating / updating / deleting / unknown，以及 Unstable / Sleeping），
 * 中文名取自文档：创建中/更新中/删除中/正在运行/运行不稳定。统一按小写匹配。
 */
const ENV_STATUS: Record<string, [string, StatusKind]> = {
  success: ["正在运行", "ok"], running: ["正在运行", "ok"], unstable: ["运行不稳定", "warn"], creating: ["创建中", "mute"],
  updating: ["更新中", "mute"], deleting: ["删除中", "mute"], failed: ["异常", "bad"], error: ["异常", "bad"], sleeping: ["已睡眠", "mute"], unknown: ["未知", "mute"],
};
export const envStatus = (s?: string): [string, StatusKind] => ENV_STATUS[(s ?? "").toLowerCase()] ?? [s || "-", "mute"];
export const isSleeping = (s?: string) => (s ?? "").toLowerCase() === "sleeping";

/** 服务状态：环境详情里是小写的 running，Pod 接口里是 Running，统一忽略大小写 */
export const isRunning = (s?: string) => (s ?? "").toLowerCase() === "running";
export const svcStatusClass = (s?: string) => (isRunning(s) ? "" : (s ?? "").toLowerCase() === "unstable" ? "warn" : "mute");
