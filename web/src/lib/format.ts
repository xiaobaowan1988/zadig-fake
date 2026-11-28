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

/** 环境状态的中文（文档：创建中/更新中/删除中/正在运行/运行不稳定） */
export const ENV_STATUS: Record<string, [string, "ok" | "warn" | "bad" | "mute"]> = {
  Running: ["正在运行", "ok"], Unstable: ["运行不稳定", "warn"], Creating: ["创建中", "mute"], Updating: ["更新中", "mute"],
  Deleting: ["删除中", "mute"], Sleeping: ["已睡眠", "mute"], Error: ["异常", "bad"], Unknown: ["未知", "mute"],
};
