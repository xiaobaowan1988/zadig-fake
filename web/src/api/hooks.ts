import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { BuildBrief, CfgType, EnvBrief, EnvCfgBrief, EnvCfgDetail, EnvDetail, Kv, KubeEvent, Registry, ReleaseBrief, RunRequest, ServiceBrief, ServicePods, TaskDetail, Workflow, WorkflowDetailFull, WorkflowPreset, WorkflowTask, WorkflowView } from "./types";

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

export const useServicePods = (p: string, env: string, service: string, production: boolean, enabled = true) =>
  useQuery({
    enabled,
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
  useQuery({ queryKey: ["wf-detail", p, name], queryFn: () => api<WorkflowDetailFull>(`/workflows/custom/${name}/detail${q(p)}`), staleTime: 60_000, enabled: !!name });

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

export interface Cluster { cluster_id: string; name: string; production: boolean; local?: boolean; status?: string }
/** GET /openapi/system/cluster；响应是否为数组未核实，兼容 {clusters} */
export const useClusters = (p: string, enabled: boolean) =>
  useQuery({
    queryKey: ["clusters", p],
    queryFn: async () => { const r = await api<Cluster[] | { clusters?: Cluster[] }>(`/system/cluster?projectName=${encodeURIComponent(p)}`); return Array.isArray(r) ? r : r.clusters ?? []; },
    enabled, staleTime: 60_000, retry: false,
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

/* ---------------- 环境：管理类写操作（成功后刷新环境相关数据） ---------------- */
function useEnvWrite<T>(p: string, fn: (v: T) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => { for (const k of ["envs", "env", "pods", "cfgs"]) qc.invalidateQueries({ queryKey: [k, p] }); },
  });
}
export const useUpdateGlobalVars = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; vars: Kv[] }) =>
    api(`/environments${prod(v.production)}/${v.env}/variable${q(p)}`, { method: "PUT", json: { global_variables: v.vars } }));
/** 改镜像仓库 / 别名（PUT /environments/:name，body: registry_id、env_name） */
export const useUpdateEnvInfo = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; registryId?: string; alias?: string }) =>
    api(`/environments${prod(v.production)}/${v.env}${q(p)}`, { method: "PUT", json: { registry_id: v.registryId, env_name: v.alias } }));
export function useDeleteEnv(p: string) {
  const qc = useQueryClient();
  return useMutation({
    // isDelete 是服务端必填的布尔查询参数：true 同时删除集群里的命名空间和资源，false 只从 Zadig 里移除
    mutationFn: (v: { env: string; production: boolean; deleteResources: boolean }) => api(`/environments${prod(v.production)}/${v.env}${q(p, `&isDelete=${v.deleteResources}`)}`, { method: "DELETE", json: {} }),
    // 环境已不存在：只刷新列表，不刷新它的详情（否则会再请求一次得到 404）
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["envs", p] }); },
  });
}
export const useCreateEnv = (p: string) =>
  useEnvWrite(p, (v: { production: boolean; env: string; alias?: string; clusterId: string; namespace: string; registryId: string; services: string[]; vars: Kv[]; deployMode?: string }) =>
    api(`/environments${prod(v.production)}${q(p)}`, {
      method: "POST",
      json: { production: v.production, project_key: p, env_key: v.env, env_name: v.alias, cluster_id: v.clusterId, namespace: v.namespace, registry_id: v.registryId, deploy_mode: v.deployMode || undefined, global_variables: v.vars, services: v.services.map((s) => ({ service_name: s })) },
    }));
export const useAddEnvServices = (p: string) =>
  useEnvWrite(p, (v: { env: string; production?: boolean; services: string[] }) =>
    api(`/environments${prod(!!v.production)}/service/yaml${q(p)}`, { method: "POST", json: { env_key: v.env, service_list: v.services.map((s) => ({ service_name: s })) } }));
export const useDeleteEnvServices = (p: string) =>
  useEnvWrite(p, (v: { env: string; production?: boolean; services: string[]; keepResource: boolean }) =>
    api(`/environments${prod(!!v.production)}/service/yaml${q(p)}`, { method: "DELETE", json: { env_key: v.env, service_names: v.services, not_delete_resource: v.keepResource } }));
export const useUpdateServiceVars = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; service: string; vars: Kv[] }) =>
    api(`/environments${prod(v.production)}/${v.env}/services${q(p)}`, { method: "PUT", json: { service_list: [{ service_name: v.service, variable_kvs: v.vars }] } }));
export const useShareEnv = (p: string) =>
  useEnvWrite(p, (v: { env: string; enable: boolean }) => api(`/environments/${v.env}/share/enable${q(p)}`, { method: v.enable ? "POST" : "DELETE", json: {} }));

export const useServiceCatalog = (p: string, enabled = true) =>
  useQuery({ queryKey: ["catalog", p], queryFn: () => api<ServiceBrief[]>(`/service/yaml/services${q(p)}`), enabled, staleTime: 30_000 });

/* ---------------- 环境配置 ---------------- */
export const useEnvCfgs = (p: string, env: string, production: boolean, type?: CfgType, enabled = true) =>
  useQuery({
    queryKey: ["cfgs", p, env, production, type ?? "all"],
    queryFn: () => api<EnvCfgBrief[]>(`/environments${prod(production)}/${env}/envcfgs${q(p, type ? `&type=${type}` : "")}`),
    enabled,
  });
export const fetchEnvCfg = (p: string, env: string, production: boolean, type: CfgType, name: string) =>
  api<EnvCfgDetail>(`/environments${prod(production)}/${env}/envcfg/${encodeURIComponent(name)}${q(p, `&type=${type}`)}`);
export const useCreateEnvCfg = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; type: CfgType; name: string; yaml: string }) =>
    api(`/environments${prod(v.production)}/${v.env}/envcfgs${q(p)}`, { method: "POST", json: { name: v.name, common_env_cfg_type: v.type, yaml_data: v.yaml, product_name: p, env_key: v.env } }));
export const useDeleteEnvCfg = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; type: CfgType; name: string }) =>
    api(`/environments${prod(v.production)}/${v.env}/envcfg/${encodeURIComponent(v.name)}${q(p, `&type=${v.type}`)}`, { method: "DELETE", json: {} }));

/* ---------------- 服务详情：事件 / YAML ---------------- */
export const useKubeEvents = (p: string, env: string, production: boolean, type: string, name: string, enabled: boolean) =>
  useQuery({
    queryKey: ["events", p, env, production, type, name],
    queryFn: () => api<KubeEvent[]>(`/environments/kube/events${q(p, `&envName=${env}&type=${type}&name=${encodeURIComponent(name)}&production=${production}`)}`),
    enabled,
  });
/** 导出服务 YAML；响应结构未核实，兼容字符串和 {yaml|yaml_data|data} */
export async function fetchServiceYaml(p: string, env: string, production: boolean, service: string): Promise<string> {
  const r = await api<unknown>(`/environments${prod(production)}/service/yaml${q(p, `&envName=${env}&serviceName=${service}&production=${production}`)}`);
  if (typeof r === "string") return r;
  const o = r as Record<string, unknown>;
  const v = o.yaml ?? o.yaml_data ?? o.data;
  return typeof v === "string" ? v : JSON.stringify(r, null, 2);
}

/* ---------------- 其他页面：服务 / 构建 / 版本 ---------------- */
export const useBuilds = (p: string) => useQuery({ queryKey: ["builds", p], queryFn: () => api<{ total: number; builds: BuildBrief[] }>(`/build${q(p, "&pageNum=1&pageSize=100")}`) });
export const useReleases = (p: string) => useQuery({ queryKey: ["releases", p], queryFn: () => api<{ total: number; list: ReleaseBrief[] }>(`/delivery/releases${q(p, "&pageNum=1&pageSize=100")}`) });

/* ---------------- 工作流：视图 / 增删改 ---------------- */
export const useWorkflowViews = (p: string) => useQuery({ queryKey: ["views", p], queryFn: () => api<WorkflowView[]>(`/workflows/view${q(p)}`).then((v) => v ?? []) });

function useWorkflowWrite<T>(p: string, fn: (v: T) => Promise<unknown>, after?: (v: T) => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (_d, v) => {
      for (const k of ["workflows", "views"]) qc.invalidateQueries({ queryKey: [k, p] });
      after?.(v);
    },
  });
}
/** 保存工作流：请求体是内部 WorkflowV4 模型（name/display_name/project/stages…），不是 OpenAPI 详情的字段名 */
export interface SaveWorkflow { key: string; displayName: string; description: string; params: unknown[]; stages: unknown[]; isNew: boolean; concurrencyLimit: number }
export function useSaveWorkflow(p: string) {
  const qc = useQueryClient();
  return useWorkflowWrite(p, (v: SaveWorkflow) =>
    api(v.isNew ? `/workflows/custom${q(p)}` : `/workflows/custom/${v.key}${q(p)}`, {
      method: v.isNew ? "POST" : "PUT",
      json: { name: v.key, display_name: v.displayName, project: p, description: v.description, concurrency_limit: v.concurrencyLimit, params: v.params, stages: v.stages },
    }), (v) => qc.invalidateQueries({ queryKey: ["wf-detail", p, v.key] }));
}
export const useDeleteWorkflow = (p: string) =>
  useWorkflowWrite(p, (key: string) => api(`/workflows/custom${q(p, `&workflowKey=${encodeURIComponent(key)}`)}`, { method: "DELETE", json: {} }));
export const useSaveView = (p: string) =>
  useWorkflowWrite(p, (v: { name: string; isNew: boolean; workflows: { workflow_key: string; workflow_name: string }[] }) =>
    api(v.isNew ? `/workflows/view` : `/workflows/view/${encodeURIComponent(v.name)}${q(p)}`, {
      method: v.isNew ? "POST" : "PUT",
      json: { name: v.name, project_key: p, workflow_list: v.workflows.map((w) => ({ workflow_key: w.workflow_key, workflow_name: w.workflow_name, workflow_type: "custom", enabled: true })) },
    }));
export const useDeleteView = (p: string) =>
  useWorkflowWrite(p, (name: string) => api(`/workflows/view/${encodeURIComponent(name)}${q(p)}`, { method: "DELETE", json: {} }));

/* ---------------- 内部接口（OpenAPI 没有）：睡眠/唤醒、变更记录、调试容器 ----------------
 * 走 BFF 的 /api/_internal/...，对应 Zadig 自己前端用的 /api/aslan/...；参数名是 projectName（不是 projectKey）。
 * 它们不属于对外承诺的 OpenAPI，路径和字段可能随 Zadig 版本变化。 */
const iq = (p: string, extra = "") => `?projectName=${encodeURIComponent(p)}${extra}`;
const ENVAPI = "/_internal/aslan/environment";

/** action=enable 表示睡眠，disable 表示唤醒（见服务端 EnvSleep） */
export const useEnvSleep = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; sleep: boolean }) =>
    api(`${ENVAPI}/environments/${v.env}/sleep${iq(p, `&action=${v.sleep ? "enable" : "disable"}&production=${v.production}`)}`, { method: "POST", json: {} }));

export interface SleepCron { sleep_cron_enable: boolean; sleep_cron: string; awake_cron_enable: boolean; awake_cron: string }
export const useSleepCron = (p: string, env: string, production: boolean, enabled: boolean) =>
  useQuery({ queryKey: ["sleep-cron", p, env, production], queryFn: () => api<SleepCron>(`${ENVAPI}/environments/${env}/sleep/cron${iq(p, `&production=${production}`)}`), enabled, retry: false });
export function useSaveSleepCron(p: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { env: string; production: boolean; cron: SleepCron }) => api(`${ENVAPI}/environments/${v.env}/sleep/cron${iq(p, `&production=${v.production}`)}`, { method: "PUT", json: v.cron }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["sleep-cron", p] }),
  });
}

/** GET /api/aslan/environment/operations → {operation_logs, total}（models.OperationLog） */
export interface OperationLog { id?: string; username: string; method: string; function: string; name: string; status: number; created_at: number }
export const useOperationLogs = (p: string, env: string, production: boolean, page: number, enabled: boolean) =>
  useQuery({
    queryKey: ["oplogs", p, env, production, page],
    queryFn: () => api<{ operation_logs: OperationLog[]; total: number }>(`${ENVAPI}/operations${iq(p, `&envName=${env}&production=${production}&page=${page}&pageSize=20`)}`),
    enabled,
  });

/** 启动调试容器（Ephemeral Container，容器名 zadig-debug）；成功后刷新 Pod 列表 */
export const DEBUG_CONTAINER = "zadig-debug";
export const useStartDebug = (p: string) =>
  useEnvWrite(p, (v: { env: string; production: boolean; pod: string; targetContainer: string }) =>
    api(`${ENVAPI}/kube/${v.env}/pods/${v.pod}/debugcontainer${iq(p, `&production=${v.production}&targetContainer=${encodeURIComponent(v.targetContainer)}`)}`, { method: "POST", json: {} }));

/* ---------------- 工作流任务详情与日志 ---------------- */
const ACTIVE = new Set(["created", "running", "queued", "waiting", "prepare", "pause", "blocked", "wait_approval", "waitforapprove"]);
export const isActiveStatus = (s?: string) => ACTIVE.has((s ?? "").toLowerCase());

export const useTaskDetail = (p: string, wf: string, id: number) =>
  useQuery({
    queryKey: ["task", p, wf, id],
    queryFn: () => api<TaskDetail>(`/workflows/custom/task?workflowKey=${encodeURIComponent(wf)}&taskId=${id}`),
    refetchInterval: (q) => (isActiveStatus(q.state.data?.status) ? 3000 : false), // 运行中才轮询
  });

/** 已结束任务保存的日志（纯文本，存放在对象存储里） */
export const fetchJobLog = (p: string, wf: string, id: number, job: string) =>
  api<string>(`/logs/log/v4/workflow/${encodeURIComponent(wf)}/${id}/${encodeURIComponent(job)}${q(p)}`);

export function useCancelTask(p: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { wf: string; id: number }) => api(`/workflows/custom/task?workflowKey=${encodeURIComponent(v.wf)}&taskId=${v.id}`, { method: "DELETE", json: {} }),
    onSuccess: (_d, v) => { qc.invalidateQueries({ queryKey: ["task", p, v.wf, v.id] }); qc.invalidateQueries({ queryKey: ["tasks", p, v.wf] }); },
  });
}

/** 阶段审批（通过 / 拒绝） */
export function useApproveStage(p: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { wf: string; id: number; stage: string; approve: boolean; comment?: string }) =>
      api("/workflows/custom/task/approve", { method: "POST", json: { workflow_key: v.wf, task_id: v.id, stage_name: v.stage, approve: v.approve, comment: v.comment ?? "" } }),
    onSuccess: (_d, v) => { qc.invalidateQueries({ queryKey: ["task", p, v.wf, v.id] }); },
  });
}

/** 人工执行：放行处于暂停状态的阶段 */
export function useManualExec(p: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { wf: string; id: number; stage: string }) =>
      api(`/workflows/custom/${encodeURIComponent(v.wf)}/task/${v.id}/manual-exec${q(p)}`, { method: "POST", json: { stage_name: v.stage } }),
    onSuccess: (_d, v) => { qc.invalidateQueries({ queryKey: ["task", p, v.wf, v.id] }); },
  });
}
