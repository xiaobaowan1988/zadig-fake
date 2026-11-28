// mock 数据：结构与 Zadig OpenAPI 源码里的响应类型一致（environment/service/types.go 等）。
// 字段名已按源码核对，但尚未对照真实服务端响应验证。
const nowSec = () => Math.floor(Date.now() / 1000);
const hoursAgo = (h: number) => nowSec() - h * 3600;

interface Kv { key: string; value: string; type: string; related_services?: string[] }
interface MockSvc { service_name: string; revision: number; deploy_strategy: string; containers: { name: string; type: string; image: string }[]; status: string; type: string; replicas: number; variable_kvs: Kv[] }
interface MockCfg { name: string; common_env_cfg_type: string; yaml_data: string; update_by: string; update_time: number }
interface SleepCron { sleep_cron_enable: boolean; sleep_cron: string; awake_cron_enable: boolean; awake_cron: string }
interface OpLog { id: string; username: string; product_name: string; method: string; function: string; scene: string; targets: string[]; name: string; status: number; created_at: number }
interface MockEnv { sleepCron: SleepCron; brief: Record<string, unknown> & { env_key: string; production: boolean }; services: MockSvc[]; vars: Kv[]; cfgs: MockCfg[]; shared: boolean }

const svc = (name: string, image: string, replicas = 1, status = "Running", extra: { name: string; image: string }[] = []): MockSvc => ({
  service_name: name, revision: 1, deploy_strategy: "default", status, type: "k8s", replicas,
  containers: [...extra.map((c) => ({ ...c, type: "sidecar" })), { name, type: "normal", image }],
  variable_kvs: [{ key: "PORT", value: "8080", type: "string" }, { key: "LOG_LEVEL", value: "info", type: "string" }],
});
const mkEnv = (env_key: string, production: boolean, services: MockSvc[], status = "Running"): MockEnv => ({
  brief: { env_key, envName: "", cluster_id: production ? "prod-cluster" : "本地集群", namespace: `demo-env-${env_key}`, production, registry_id: "reg-1", status, update_by: "admin", update_time: hoursAgo(30) },
  sleepCron: { sleep_cron_enable: false, sleep_cron: "0 22 * * *", awake_cron_enable: false, awake_cron: "0 8 * * *" },
  services, vars: [{ key: "REGION", value: "cn", type: "string", related_services: [] }], shared: false,
  cfgs: [{ name: `${env_key}-config`, common_env_cfg_type: "ConfigMap", yaml_data: "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + env_key + "-config\ndata:\n  key: value\n", update_by: "admin", update_time: hoursAgo(20) }],
});
const envs: MockEnv[] = [
  mkEnv("dev", false, [svc("service1", "registry.example.com/demo/service1:20230825143728-313-main-pr-1", 1, "Running", [{ name: "istio-proxy", image: "proxyv2:1.13.2" }]), svc("service2", "registry.example.com/demo/service2:20230825143728-313-main-pr-1", 2), svc("service3", "registry.example.com/demo/service3:20230825143728-313-main-pr-1")]),
  mkEnv("sit", false, [svc("service1", "registry.example.com/demo/service1:v1.2.0"), svc("service2", "registry.example.com/demo/service2:v1.2.0", 1, "Unstable")], "Unstable"),
  mkEnv("uat", false, [svc("service1", "registry.example.com/demo/service1:v1.1.0")]),
  mkEnv("prod", true, [svc("service1", "registry.example.com/demo/service1:v1.0.0", 3), svc("service2", "registry.example.com/demo/service2:v1.0.0", 2)]),
];
const catalog = ["service1", "service2", "service3", "service4"].map((n) => ({
  service_name: n, source: "spock", type: "k8s", containers: [{ name: n, image: `registry.example.com/demo/${n}:latest`, image_name: n }],
}));
const findEnv = (name: string, production: boolean) => envs.find((e) => e.brief.env_key === name && e.brief.production === production);
const debugPods = new Set<string>(); // 已启动调试容器的 Pod
const opLogs: OpLog[] = [];
const logOp = (env: string, function_: string, method: string, username = "admin") =>
  opLogs.unshift({ id: String(opLogs.length + 1), username, product_name: "demo", method, function: function_, scene: "环境", targets: [env], name: env, status: 200, created_at: nowSec() });
logOp("dev", "环境", "更新"); logOp("dev", "环境-服务镜像", "更新", "alice"); logOp("dev", "环境", "新建", "admin");
const podsOf = (s: MockSvc, production: boolean) =>
  Array.from({ length: s.replicas }, (_, i) => ({
    pod_name: `${s.service_name}-85556b94c4-${production ? "p" : "d"}${i}x${s.service_name.length}k`, status: s.status === "Running" ? "Running" : "Pending",
    pod_ready: s.status === "Running", containers_ready: s.status === "Running", create_time: hoursAgo(96), ip: `10.200.15.${10 + i}`,
    images: [...s.containers.map((c) => c.image), ...(debugPods.has(`${s.service_name}-85556b94c4-${production ? "p" : "d"}${i}x${s.service_name.length}k`) ? ["zadig-debug:v0.1.0"] : [])],
    containers: [...s.containers.map((c) => ({ name: c.name })), ...(debugPods.has(`${s.service_name}-85556b94c4-${production ? "p" : "d"}${i}x${s.service_name.length}k`) ? [{ name: "zadig-debug" }] : [])],
    workload_name: s.service_name, workload_type: "Deployment",
  }));
const envBody = (e: MockEnv) => ({
  project_key: "demo", ...e.brief, env_name: e.brief.envName, global_variables: e.vars, shared: e.shared,
  services: e.services.map(({ replicas: _r, ...rest }) => rest),
});
const yamlOf = (s: MockSvc) =>
  `apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: ${s.service_name}\nspec:\n  replicas: ${s.replicas}\n  template:\n    spec:\n      containers:\n` +
  s.containers.map((c) => `      - name: ${c.name}\n        image: ${c.image}\n`).join("");

/** 工作流：保存成 OpenAPIWorkflowV4Detail 的形状（workflow_key/workflow_name/stages[].jobs[]） */
interface MockWf { concurrency_limit?: number; workflow_key: string; workflow_name: string; description: string; update_by: string; update_time: number; type: string; params: unknown[]; stages: { name: string; parallel?: boolean; jobs: { name: string; type: string; spec: unknown }[] }[] }
const stg = (name: string, jobs: [string, string][] = []) => ({ name, jobs: jobs.map(([n, t]) => ({ name: n, type: t, spec: {} })) });
const workflows: MockWf[] = [
  { workflow_key: "build-and-deploy", workflow_name: "构建并部署", description: "", update_by: "admin", update_time: hoursAgo(72), type: "custom", params: [],
    stages: [stg("配置变更"), stg("构建", [["build-api", "zadig-build"]]), stg("部署", [["deploy-api", "zadig-deploy"]]), stg("冒烟")] },
  { workflow_key: "run-tests", workflow_name: "自动化测试", description: "", update_by: "admin", update_time: hoursAgo(48), type: "custom", params: [], stages: [stg("静态安全"), stg("测试", [["unit-test", "zadig-test"]])] },
];
const views: { name: string; project_key: string; update_time: number; update_by: string; workflows: { workflow_key: string; workflow_type: string }[] }[] = [
  { name: "1.开发", project_key: "demo", update_time: hoursAgo(10), update_by: "admin", workflows: [{ workflow_key: "build-and-deploy", workflow_type: "custom" }] },
  { name: "2.测试", project_key: "demo", update_time: hoursAgo(10), update_by: "admin", workflows: [{ workflow_key: "run-tests", workflow_type: "custom" }] },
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
const builds = [
  { name: "service1-build", project_key: "demo", source: "zadig", update_by: "admin", update_time: hoursAgo(100), target_services: [{ service_name: "service1", service_module: "service1" }] },
  { name: "service2-build", project_key: "demo", source: "zadig", update_by: "alice", update_time: hoursAgo(60), target_services: [{ service_name: "service2", service_module: "service2" }, { service_name: "service3", service_module: "service3" }] },
];
const releases = [
  { id: "v1", version_name: "v1.0.0", type: "k8s", source: "workflow", status: "success", labels: ["stable"], description: "首个正式版本", created_by: "admin", create_time: hoursAgo(200) },
  { id: "v2", version_name: "v1.1.0", type: "k8s", source: "env", status: "success", labels: [], description: "", created_by: "alice", create_time: hoursAgo(80) },
];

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
  const bad = (m: string) => ({ status: 400, data: { message: m } });

  if (method === "GET" && path === "/system/registry/project") {
    return ok([
      { registry_id: "reg-1", address: "registry.example.com", provider: "native", region: "", namespace: "demo", is_default: true },
      { registry_id: "reg-2", address: "ccr.ccs.tencentyun.com", provider: "tcr", region: "ap-guangzhou", namespace: "demo-prod", is_default: false },
    ]);
  }
  if (method === "GET" && path === "/system/cluster") {
    return ok([
      { cluster_id: "local", name: "本地集群", production: false, local: true, status: "normal", type: "agent", project_names: [] },
      { cluster_id: "prod-cluster", name: "生产集群", production: true, local: false, status: "normal", type: "agent", project_names: [] },
    ]);
  }
  const lm = /^\/logs\/log\/v4\/workflow\/([^/]+)\/(\d+)\/([^/]+)$/.exec(path);
  if (method === "GET" && lm) {
    // 已结束任务保存的日志是纯文本
    return ok(`====================== job-executor Start ======================\n[2026-11-28 03:10:54]\tStart download archive zadig-build-cache.tar.gz.\n[2026-11-28 03:10:54]\tExecuting user script.\n[2026-11-28 03:10:54]   CACHE-HIT marker=written-1\n[2026-11-28 03:10:54]   build-done (${lm[1]} #${lm[2]} ${lm[3]})\n[2026-11-28 03:10:54]   Job Status: success\n====================== job-executor End. Duration: 0.29 seconds ======================\n`);
  }
  if (method === "GET" && path === "/service/yaml/services") return ok(catalog);
  let m: RegExpExecArray | null;

  /* ---------- 内部接口（OpenAPI 没有；/api/_internal/... 转发到 Zadig 的 /api/...） ---------- */
  if ((m = /^\/aslan\/environment\/environments\/([\w-]+)\/sleep$/.exec(path)) && method === "POST") {
    const e = findEnv(m[1], query.production === "true");
    if (!e) return nf("env not found");
    const sleeping = query.action === "enable";
    if (query.action !== "enable" && query.action !== "disable") return bad("action can't be empty!");
    e.brief.status = sleeping ? "Sleeping" : "Running"; for (const s of e.services) s.status = sleeping ? "Unstable" : "Running";
    logOp(m[1], "环境", sleeping ? "睡眠" : "唤醒"); return ok({});
  }
  if ((m = /^\/aslan\/environment\/environments\/([\w-]+)\/sleep\/cron$/.exec(path))) {
    const e = findEnv(m[1], query.production === "true");
    if (!e) return nf("env not found");
    if (method === "GET") return ok(e.sleepCron);
    if (method === "PUT") { e.sleepCron = { ...e.sleepCron, ...body }; logOp(m[1], "环境", "更新定时睡眠与唤醒"); return ok({}); }
  }
  if (method === "GET" && path === "/aslan/environment/operations") {
    if (!query.projectName) return bad("projectName can't be nil");
    const list = opLogs.filter((l) => !query.envName || l.targets.includes(String(query.envName)));
    const page = Number(query.page ?? 1), size = Number(query.pageSize ?? 50);
    return ok({ operation_logs: list.slice((page - 1) * size, page * size), total: list.length });
  }
  if (method === "POST" && (m = /^\/aslan\/environment\/kube\/([\w-]+)\/pods\/([\w.-]+)\/debugcontainer$/.exec(path))) {
    if (!query.projectName) return bad("projectName can't be nil");
    debugPods.add(m[2]); logOp(m[1], "环境", "启动调试容器"); return ok({});
  }

  if (method === "GET" && (m = /^\/quality\/testing\/([^/]+)$/.exec(path))) return m[1] === "unit-test" ? ok({ name: "unit-test", project_key: "demo", desc: "单元测试", repos: [{ repo_name: "api", branch: "main" }], update_by: "admin", update_time: hoursAgo(50) }) : nf("test not found");
  if (method === "GET" && (m = /^\/quality\/testing\/([^/]+)\/task\/(\d+)$/.exec(path))) return ok({ test_name: m[1], task_id: Number(m[2]), status: "passed", test_result: { total: 120, success: 118, failure: 2 }, start_time: hoursAgo(5), end_time: hoursAgo(4.9) });
  if (method === "GET" && (m = /^\/quality\/codescan\/([^/]+)\/task\/(\d+)$/.exec(path))) return ok({ scan_name: m[1], task_id: Number(m[2]), status: "passed", issues: 3, start_time: hoursAgo(8), end_time: hoursAgo(7.9) });
  if (method === "GET" && path === "/build") return ok({ total: builds.length, builds });
  if (method === "GET" && path === "/delivery/releases") return ok({ total: releases.length, list: releases });

  /* ---------- 环境 ---------- */
  if (seg[0] === "environments") {
    const projectKey = String(query.projectKey ?? body?.project_key ?? "");
    if (method === "GET" && seg.length === 1) return ok(envs.filter((e) => !e.brief.production).map((e) => e.brief));
    if (method === "GET" && seg.length === 2 && seg[1] === "production") return ok(envs.filter((e) => e.brief.production).map((e) => e.brief));

    // 新建环境（测试 POST /environments，生产 POST /environments/production）
    if (method === "POST" && (seg.length === 1 || (seg.length === 2 && seg[1] === "production"))) {
      const production = seg.length === 2;
      if (!body?.env_key || !body?.cluster_id || !body?.namespace || !body?.registry_id) return bad("env_key, cluster_id, namespace and registry_id are required");
      if (envs.some((e) => e.brief.env_key === body.env_key && e.brief.production === production)) return bad("env already exists");
      const e = mkEnv(body.env_key, production, (body.services ?? []).map((x: any) => svc(x.service_name, `registry.example.com/demo/${x.service_name}:latest`)));
      Object.assign(e.brief, { cluster_id: body.cluster_id, namespace: body.namespace, registry_id: body.registry_id, envName: body.env_name ?? "" });
      e.vars = body.global_variables ?? []; envs.push(e);
      return ok({ message: "created" });
    }
    if (method === "POST" && path === "/environments/scale") {
      const e = findEnv(body?.env_key, false); const s = e?.services.find((x) => x.service_name === body?.service_name);
      if (!s) return nf("service not found");
      s.replicas = Math.max(0, Number(body.target_replicas)); return ok({});
    }
    const im = /^\/environments\/image\/(deployment|statefulset)\/([^/]+)$/.exec(path);
    if (method === "POST" && im) {
      const s = findEnv(im[2], false)?.services.find((x) => x.service_name === body?.service_name);
      const c = s?.containers.find((x) => x.name === body?.container_name);
      if (!c) return nf("container not found");
      c.image = body.image; return ok({});
    }
    // 事件
    if (method === "GET" && path === "/environments/kube/events") {
      if (!query.envName || !query.name || !query.type) return bad("envName, name and type are required");
      return ok([
        { reason: "Scheduled", message: `Successfully assigned ${query.envName}/${query.name} to node-1`, first_seen: hoursAgo(96), last_seen: hoursAgo(96), count: 1, type: "Normal" },
        { reason: "Pulled", message: "Container image already present on machine", first_seen: hoursAgo(96), last_seen: hoursAgo(1), count: 3, type: "Normal" },
        { reason: "BackOff", message: "Back-off restarting failed container", first_seen: hoursAgo(5), last_seen: hoursAgo(0.2), count: 12, type: "Warning" },
      ]);
    }
    // 服务 YAML 导出 / 添加 / 删除
    const yamlRoute = /^\/environments(\/production)?\/service\/yaml$/.exec(path);
    if (yamlRoute) {
      if (method === "GET") {
        const s = findEnv(String(query.envName), !!yamlRoute[1] || query.production === "true")?.services.find((x) => x.service_name === query.serviceName);
        return s ? ok({ yaml: yamlOf(s) }) : nf("service not found");
      }
      const e = findEnv(body?.env_key, !!yamlRoute[1]);
      if (!e) return nf("env not found");
      if (method === "POST") {
        for (const it of body.service_list ?? []) {
          if (!catalog.some((c) => c.service_name === it.service_name)) return bad(`service ${it.service_name} not found`);
          if (!e.services.some((x) => x.service_name === it.service_name)) e.services.push(svc(it.service_name, `registry.example.com/demo/${it.service_name}:latest`));
        }
        return ok({});
      }
      if (method === "DELETE") {
        e.services = e.services.filter((x) => !(body.service_names ?? []).includes(x.service_name)); return ok({});
      }
    }

    const production = seg[1] === "production" && seg.length > 2;
    const r = production ? seg.slice(2) : seg.slice(1); // [name, ...]
    const e = findEnv(r[0], production);
    if (!e) return nf("env not found");
    if (method === "GET" && r.length === 1) return ok(envBody(e));
    if (method === "DELETE" && r.length === 1) {
      // 与真实服务端一致：isDelete 必填且必须是布尔值，否则 400（code 6096）
      if (query.isDelete !== "true" && query.isDelete !== "false") return { status: 400, data: { code: 6096, description: `strconv.ParseBool: parsing "${query.isDelete ?? ""}": invalid syntax`, message: "删除对象资源失败", type: "error" } };
      envs.splice(envs.indexOf(e), 1); return ok({});
    }
    if (method === "PUT" && r.length === 1) {
      if (body?.registry_id) e.brief.registry_id = body.registry_id;
      if (body?.env_name !== undefined) e.brief.envName = body.env_name;
      e.brief.update_time = nowSec(); return ok({});
    }
    if (method === "PUT" && r[1] === "variable") { e.vars = body?.global_variables ?? []; e.brief.update_time = nowSec(); return ok({}); }
    if (method === "PUT" && r[1] === "services") {
      for (const it of body?.service_list ?? []) { const s = e.services.find((x) => x.service_name === it.service_name); if (s) s.variable_kvs = it.variable_kvs ?? []; }
      e.brief.update_time = nowSec(); return ok({});
    }
    if (r[1] === "share" && r[2] === "enable") { e.shared = method === "POST"; return ok({}); }
    // 环境配置：ConfigMap / Secret / Ingress / PVC
    if (r[1] === "envcfgs" && method === "GET") {
      const t = query.type ? String(query.type) : "";
      return ok(e.cfgs.filter((c) => !t || c.common_env_cfg_type === t).map((c) => ({ name: c.name, env_name: r[0], project_name: projectKey, common_env_cfg_type: c.common_env_cfg_type, update_by: c.update_by, update_time: c.update_time })));
    }
    if (r[1] === "envcfgs" && method === "POST") {
      if (!body?.name || !body?.common_env_cfg_type || !body?.yaml_data) return bad("name, common_env_cfg_type and yaml_data are required");
      if (e.cfgs.some((c) => c.name === body.name && c.common_env_cfg_type === body.common_env_cfg_type)) return bad("config already exists");
      e.cfgs.push({ name: body.name, common_env_cfg_type: body.common_env_cfg_type, yaml_data: body.yaml_data, update_by: "mock", update_time: nowSec() }); return ok({});
    }
    if (r[1] === "envcfg" && method === "GET") {
      const c = e.cfgs.find((x) => x.name === r[2] && x.common_env_cfg_type === query.type);
      return c ? ok({ name: c.name, project_key: projectKey, env_key: r[0], common_env_cfg_type: c.common_env_cfg_type, yaml_data: c.yaml_data, update_by: c.update_by, update_time: c.update_time }) : nf("config not found");
    }
    if (r[1] === "envcfg" && method === "DELETE") {
      const n = e.cfgs.length; e.cfgs = e.cfgs.filter((x) => !(x.name === r[2] && x.common_env_cfg_type === query.type));
      return e.cfgs.length < n ? ok({}) : nf("config not found");
    }
    if (r[1] === "service" && r[3] === "pods" && method === "GET") {
      const s = e.services.find((x) => x.service_name === r[2]);
      return s ? ok({ service_name: s.service_name, pods: podsOf(s, production) }) : nf("service not found");
    }
    if (r[1] === "service" && r[3] === "restart" && method === "POST") return ok({ message: "restarted" });
    if (r[1] === "pod" && r[3] === "restart" && method === "POST") return ok({ message: "restarted" });
  }

  /* ---------- 流水线 ---------- */
  if (method === "GET" && path === "/workflows") return ok({ workflows: workflows.map(({ stages: _s, params: _p, description: _d, ...w }) => w) });
  if (seg[0] === "workflows" && seg[1] === "view") {
    if (method === "GET") return ok(views);
    if (method === "POST") { views.push({ name: body.name, project_key: body.project_key, update_by: "mock", update_time: nowSec(), workflows: (body.workflow_list ?? []).map((w: any) => ({ workflow_key: w.workflow_key, workflow_type: w.workflow_type })) }); return ok({}); }
    const v = views.find((x) => x.name === decodeURIComponent(seg[2] ?? ""));
    if (!v) return nf("view not found");
    if (method === "PUT") { v.workflows = (body.workflow_list ?? []).map((w: any) => ({ workflow_key: w.workflow_key, workflow_type: w.workflow_type })); return ok({}); }
    if (method === "DELETE") { views.splice(views.indexOf(v), 1); return ok({}); }
  }
  if (seg[0] === "workflows" && seg[1] === "custom") {
    const name = seg[2];
    // 创建/更新/删除：请求体是内部 WorkflowV4 模型（name/display_name/project/stages...）
    if (method === "POST" && seg.length === 2) {
      if (!body?.name || !body?.project) return bad("name and project are required");
      // 与真实服务端一致：基础版（无许可证）并发只支持开关，即 -1 或 1，否则 400（code 7050）
      if (body.concurrency_limit !== -1 && body.concurrency_limit !== 1) return { status: 400, data: { code: 7050, description: "基础版工作流并发只支持开关，不支持数量", extra: {}, message: "用户许可证不可用，请检查许可证后重试", type: "error" } };
      if (workflows.some((w) => w.workflow_key === body.name)) return bad("workflow already exists");
      workflows.push({ workflow_key: body.name, workflow_name: body.display_name || body.name, description: body.description ?? "", update_by: "mock", update_time: nowSec(), type: "custom", concurrency_limit: body.concurrency_limit, params: body.params ?? [], stages: body.stages ?? [] });
      tasks[body.name] = []; return ok({});
    }
    if (method === "PUT" && seg.length === 3) {
      const w = workflows.find((x) => x.workflow_key === name);
      if (!w) return nf("workflow not found");
      Object.assign(w, { concurrency_limit: body.concurrency_limit ?? w.concurrency_limit, workflow_name: body.display_name || w.workflow_name, description: body.description ?? "", params: body.params ?? [], stages: body.stages ?? [], update_time: nowSec() }); return ok({});
    }
    if (method === "DELETE" && seg.length === 2) {
      const i = workflows.findIndex((x) => x.workflow_key === query.workflowKey);
      if (i < 0) return nf("workflow not found");
      workflows.splice(i, 1); return ok({});
    }
    if (method === "GET" && name === "task") {
      const wf = String(query.workflowKey ?? ""), id = Number(query.taskId);
      const w = workflows.find((x) => x.workflow_key === wf), t = (tasks[wf] ?? []).find((x) => x.task_id === id);
      if (!w || !t) return { status: 500, data: { code: 500, description: "mongo: no documents in result", message: "Internal Error: " } };
      const running = t.status === "running";
      return ok({
        task_id: t.task_id, workflow_key: wf, workflow_name: w.workflow_name, project_key: "demo", params: [], status: t.status, remark: "", task_creator: t.task_creator,
        create_time: t.create_time, start_time: t.start_time, end_time: t.end_time,
        stages: w.stages.map((st, si) => ({
          name: st.name, status: running ? (si <= 1 ? "running" : "") : t.status, start_time: t.start_time, end_time: t.end_time, parallel: false, error: "",
          jobs: st.jobs.map((j) => ({ name: `job-0-${si}-0-${j.name}`, key: j.name, display_name: j.name, origin_name: j.name, type: j.type, status: running ? (si <= 1 ? "running" : "") : t.status, start_time: t.start_time, end_time: t.end_time, cost_seconds: t.end_time ? t.end_time - t.start_time : 0, error: t.status === "failed" ? "exit status 1" : "", spec: { repos: [], image: "", package: "", service_name: "", service_module: "", envs: [] } })),
        })),
      });
    }
    if (method === "DELETE" && name === "task") {
      const t = (tasks[String(query.workflowKey)] ?? []).find((x) => x.task_id === Number(query.taskId));
      if (!t) return nf("task not found");
      t.status = "cancelled"; t.end_time = nowSec(); return ok({});
    }
    if (method === "GET" && seg[3] === "detail") {
      const w = workflows.find((x) => x.workflow_key === name);
      return w ? ok({ workflow_key: w.workflow_key, workflow_name: w.workflow_name, project_key: "demo", description: w.description, params: w.params, stages: w.stages, concurrency_limit: w.concurrency_limit ?? 1 }) : nf("workflow not found");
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
      if (!wf || !body?.project_key) return bad("project_key and workflow_key are required");
      const list = (tasks[wf] ??= []);
      const task_id = (list[0]?.task_id ?? 0) + 1;
      list.unshift(mkTask(task_id, "running", "mock", 0, 0));
      return ok({ project_name: body.project_key, workflow_name: wf, task_id });
    }
  }
  return null;
}
