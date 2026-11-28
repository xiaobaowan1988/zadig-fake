// 字段按源码推测，接入真实 Zadig 后需对照实际响应修正
export interface Env { name: string; projectName: string; clusterID: string; production: boolean; status: string; namespace: string; updateTime: number }
export interface EnvDetail extends Env { services?: { serviceName: string; status: string; replicas: number }[] }
export interface Workflow { name: string; displayName: string; projectName: string; stages?: string[]; updateTime: number }
export interface WorkflowTask { taskID: number; status: string; creator: string; createTime: number; startTime: number; endTime: number }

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
