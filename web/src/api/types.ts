// ---- 以下结构取自 Zadig 源码里 OpenAPI 的响应类型（environment/service/types.go、workflow/service/workflow/types.go）----
/** GET /openapi/environments（测试环境）与 /openapi/environments/production（生产环境）的列表项 */
export interface EnvBrief {
  env_key: string; envName?: string /* 别名 */; cluster_id: string; namespace: string
  production: boolean; registry_id: string; status: string; update_by: string; update_time: number
}
export interface Container { name: string; type?: string; image: string; image_name?: string }
export interface Kv { key: string; value: string; type?: string; related_services?: string[]; options?: string[]; desc?: string }
export interface EnvService { service_name: string; revision: number; deploy_strategy?: string; containers: Container[]; variable_kvs?: Kv[]; status: string; type: string; argo_app?: { name: string; sync_status: string; health_status: string; revision?: string; path: string } }
/** GET /openapi/environments/:name */
export interface EnvDetail {
  project_key: string; env_key: string; env_name?: string; update_by: string; update_time: number
  cluster_id: string; namespace: string; registry_id: string; status: string
  global_variables: Kv[]; services: EnvService[]; shared?: boolean; deploy_mode?: string
}
export interface PodInfo {
  pod_name: string; status: string; pod_ready: boolean; containers_ready: boolean; create_time: number; ip: string
  images: string[]; containers: { name: string }[]; workload_name: string; workload_type: string
}
/** GET /openapi/environments/:name/service/:serviceName/pods */
export interface ServicePods { service_name: string; pods: PodInfo[] }

/** GET /openapi/workflows */
export interface Workflow { workflow_key: string; workflow_name: string; update_by: string; update_time: number; type: string }
/** GET /openapi/workflows/custom/:name/detail（只用到阶段名） */
export interface WorkflowDetail { workflow_key: string; workflow_name: string; description?: string; stages?: { name: string; jobs?: unknown[] }[] }
/** GET /openapi/workflows/custom/:name/tasks */
export interface WorkflowTask {
  workflow_key: string; task_id: number; task_creator: string
  create_time: number; start_time: number; end_time: number; status: string
}

// 来自 GET /openapi/workflows/custom/:name/task/preset（字段取自 Go 源码 models.Param）
export interface PresetRepo {
  codehost_name?: string; repo_namespace?: string; repo_name?: string
  branch?: string; tag?: string; commit_id?: string; prs?: number[]; enable_commit?: boolean
  repo_owner?: string; remote_name?: string; checkout_path?: string; submodules?: boolean
}
export interface PresetParam {
  name: string; description?: string
  type: "string" | "text" | "choice" | "multi-select" | "repo" | "file" | string
  value?: string; choice_option?: string[]; choice_value?: string[]; is_multi_select?: boolean
  repo?: PresetRepo
}
export interface PresetJob { name: string; type: string; skipped?: boolean; spec?: any } // eslint-disable-line @typescript-eslint/no-explicit-any
export interface WorkflowPreset {
  name: string
  params?: PresetParam[]
  stages?: { name: string; jobs?: PresetJob[] }[]
}

// POST /openapi/workflows/custom/task 请求体（CreateCustomTaskParam 等）
export interface RunParam {
  name: string; type: string; value?: string; choice_value?: string[]
  repo?: { codehost_name?: string; repo_namespace?: string; repo_name?: string; branch?: string; tag?: string; prs?: number[]; commit_id?: string; enable_commit?: boolean }
}
export interface RunRequest {
  project_key: string; workflow_key: string; remark?: string
  parameters: RunParam[]; inputs: JobInput[]
}

export interface JobInput { job_name: string; job_type: string; parameters: unknown }

// GET /openapi/system/registry/project
export interface Registry { registry_id: string; address: string; provider: string; region: string; namespace: string; is_default: boolean }

/** 环境配置：Ingress / ConfigMap / Secret / PVC（config.CommonEnvCfgType） */
export type CfgType = "Ingress" | "ConfigMap" | "Secret" | "PVC";
export interface EnvCfgBrief { name: string; env_name: string; project_name: string; common_env_cfg_type: CfgType; update_by?: string; update_time?: number }
export interface EnvCfgDetail { name: string; common_env_cfg_type: CfgType; yaml_data?: string; update_by?: string; update_time?: number }
/** GET /openapi/environments/kube/events */
export interface KubeEvent { reason?: string; message?: string; first_seen?: number; last_seen?: number; count?: number; type?: string }
/** GET /openapi/service/yaml/services */
export interface ServiceBrief { service_name: string; source: string; type: string; containers: { name: string; image: string; image_name: string }[] }
/** GET /openapi/build */
export interface BuildBrief { name: string; project_key: string; source: string; update_by: string; update_time: number; target_services: { service_name: string; service_module: string }[] }
/** GET /openapi/delivery/releases */
export interface ReleaseBrief { id: string; version_name: string; type: string; source: string; status: string; labels: string[]; description: string; created_by: string; create_time: number }
/** GET /openapi/workflows/view */
export interface WorkflowView { name: string; project_key: string; update_time: number; update_by: string; workflows: { workflow_key: string; workflow_type: string }[] }
/** 工作流编辑：阶段与 job（Job 的 spec 因类型而异，按 JSON 编辑） */
export interface EditJob { name: string; type: string; spec: unknown; [k: string]: unknown }
export interface EditStage { name: string; parallel?: boolean; jobs: EditJob[] }
export interface EditParam { name: string; description?: string; type: string; value?: string; choice_option?: string[] }
export interface WorkflowDetailFull extends WorkflowDetail { project_key?: string; concurrency_limit?: number; params?: EditParam[]; stages?: EditStage[] }

/** GET /openapi/workflows/custom/task?workflowKey=&taskId= （参数名是驼峰：workflowKey、taskId） */
export interface JobTask {
  name: string; key: string; display_name: string; origin_name: string; type: string; status: string
  start_time: number; end_time: number; cost_seconds: number; error: string
  spec?: { image?: string; service_name?: string; service_module?: string }
}
export interface StageTask { name: string; status: string; start_time: number; end_time: number; parallel: boolean; error: string; jobs: JobTask[] }
export interface TaskDetail {
  task_id: number; workflow_key: string; workflow_name: string; project_key: string; status: string; remark: string; task_creator: string
  create_time: number; start_time: number; end_time: number; stages: StageTask[]
}
