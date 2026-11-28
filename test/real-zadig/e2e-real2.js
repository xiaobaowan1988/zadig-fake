const { chromium } = require("playwright");
const { execSync } = require("child_process");
const B = "http://localhost:5173";
const kc = (cmd) => { try { return execSync(`kubectl ${cmd}`, { env: { ...process.env, KUBECONFIG: "/etc/kubernetes/admin.conf" }, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim(); } catch (e) { return String(e.stderr || e.message); } };
(async () => {
  const b = await chromium.launch(); const pg = await (await b.newContext({ viewport: { width: 1480, height: 1000 } })).newPage();
  const errs = []; pg.on("pageerror", (e) => errs.push("PAGEERR " + e));
  pg.on("console", (m) => m.type() === "error" && !/Static function|deprecated|circular|Failed to load resource/.test(m.text()) && errs.push(m.text()));
  const bad = []; pg.on("response", (r) => { if (r.status() >= 500) bad.push(`${r.status()} ${r.request().method()} ${r.url().replace(/.*\/api/, "")}`); });
  const ok = (c, m) => { if (!c) throw new Error("FAIL " + m); console.log("ok  " + m); };
  const btn = (n, s = pg) => s.getByRole("button", { name: new RegExp(n.split("").join("\\s*")) });
  const modal = () => pg.locator(".ant-modal:visible").last();
  const pick = async (sel, text) => { await sel.click(); await pg.waitForTimeout(450); await pg.locator(".ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option").filter({ hasText: text }).first().click(); };
  const menu = async (l, i) => { await btn(l).click(); await pg.getByRole("menuitem", { name: i }).click(); };

  await pg.goto(B + "/envs"); await pg.locator(".zd-envtab", { hasText: "dev" }).waitFor();
  // 新建环境：集群/仓库/服务都来自真实接口
  await btn("新建环境").click(); await pg.getByRole("menuitem", { name: "测试环境" }).click(); await pg.waitForTimeout(800);
  await modal().locator("input").first().fill("qa");
  await pick(modal().locator(".ant-form-item", { hasText: "K8s 集群" }).locator(".ant-select"), "local-");
  ok(await modal().locator(".ant-form-item", { hasText: "镜像仓库" }).getByText(/registry\.example\.com/).count() > 0, "create env: registry preselected from real list");
  await btn("创建", modal()).click(); await pg.getByText("环境创建成功").waitFor({ timeout: 20000 });
  await pg.locator(".zd-envtab", { hasText: "qa" }).waitFor(); ok(true, "create env: real environment created");
  ok(/demo-env-qa/.test(kc("get ns")), "create env: real namespace exists in the cluster");
  // 等环境创建完成再改动
  await pg.locator(".zd-info").getByText("正在运行").waitFor({ timeout: 90000 });
  // 新环境默认选中项目下所有服务：先删除 service3（真删，集群里的 Deployment 也会消失），再把它加回来
  await menu("管理服务", "删除服务"); await pick(modal().locator(".ant-select"), "service3"); await pg.keyboard.press("Escape");
  await btn("删除", modal()).click(); await pg.getByText("已删除 1 个服务").waitFor({ timeout: 30000 }); ok(true, "delete service: real env updated");
  for (let i = 0; i < 30 && /service3/.test(kc("-n demo-env-qa get deploy --no-headers")); i++) await pg.waitForTimeout(2000);
  ok(!/service3/.test(kc("-n demo-env-qa get deploy --no-headers")), "delete service: real deployment removed from the cluster");
  await pg.locator(".zd-info").getByText("正在运行").waitFor({ timeout: 60000 });
  await menu("管理服务", "添加服务"); await pick(modal().locator(".ant-select"), "service3"); await pg.keyboard.press("Escape");
  await btn("添加", modal()).click(); await pg.getByText("已添加 1 个服务").waitFor({ timeout: 30000 }); ok(true, "add service: real env updated");
  for (let i = 0; i < 20 && !/service3/.test(kc("-n demo-env-qa get deploy --no-headers")); i++) await pg.waitForTimeout(1500);
  ok(/service3/.test(kc("-n demo-env-qa get deploy --no-headers")), "add service: real deployment created in the cluster");
  await pg.locator(".zd-info").getByText("正在运行").waitFor({ timeout: 60000 });
  // 删除环境（带 isDelete）
  await menu("更多", "删除环境"); await pg.waitForTimeout(500);
  ok(await modal().getByText(/同时删除 K8s 集群中该环境的资源/).count() > 0, "delete env: modal has the isDelete option");
  const reqP = pg.waitForRequest((r) => r.method() === "DELETE" && /\/environments\/qa\?/.test(r.url()));
  await btn("删除", modal()).click(); const req = await reqP;
  ok(/isDelete=true/.test(req.url()), "delete env: request carries isDelete=true → " + req.url().replace(/.*\/api/, ""));
  await pg.getByText("环境已删除").waitFor({ timeout: 30000 }); ok(true, "delete env: real server accepted");
  await pg.waitForTimeout(8000);
  ok(!/demo-env-qa/.test(kc("get ns --no-headers")) || /Terminating/.test(kc("get ns demo-env-qa --no-headers")), "delete env: real namespace removed/terminating");
  console.log("page errors:", errs); console.log("5xx:", bad);
  await b.close();
})().catch((e) => { console.error(String(e).slice(0, 900)); process.exit(1); });
