// mock 数据：结构与 Zadig OpenAPI 源码里的响应类型一致（environment/service/types.go 等）。
// 字段名已按源码核对，但尚未对照真实服务端响应验证。
const nowSec = () => Math.floor(Date.now() / 1000);
const hoursAgo = (h: number) => nowSec() - h * 3600;

interface MockPod { pod_name: string; status: string; pod_ready: boolean; containers_ready: boolean; create_time: number; ip: string; images: string[]; containers: { name: string }[]; workload_name: string; workload_type: string }
interface MockSvc { service_name: string; revision: number; deploy_strategy: string; containers: { name: string; type: string; image: string }[]; status: string; type: string; replicas: number }
const mkEnv = (env_key: string, production: boolean, services: MockSvc[], status = "Running") => ({
  brief: { env_key, envName: "", cluster_id: production ? "prod-cluster" : "本地集群", namespace: `demo-env-${env_key}`, production, registry_id: "reg-1", status, update_by: "admin", update_time: hoursAgo(30) },
  services,
});
const svc = (name: string, image: string, replicas = 1, status = "Running", extra: { name: string; image: string }[] = []): MockSvc => ({
  service_name: name, revision: 1, deploy_strategy: "default", status, type: "k8s", replicas,
  containers: [...extra.map((c) => ({ ...c, type: "sidecar" })), { name, type: "normal", image }],
});
const envs = [
  mkEnv("dev", false, [svc("service1", "registry.example.com/demo/service1:20230825143728-313-main-pr-1", 1, "Running", [{ name: "istio-proxy", image: "proxyv2:1.13.2" }]), svc("service2", "registry.example.com/demo/service2:20230825143728-313-main-pr-1", 2), svc("service3", "registry.example.com/demo/service3:20230825143728-313-main-pr-1")]),
  mkEnv("sit", false, [svc("service1", "registry.example.com/demo/service1:v1.2.0"), svc("service2", "registry.example.com/demo/service2:v1.2.0", 1, "Unstable")], "Unstable"),
  mkEnv("uat", false, [svc("service1", "registry.example.com/demo/service1:v1.1.0")]),
  mkEnv("prod", true, [svc("service1", "registry.example.com/demo/service1:v1.0.0", 3), svc("service2", "registry.example.com/demo/service2:v1.0.0", 2)]),
];
const findEnv = (name: string, production: boolean) => envs.find((e) => e.brief.env_key === name && e.brief.production === production);
const podsOf = (s: MockSvc, production: boolean): MockPod[] =>
  Array.from({ length: s.replicas }, (_, i) => ({
    pod_name: `${s.service_name}-85556b94c4-${production ? "p" : "d"}${i}x${s.service_name.length}k`, status: s.status === "Running" ? "Running" : "Pending",
    pod_ready: s.status === "Running", containers_ready: s.status === "Running", create_time: hoursAgo(96), ip: `10.200.15.${10 + i}`,
    images: s.containers.map((c) => c.image), containers: s.containers.map((c) => ({ name: c.name })),
    workload_name: s.service_name, workload_type: "Deployment",
  }));
const envBody = (e: ReturnType<typeof mkEnv>) => ({
  project_key: "demo", ...e.brief, env_name: e.brief.envName, global_variables: [{ key: "REGION", value: "cn" }],
  services: e.services.map(({ replicas: _r, ...rest }) => rest),
});

const workflows = [
  { workflow_key: "build-and-deploy", workflow_name: "构建并部署", update_by: "admin", update_time: hoursAgo(72), type: "custom", stages: ["配置变更", "构建", "部署", "冒烟"] },
  { workflow_key: "run-tests", workflow_name: "自动化测试", update_by: "admin", update_time: hoursAgo(48), type: "custom", stages: ["静态安全", "测试"] },
];
const mkTask = (id: number, status: string, creator: string, h: number, dur: number) => ({
  workflow_key: "", task_id: id, task_creator: creator, create_time: hoursAgo(h), start_time: hoursAgo(h) + 2, end_time: status === "running" ? 0 : hoursAgo(h) + 2 + dur, status,
});
const tasks: Record<string, ReturnType<typeof mkTask>[]> = {
  "build-and-deploy": [
    mkTask(10, "running", "alice", 0.1, 0), mkTask(9, "passed", "bob", 5, 61), mkTask(8, "failed", "alice", 9, 33), mkTask(7, "passed", "alice", 20, 58),
    mkTask(6, "passed", "webhook", 26, 64), mkTask(5, "passed", "bob", 40, 59), mkTask(4, "cancelled", "bob", 44, 12), mkTask(3, "passed", "alice", 60, 70), mkTask(2, "failed", "alice", 70, 41), mkTask(1, "passed", "alice", 90, 66),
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

export function mockHandle(method: string, path: string, body: any, query: Record<string, unknown> = {}): { status: number; data: unknown } | null {
  const seg = path.split("/").filter(Boolean);
  const ok = (data: unknown) => ({ status: 200, data });
  const nf = (m: string) => ({ status: 404, data: { message: m } });

  if (method === "GET" && path === "/system/registry/project") {
    return ok([
      { registry_id: "reg-1", address: "registry.example.com", provider: "native", region: "", namespace: "demo", is_default: true },
      { registry_id: "reg-2", address: "ccr.ccs.tencentyun.com", provider: "tcr", region: "ap-guangzhou", namespace: "demo-prod", is_default: false },
    ]);
  }

  /* ---------- 环境 ---------- */
  if (seg[0] === "environments") {
    if (method === "GET" && seg.length === 1) return ok(envs.filter((e) => !e.brief.production).map((e) => e.brief));
    if (method === "GET" && seg.length === 2 && seg[1] === "production") return ok(envs.filter((e) => e.brief.production).map((e) => e.brief));
    if (method === "POST" && path === "/environments/scale") {
      const e = findEnv(body?.env_key, false); const s = e?.services.find((x) => x.service_name === body?.service_name);
      if (!s) return nf("service not found");
      s.replicas = Math.max(0, Number(body.target_replicas)); return ok({});
    }
    const m = /^\/environments\/image\/(deployment|statefulset)\/([^/]+)$/.exec(path);
    if (method === "POST" && m) {
      const s = findEnv(m[2], false)?.services.find((x) => x.service_name === body?.service_name);
      const c = s?.containers.find((x) => x.name === body?.container_name);
      if (!c) return nf("container not found");
      c.image = body.image; return ok({});
    }
    const production = seg[1] === "production";
    const r = production ? seg.slice(2) : seg.slice(1); // [name, ...]
    const e = findEnv(r[0], production);
    if (!e) return nf("env not found");
    if (method === "GET" && r.length === 1) return ok(envBody(e));
    if (r[1] === "service" && r[3] === "pods" && method === "GET") {
      const s = e.services.find((x) => x.service_name === r[2]);
      return s ? ok({ service_name: s.service_name, pods: podsOf(s, production) }) : nf("service not found");
    }
    if (r[1] === "service" && r[3] === "restart" && method === "POST") return ok({ message: "restarted" });
    if (r[1] === "pod" && r[3] === "restart" && method === "POST") return ok({ message: "restarted" });
  }

  /* ---------- 流水线 ---------- */
  if (method === "GET" && path === "/workflows") {
    return ok({ workflows: workflows.map(({ stages: _s, ...w }) => w) });
  }
  if (seg[0] === "workflows" && seg[1] === "custom") {
    const name = seg[2];
    if (method === "GET" && seg[3] === "detail") {
      const w = workflows.find((x) => x.workflow_key === name);
      return w ? ok({ workflow_key: w.workflow_key, workflow_name: w.workflow_name, description: "", stages: w.stages.map((n) => ({ name: n })) }) : nf("workflow not found");
    }
    if (method === "GET" && seg[3] === "tasks") {
      const list = (tasks[name] ?? []).map((t) => ({ ...t, workflow_key: name }));
      const size = Number(query.pageSize ?? 20);
      return ok({ total: list.length, workflow_tasks: list.slice(0, size) });
    }
    if (method === "GET" && seg[3] === "task" && seg[4] === "preset") {
      return name in tasks ? ok(presets[name] ?? { name, params: [], stages: [] }) : nf("workflow not found");
    }
    if (method === "POST" && name === "task") {
      const wf = body?.workflow_key as string;
      if (!wf || !body?.project_key) return { status: 400, data: { message: "project_key and workflow_key are required" } };
      const list = (tasks[wf] ??= []);
      const task_id = (list[0]?.task_id ?? 0) + 1;
      list.unshift(mkTask(task_id, "running", "mock", 0, 0));
      return ok({ project_name: body.project_key, workflow_name: wf, task_id });
    }
  }
  return null;
}
