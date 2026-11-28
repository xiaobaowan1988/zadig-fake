import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { EnvBrief, EnvDetail, Registry, RunRequest, ServicePods, Workflow, WorkflowDetail, WorkflowPreset, WorkflowTask } from "./types";

const q = (projectKey: string, extra = "") => `?projectKey=${encodeURIComponent(projectKey)}${extra}`;
const prod = (production: boolean) => (production ? "/production" : "");

/** 测试环境和生产环境在 OpenAPI 里是两个列表，这里合并成一个 */
export const useEnvs = (p: string) =>
  useQuery({
    queryKey: ["envs", p],
    queryFn: async () => {
      const [normal, production] = await Promise.all([
        api<EnvBrief[]>(`/environments${q(p)}`),
        api<EnvBrief[]>(`/environments/production${q(p)}`).catch(() => [] as EnvBrief[]),
      ]);
      return [...(normal ?? []).map((e) => ({ ...e, production: false })), ...(production ?? []).map((e) => ({ ...e, production: true }))];
    },
  });

export const useEnvDetail = (p: string, name: string, production: boolean) =>
  useQuery({
    queryKey: ["env", p, name, production],
    queryFn: () => api<EnvDetail>(`/environments${prod(production)}/${name}${q(p)}`),
    enabled: !!name,
    refetchInterval: 10_000,
  });

export const useServicePods = (p: string, env: string, service: string, production: boolean) =>
  useQuery({
    queryKey: ["pods", p, env, service, production],
    queryFn: () => api<ServicePods>(`/environments${prod(production)}/${env}/service/${service}/pods${q(p)}`),
    refetchInterval: 5_000,
  });

/** 环境里的写操作：成功后刷新环境和 Pod 数据 */
function useEnvMutation<T>(p: string, fn: (v: T) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["pods", p] }); qc.invalidateQueries({ queryKey: ["env", p] }); },
  });
}
export const useScale = (p: string) =>
  useEnvMutation(p, (v: { env: string; service: string; workload: string; type: string; replicas: number }) =>
    api(`/environments/scale`, { method: "POST", json: { project_key: p, env_key: v.env, service_name: v.service, workload_name: v.workload, workload_type: v.type, target_replicas: v.replicas } }));
export const useRestartService = (p: string) =>
  useEnvMutation(p, (v: { env: string; service: string; production: boolean }) =>
    api(`/environments${prod(v.production)}/${v.env}/service/${v.service}/restart${q(p)}`, { method: "POST", json: {} }));
export const useRestartPod = (p: string) =>
  useEnvMutation(p, (v: { env: string; pod: string; production: boolean }) =>
    api(`/environments${prod(v.production)}/${v.env}/pod/${v.pod}/restart${q(p)}`, { method: "POST", json: {} }));
/** 更新容器镜像：服务端按工作负载类型分路由，这里支持 deployment / statefulset */
export const useUpdateImage = (p: string) =>
  useEnvMutation(p, (v: { env: string; service: string; workload: string; workloadType: string; container: string; image: string }) =>
    api(`/environments/image/${v.workloadType.toLowerCase() === "statefulset" ? "statefulset" : "deployment"}/${v.env}`, {
      method: "POST", json: { product_name: p, env_name: v.env, service_name: v.service, name: v.workload, container_name: v.container, image: v.image },
    }));

export const useWorkflows = (p: string) =>
  useQuery({ queryKey: ["workflows", p], queryFn: () => api<{ workflows: Workflow[] }>(`/workflows${q(p)}`) });

export const useWorkflowDetail = (p: string, name: string) =>
  useQuery({ queryKey: ["wf-detail", p, name], queryFn: () => api<WorkflowDetail>(`/workflows/custom/${name}/detail${q(p)}`), staleTime: 60_000 });

export const useWorkflowTasks = (p: string, name: string, pageSize = 20, refetch = 5000) =>
  useQuery({
    queryKey: ["tasks", p, name, pageSize],
    queryFn: () => api<{ total: number; workflow_tasks: WorkflowTask[] }>(`/workflows/custom/${name}/tasks${q(p, `&pageNum=1&pageSize=${pageSize}`)}`),
    refetchInterval: refetch, // 运行中任务靠轮询刷新
  });

export const useWorkflowPreset = (p: string, name: string, enabled: boolean) =>
  useQuery({
    queryKey: ["preset", p, name],
    queryFn: () => api<WorkflowPreset>(`/workflows/custom/${name}/task/preset${q(p)}`),
    enabled,
    staleTime: 0,
    gcTime: 0, // 预设含运行时默认值，每次打开都重新拉取
  });

export const useRegistries = (p: string, enabled: boolean) =>
  useQuery({
    queryKey: ["registries", p],
    queryFn: () => api<Registry[]>(`/system/registry/project${q(p)}`),
    enabled,
    staleTime: 60_000,
    retry: false, // 无权限等失败时直接退回手填，不重试
  });

export function useRunWorkflow(p: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: RunRequest) => api<{ task_id?: number }>(`/workflows/custom/task`, { method: "POST", json: req }),
    onSuccess: (_d, req) => qc.invalidateQueries({ queryKey: ["tasks", p, req.workflow_key] }),
  });
}
