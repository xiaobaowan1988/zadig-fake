// mock 数据：字段结构是按 Zadig 源码推测的，接入真实 Zadig 后需要对照实际响应调整。
const envs = [
  { name: "dev", projectName: "demo", clusterID: "local", production: false, status: "Running", namespace: "demo-env-dev", updateTime: 1730000000 },
  { name: "staging", projectName: "demo", clusterID: "local", production: false, status: "Unstable", namespace: "demo-env-staging", updateTime: 1730100000 },
  { name: "prod", projectName: "demo", clusterID: "prod-cluster", production: true, status: "Running", namespace: "demo-env-prod", updateTime: 1730200000 },
];

const workflows = [
  { name: "build-and-deploy", displayName: "构建并部署", projectName: "demo", stages: ["build", "deploy"], updateTime: 1730000000 },
  { name: "run-tests", displayName: "自动化测试", projectName: "demo", stages: ["test"], updateTime: 1730050000 },
];

const tasks: Record<string, any[]> = {
  "build-and-deploy": [
    { taskID: 3, status: "running", creator: "alice", createTime: 1730300000, startTime: 1730300005, endTime: 0 },
    { taskID: 2, status: "passed", creator: "bob", createTime: 1730200000, startTime: 1730200003, endTime: 1730200200 },
    { taskID: 1, status: "failed", creator: "alice", createTime: 1730100000, startTime: 1730100002, endTime: 1730100050 },
  ],
  "run-tests": [],
};

const gh = { codehost_name: "github", repo_namespace: "demo", repo_name: "api", branch: "main" };
const presets: Record<string, unknown> = {
  "build-and-deploy": {
    name: "build-and-deploy",
    params: [
      { name: "VERSION", description: "发布版本号", type: "string", value: "1.0.0" },
      { name: "RELEASE_NOTE", type: "text", value: "" },
      { name: "TARGET_ENV", type: "choice", choice_option: ["dev", "staging", "prod"], value: "dev" },
      { name: "REGIONS", type: "multi-select", choice_option: ["cn", "us", "eu"], choice_value: ["cn"] },
      { name: "SRC", type: "repo", repo: gh },
    ],
    stages: [
      { name: "build", jobs: [{ name: "build-api", type: "zadig-build", skipped: false, spec: {
        docker_registry_id: "reg-2",
        service_and_builds_options: [
          { service_name: "api", service_module: "api", repos: [gh], key_vals: [{ key: "GOFLAGS", value: "-v", type: "string" }, { key: "MODE", value: "release", type: "choice", choice_option: ["debug", "release"] }, { key: "TOKEN", value: "", type: "string", is_credential: true }] },
          { service_name: "web", service_module: "web", repos: [{ ...gh, repo_name: "web" }], key_vals: [] },
        ],
        service_and_builds: [{ service_name: "api", service_module: "api", repos: [gh], key_vals: [{ key: "GOFLAGS", value: "-v", type: "string" }, { key: "MODE", value: "release", type: "choice", choice_option: ["debug", "release"] }, { key: "TOKEN", value: "", type: "string", is_credential: true }] }],
      } }] },
      { name: "deploy", jobs: [{ name: "deploy-api", type: "zadig-deploy", skipped: false, spec: {
        source: "fromjob", job_name: "build-api", env: "dev",
        env_options: [
          { env: "dev", services: [{ service_name: "api", modules: [{ service_module: "api", image: "" }] }, { service_name: "web", modules: [{ service_module: "web", image: "" }] }] },
          { env: "staging", services: [{ service_name: "api", modules: [{ service_module: "api", image: "" }] }] },
        ],
        services: [{ service_name: "api", modules: [{ service_module: "api", image: "" }] }],
      } }, { name: "notify", type: "notification", skipped: false, spec: {} }] },
    ],
  },
};

export function mockHandle(method: string, path: string, body: any): { status: number; data: unknown } | null {
  const seg = path.split("/").filter(Boolean);
  if (method === "GET" && path === "/system/registry/project") {
    return { status: 200, data: [
      { registry_id: "reg-1", address: "registry.example.com", provider: "native", region: "", namespace: "demo", is_default: true },
      { registry_id: "reg-2", address: "ccr.ccs.tencentyun.com", provider: "tcr", region: "ap-guangzhou", namespace: "demo-prod", is_default: false },
    ] };
  }
  if (method === "GET" && seg[0] === "environments") {
    if (seg.length === 1) return { status: 200, data: envs };
    const e = envs.find((x) => x.name === seg[1]);
    return e ? { status: 200, data: { ...e, services: [{ serviceName: "api", status: "Running", replicas: 2 }, { serviceName: "web", status: "Running", replicas: 1 }] } } : { status: 404, data: { message: "env not found" } };
  }
  if (method === "GET" && seg[0] === "workflows" && seg.length === 1) return { status: 200, data: { total: workflows.length, workflows } };
  if (method === "GET" && seg[0] === "workflows" && seg[1] === "custom" && seg[3] === "tasks") {
    const list = tasks[seg[2]] ?? [];
    return { status: 200, data: { total: list.length, workflowTasks: list } };
  }
  if (method === "GET" && seg[0] === "workflows" && seg[1] === "custom" && seg[3] === "task" && seg[4] === "preset") {
    return seg[2] in tasks ? { status: 200, data: presets[seg[2]] ?? { name: seg[2], params: [], stages: [] } } : { status: 404, data: { message: "workflow not found" } };
  }
  if (method === "POST" && seg[0] === "workflows" && seg[1] === "custom" && seg[2] === "task") {
    const name = body?.workflow_key as string;
    if (!name || !body?.project_key) return { status: 400, data: { message: "project_key and workflow_key are required" } };
    const list = (tasks[name] ??= []);
    const taskID = (list[0]?.taskID ?? 0) + 1;
    list.unshift({ taskID, status: "running", creator: "mock", createTime: Math.floor(Date.now() / 1000), startTime: 0, endTime: 0 });
    return { status: 200, data: { project_name: body.project_key, workflow_name: name, task_id: taskID } };
  }
  return null;
}
