import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { Env, EnvDetail, Workflow, WorkflowTask } from "./types";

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

export function useRunWorkflow(p: string) {
  const qc = useQueryClient();
  return useMutation({
    // 真实接口需要 inputs 参数，应先取 task/preset 渲染表单，这里是最简占位
    mutationFn: (workflowName: string) =>
      api(`/workflows/custom/task`, { method: "POST", json: { projectKey: p, workflowName, inputs: [] } }),
    onSuccess: (_d, name) => qc.invalidateQueries({ queryKey: ["tasks", p, name] }),
  });
}
