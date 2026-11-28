// ---- 以下结构取自 Zadig 源码里 OpenAPI 的响应类型（environment/service/types.go、workflow/service/workflow/types.go）----
/** GET /openapi/environments（测试环境）与 /openapi/environments/production（生产环境）的列表项 */
export interface EnvBrief {
  env_key: string; envName?: string /* 别名 */; cluster_id: string; namespace: string
  production: boolean; registry_id: string; status: string; update_by: string; update_time: number
}
export interface Container { name: string; type?: string; image: string; image_name?: string }
export interface EnvService { service_name: string; revision: number; deploy_strategy?: string; containers: Container[]; status: string; type: string }
/** GET /openapi/environments/:name */
export interface EnvDetail {
  project_key: string; env_key: string; env_name?: string; update_by: string; update_time: number
  cluster_id: string; namespace: string; registry_id: string; status: string
  global_variables: { key: string; value: string }[]; services: EnvService[]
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
export interface WorkflowDetail { workflow_key: string; workflow_name: string; description?: string; stages?: { name: string }[] }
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
