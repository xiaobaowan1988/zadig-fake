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

export function mockHandle(method: string, path: string, body: any): { status: number; data: unknown } | null {
  const seg = path.split("/").filter(Boolean);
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
  if (method === "POST" && seg[0] === "workflows" && seg[1] === "custom" && seg[2] === "task") {
    const name = body?.workflowName as string;
    const list = (tasks[name] ??= []);
    const taskID = (list[0]?.taskID ?? 0) + 1;
    list.unshift({ taskID, status: "running", creator: "mock", createTime: Math.floor(Date.now() / 1000), startTime: 0, endTime: 0 });
    return { status: 200, data: { projectName: body?.projectKey, workflowName: name, taskID } };
  }
  return null;
}
