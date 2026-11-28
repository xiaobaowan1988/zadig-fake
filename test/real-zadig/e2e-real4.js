// 运行中的构建任务：实时日志（SSE）和取消
const { chromium } = require("playwright");
const { execSync } = require("child_process");
const B = "http://localhost:5173";
const kc = (c) => { try { return execSync(`kubectl ${c}`, { encoding: "utf8", env: { ...process.env, KUBECONFIG: "/etc/kubernetes/admin.conf" }, stdio: ["ignore", "pipe", "pipe"] }).trim(); } catch (e) { return String(e.stderr || e.message); } };
(async () => {
  const b = await chromium.launch(); const pg = await (await b.newContext({ viewport: { width: 1480, height: 1000 } })).newPage();
  const errs = []; pg.on("pageerror", (e) => errs.push("PAGEERR " + e));
  pg.on("console", (m) => m.type() === "error" && !/Static function|deprecated|circular|Failed to load resource/.test(m.text()) && errs.push(m.text()));
  const ok = (c, m) => { if (!c) throw new Error("FAIL " + m); console.log("ok  " + m); };
  const btn = (n, s = pg) => s.getByRole("button", { name: new RegExp(n.split("").join("\\s*")) });
  const modal = () => pg.locator(".ant-modal:visible").last();

  await pg.goto(B + "/workflows"); await pg.getByText("慢构建").first().waitFor();
  await pg.locator(".zd-wfgroup", { hasText: "慢构建" }).getByRole("button", { name: /执\s*行/ }).click();
  await pg.getByText("Job 配置").waitFor(); await pg.getByText("slow-svc").first().click(); await pg.waitForTimeout(600);
  ok(await modal().locator(".ant-checkbox-wrapper-checked", { hasText: "service2 / service2" }).count() > 0, "run form: service preselected from default_service_and_builds");
  await btn("执行", modal()).click(); await pg.getByText("已触发").waitFor({ timeout: 15000 });
  await pg.goto(B + "/workflows/slow-flow"); const link = pg.locator("td a", { hasText: "#" }).first(); await link.waitFor(); await link.click();
  await pg.getByText("阶段与任务").waitFor();
  await pg.locator(".ant-tag", { hasText: /^running$/ }).first().waitFor({ timeout: 60000 }); ok(true, "task detail: status running (polling)");
  ok(await btn("取消任务").count() > 0, "task detail: cancel button visible while running");
  // 实时日志
  await btn("查看日志").first().click();
  await pg.getByTestId("job-log").getByText(/tick \d+/).first().waitFor({ timeout: 60000 }); ok(true, "live log: tick lines arrive over SSE from the running Pod");
  const n1 = (await pg.getByTestId("job-log").innerText()).match(/tick \d+/g).length; await pg.waitForTimeout(4000);
  const n2 = (await pg.getByTestId("job-log").innerText()).match(/tick \d+/g).length; ok(n2 > n1, `live log keeps growing (${n1} → ${n2} lines)`);
  await pg.locator(".ant-drawer-close").click(); await pg.waitForTimeout(600);
  // 取消
  ok(/build-flow|slow-flow/.test(kc("-n zadig get jobs --no-headers")), "cluster: build Job is running");
  await btn("取消任务").click(); await pg.getByRole("button", { name: /^(确\s*定|OK)$/ }).click(); await pg.getByText("已取消").waitFor({ timeout: 15000 });
  await pg.locator(".ant-tag", { hasText: /^cancelled$/ }).first().waitFor({ timeout: 30000 }); ok(true, "cancel: task status cancelled");
  for (let i = 0; i < 20 && /slow-flow/.test(kc("-n zadig get pods --no-headers")); i++) await pg.waitForTimeout(2000);
  ok(!/slow-flow/.test(kc("-n zadig get jobs --no-headers")), "cancel: real K8s Job removed from the cluster");
  console.log("page errors:", errs); await b.close();
})().catch((e) => { console.error(String(e).slice(0, 900)); process.exit(1); });
