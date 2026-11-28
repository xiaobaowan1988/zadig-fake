// 前端 UI 对真实 Zadig（本机 aslan + 真实 K8s 集群）的端到端测试
const { chromium } = require("playwright");
const { execSync } = require("child_process");
const B = "http://localhost:5173";
const kc = (cmd) => execSync(`kubectl ${cmd}`, { env: { ...process.env, KUBECONFIG: "/etc/kubernetes/admin.conf" }, encoding: "utf8" }).trim();
(async () => {
  const b = await chromium.launch(); const ctx = await b.newContext({ viewport: { width: 1480, height: 1000 }, acceptDownloads: true }); const pg = await ctx.newPage();
  const errs = []; pg.on("pageerror", (e) => errs.push("PAGEERR " + e));
  pg.on("console", (m) => m.type() === "error" && !/Static function|deprecated|circular|Failed to load resource/.test(m.text()) && errs.push(m.text()));
  const failed = []; pg.on("response", (r) => { if (r.status() >= 500 || r.status() === 404) failed.push(`${r.status()} ${r.request().method()} ${r.url().replace(/.*\/api/, "")}`); });
  const ok = (c, msg) => { if (!c) throw new Error("FAIL " + msg); console.log("ok  " + msg); };
  const btn = (name, scope = pg) => scope.getByRole("button", { name: new RegExp(name.split("").join("\\s*")) });
  const modal = () => pg.locator(".ant-modal:visible").last();
  const esc = async () => { await pg.waitForTimeout(500); await pg.keyboard.press("Escape"); await pg.waitForTimeout(600); };
  const pick = async (sel, text) => { await sel.click(); await pg.waitForTimeout(450); await pg.locator(".ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option").filter({ hasText: text }).first().click(); };

  /* ===== 环境页（真实数据） ===== */
  await pg.goto(B + "/envs"); await pg.locator(".zd-envtab", { hasText: "dev" }).waitFor();
  await pg.getByText("service3").first().waitFor();
  ok(await pg.locator(".zd-info").getByText("正在运行").count() > 0, "env status 'success' shown as 正在运行");
  ok(await pg.getByText("状态(3/3)").count() > 0, "service status counts: 3/3 running (lowercase 'running' recognised)");
  await pg.locator("td", { hasText: /busybox:1\.(35|36)/ }).first().waitFor({ timeout: 15000 }); ok(true, "image column filled from pods (env detail has containers: [])");
  ok(await pg.locator(".zd-status:not(.warn):not(.mute)").count() >= 3, "running badges are green");

  /* ===== 服务详情：扩缩容 / 镜像 / 事件 / 导出 ===== */
  await pg.getByText("service1").first().click(); await pg.getByText("实例名称").first().waitFor();
  const before = Number(kc("-n demo-env-dev get deploy service1 -o jsonpath='{.spec.replicas}'").replace(/'/g, ""));
  await pg.locator(".zd-stepper button").nth(1).click();
  await pg.waitForFunction((n) => document.querySelector(".zd-stepper span")?.textContent === String(n), before + 1, { timeout: 20000 });
  ok(Number(kc("-n demo-env-dev get deploy service1 -o jsonpath='{.spec.replicas}'").replace(/'/g, "")) === before + 1, `scale: real deployment replicas ${before} → ${before + 1}`);
  await pg.locator(".zd-stepper button").nth(0).click(); await pg.waitForTimeout(2500);
  await pg.locator(".ant-btn-circle").first().click();
  await pg.getByPlaceholder("registry/ns/app:tag").fill("mirror.gcr.io/library/busybox:1.36");
  await btn("更新", modal()).click(); await pg.getByText("镜像已更新").waitFor();
  await pg.waitForTimeout(1500);
  ok(kc("-n demo-env-dev get deploy service1 -o jsonpath='{.spec.template.spec.containers[0].image}'").includes("busybox:1.36"), "image update: real deployment image changed");
  await pg.getByRole("button", { name: /查看事件/ }).first().click(); await pg.getByText("ScalingReplicaSet").first().waitFor(); ok(true, "real k8s events listed"); await esc();
  const [dl] = await Promise.all([pg.waitForEvent("download"), btn("Yaml 导出").click()]);
  const fs = require("fs"); const yaml = fs.readFileSync(await dl.path(), "utf8");
  ok(dl.suggestedFilename() === "service1.yaml" && /kind: Deployment/.test(yaml) && /name: service1/.test(yaml), "yaml export is real YAML text (not JSON-parsed)");

  /* ===== 终端 / 调试容器 / 日志 ===== */
  await pg.waitForTimeout(8000); await pg.reload(); await pg.getByText("实例名称").first().waitFor();
  const pods = await pg.getByText("实例名称").count(); ok(pods >= 1, `pods listed from real cluster (${pods})`);
  await pg.locator(".zd-pod.ctr").first().getByRole("button", { name: /调\s*试/ }).click();
  await pg.getByText("已连接").waitFor({ timeout: 15000 });
  await pg.getByTestId("terminal").click(); await pg.keyboard.type("echo real-terminal-ok"); await pg.keyboard.press("Enter");
  await pg.locator(".xterm-rows").getByText("real-terminal-ok", { exact: true }).waitFor({ timeout: 10000 }); ok(true, "terminal: real shell round trip in a real pod");
  await pg.keyboard.type("exit"); await pg.keyboard.press("Enter"); await pg.getByText("已断开").waitFor(); await modal().locator(".ant-modal-close").click(); await pg.waitForTimeout(600);
  await btn("启动调试容器").first().click(); await pg.getByText(/调试容器已启动/).first().waitFor({ timeout: 15000 });
  ok(/zadig-debug/.test(kc("-n demo-env-dev get pods -o jsonpath='{.items[*].spec.ephemeralContainers[*].name}'")), "debug container: real ephemeral container created in cluster");
  await pg.goto(B + "/envs/dev/services/service3"); await pg.getByText("实例名称").first().waitFor();
  await pg.locator(".zd-pod.ctr").first().getByRole("button", { name: /实时日志/ }).click();
  await pg.getByTestId("log-box").getByText(/tick \d+/).first().waitFor({ timeout: 15000 }); ok(true, "live logs: real SSE lines from a real pod");
  await esc();

  /* ===== 环境页：变更记录 / 睡眠 / 许可证功能的报错 ===== */
  await pg.goto(B + "/envs/dev"); await pg.getByText("service3").first().waitFor();
  await pg.locator(".zd-info .anticon-file-text").click(); await pg.getByText("启动调试容器 · 环境").first().waitFor({ timeout: 10000 }); ok(true, "change log: real operation log lists 启动调试容器"); await pg.locator(".ant-drawer-close").click(); await pg.waitForTimeout(600);
  await btn("更多").click(); await pg.getByRole("menuitem", { name: "睡眠与唤醒" }).click(); await pg.waitForTimeout(500);
  await btn("立即睡眠", modal()).click(); await pg.getByText("已睡眠", { exact: true }).first().waitFor({ timeout: 15000 }); ok(true, "sleep: env status shows 已睡眠");
  ok(Number(kc("-n demo-env-dev get deploy service3 -o jsonpath='{.spec.replicas}'").replace(/'/g, "")) === 0, "sleep: real deployments scaled to 0");
  await btn("更多").click(); await pg.getByRole("menuitem", { name: "睡眠与唤醒" }).click(); await pg.waitForTimeout(500);
  await btn("立即唤醒", modal()).click(); await pg.getByText("已唤醒").waitFor(); await pg.waitForTimeout(3000); ok(true, "wake");
  await btn("更新全局变量").click(); await pg.waitForTimeout(400); await btn("添加变量", modal()).click();
  await modal().getByPlaceholder("Key").fill("REGION"); await modal().getByPlaceholder("Value").fill("cn");
  await btn("更新", modal()).click(); await pg.getByText(/许可证/).first().waitFor({ timeout: 8000 });
  ok(!(await pg.getByText(/"code":7050/).count()), "license-gated feature shows a readable message, not raw JSON");
  await modal().locator(".ant-modal-close").click(); await pg.waitForTimeout(600);

  /* ===== 工作流（真实数据） ===== */
  await pg.goto(B + "/workflows"); await pg.getByText("部署服务").first().waitFor();
  await pg.locator(".zd-stagechain", { hasText: "部署" }).first().waitFor(); ok(true, "workflow list with stage chain from real detail");
  await pg.locator(".zd-wfgroup", { hasText: "部署服务" }).getByRole("button", { name: /执\s*行/ }).click();
  await pg.getByText("Job 配置").waitFor();
  ok(await pg.locator('input[value="1.0.0"]').count() > 0, "run form: real preset param default VERSION=1.0.0");
  await pg.getByText("deploy-svc").first().click(); await pg.waitForTimeout(500);
  ok(await pg.getByText(/service1\/service1/).count() > 0, "run form: deploy candidates from real env_options");
  
  await pg.getByPlaceholder(/registry\/ns\/app:tag/).first().fill("mirror.gcr.io/library/busybox:1.35");
  await btn("执行", modal()).click(); await pg.getByText("已触发").waitFor({ timeout: 15000 });
  await pg.goto(B + "/workflows/deploy-flow"); await pg.locator(".ant-tag", { hasText: "passed" }).first().waitFor({ timeout: 30000 }); ok(true, "workflow task ran for real and passed");
  ok(kc("-n demo-env-dev get deploy service1 -o jsonpath='{.spec.template.spec.containers[0].image}'").includes("busybox:1.35"), "workflow deploy changed the real image to 1.35");
  // 编辑器：默认并发=1，创建成功
  await pg.goto(B + "/workflows"); await btn("新建工作流").click(); await pg.getByText("基本信息").waitFor();
  await pg.getByPlaceholder("支持中文，项目内唯一").fill("UI 创建"); await pg.getByPlaceholder(/小写字母、数字、中划线/).fill("ui-made");
  await pg.getByPlaceholder("阶段名称").fill("阶段一"); await btn("保存").click(); await pg.getByText("工作流已创建").waitFor({ timeout: 10000 }); ok(true, "editor: create succeeds with default concurrency_limit (was rejected before the fix)");
  await pg.locator(".zd-wfgroup", { hasText: "UI 创建" }).locator(".anticon-setting").click(); await pg.getByPlaceholder("支持中文，项目内唯一").waitFor(); await pg.waitForTimeout(600);
  await pg.getByPlaceholder("支持中文，项目内唯一").fill("UI 创建2"); await btn("保存").click(); await pg.getByText("工作流已保存").waitFor({ timeout: 10000 }); ok(true, "editor: update works on real server");
  await pg.locator(".zd-wfgroup", { hasText: "UI 创建2" }).locator(".anticon-more").click(); await pg.getByRole("menuitem", { name: "删除" }).click(); await pg.getByRole("button", { name: /^删\s*除$/ }).click();
  await pg.getByText("已删除").first().waitFor(); ok(true, "editor: delete works on real server");

  console.log("page errors:", errs); console.log("5xx/404 responses:", failed);
  await b.close();
})().catch((e) => { console.error(String(e).slice(0, 900)); process.exit(1); });
