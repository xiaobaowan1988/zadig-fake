import { useServicePods } from "../api/hooks";
import type { EnvService } from "../api/types";

const short = (img: string) => img.split("/").pop();

/**
 * 服务的当前镜像。真实 Zadig 的环境详情里 containers 常常是空数组，所以没有时改从 Pod 里取（Pod 里的才是运行中的镜像）。
 */
export default function ServiceImages({ project, env, production, svc }: { project: string; env: string; production: boolean; svc: EnvService }) {
  const has = (svc.containers ?? []).length > 0;
  const pods = useServicePods(project, env, svc.service_name, production, !has);
  const images = has ? svc.containers.map((c) => c.image) : Array.from(new Set((pods.data?.pods ?? []).flatMap((p) => p.images)));
  if (!images.length) return <span style={{ color: "#c0c4cc" }}>{has || !pods.isLoading ? "-" : "…"}</span>;
  return <>{images.map((i) => <div key={i} style={{ lineHeight: 1.7 }}>{short(i)}</div>)}</>;
}
