// 字段按源码推测，接入真实 Zadig 后需对照实际响应修正
export interface Env { name: string; projectName: string; clusterID: string; production: boolean; status: string; namespace: string; updateTime: number }
export interface EnvDetail extends Env { services?: { serviceName: string; status: string; replicas: number }[] }
export interface Workflow { name: string; displayName: string; projectName: string; stages?: string[]; updateTime: number }
export interface WorkflowTask { taskID: number; status: string; creator: string; createTime: number; startTime: number; endTime: number }
