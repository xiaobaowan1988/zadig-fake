import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { Env, EnvDetail, Registry, RunRequest, Workflow, WorkflowPreset, WorkflowTask } from "./types";

const q = (projectKey: string, extra = "") => `?projectKey=${encodeURIComponent(projectKey)}${extra}`;

export const useEnvs = (p: string) =>
  useQuery({ queryKey: ["envs", p], queryFn: () => api<Env[]>(`/environments${q(p)}`) });

export const useEnv = (p: string, name: string) =>
  useQuery({ queryKey: ["env", p, name], queryFn: () => api<EnvDetail>(`/environments/${name}${q(p)}`) });

export const useWorkflows = (p: string) =>
  useQuery({ queryKey: ["workflows", p], queryFn: () => api<{ workflows: Workflow[] }>(`/workflows${q(p)}`) });

export const useWorkflowTasks = (p: string, name: string) =>
  useQuery({
    queryKey: ["tasks", p, name],
    queryFn: () => api<{ workflowTasks: WorkflowTask[] }>(`/workflows/custom/${name}/tasks${q(p, "&pageNum=1&pageSize=20")}`),
    refetchInterval: 5000, // 运行中任务靠轮询刷新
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
    mutationFn: (req: RunRequest) => api<{ task_id?: number; taskID?: number }>(`/workflows/custom/task`, { method: "POST", json: req }),
    onSuccess: (_d, req) => qc.invalidateQueries({ queryKey: ["tasks", p, req.workflow_key] }),
  });
}
