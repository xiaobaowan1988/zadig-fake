// 构建流水线（在集群里起 Pod 跑，缓存走 MinIO）的 UI 端到端测试
const { chromium } = require("playwright");
const { execSync } = require("child_process");
const B = "http://localhost:5173";
const sh = (c) => execSync(c, { encoding: "utf8", env: { ...process.env, KUBECONFIG: "/etc/kubernetes/admin.conf" } }).trim();
const minio = (py) => sh(`python3 - <<'PYEOF'\nimport boto3\ns3=boto3.client("s3",endpoint_url="http://127.0.0.1:9000",aws_access_key_id="minioadmin",aws_secret_access_key="minioadmin",region_name="us-east-1")\n${py}\nPYEOF`);
const KEY = "build-flow/cache/service1/service1/zadig-build-cache.tar.gz";
(async () => {
  const b = await chromium.launch(); const pg = await (await b.newContext({ viewport: { width: 1480, height: 1000 } })).newPage();
  const errs = []; pg.on("pageerror", (e) => errs.push("PAGEERR " + e));
  pg.on("console", (m) => m.type() === "error" && !/Static function|deprecated|circular|Failed to load resource/.test(m.text()) && errs.push(m.text()));
  const bad = []; pg.on("response", (r) => { if (r.status() >= 500) bad.push(`${r.status()} ${r.request().method()} ${r.url().replace(/.*\/api/, "")}`); });
  const ok = (c, m) => { if (!c) throw new Error("FAIL " + m); console.log("ok  " + m); };
  const btn = (n, s = pg) => s.getByRole("button", { name: new RegExp(n.split("").join("\\s*")) });
  const modal = () => pg.locator(".ant-modal:visible").last();

  async function runViaUi() {
    await pg.goto(B + "/workflows"); await pg.getByText("构建流水线").first().waitFor();
    await pg.locator(".zd-wfgroup", { hasText: "构建流水线" }).getByRole("button", { name: /执\s*行/ }).click();
    await pg.getByText("Job 配置").waitFor(); await pg.getByText("build-svc").first().click(); await pg.waitForTimeout(600);
    ok(await modal().getByText("https://registry.example.com/demo").count() > 0, "run form: registry preselected from the build job's docker_registry_id");
    await modal().locator(".ant-checkbox-wrapper", { hasText: "service1 / service1" }).click();
    await btn("执行", modal()).click(); await pg.getByText("已触发").waitFor({ timeout: 15000 });
    await pg.goto(B + "/workflows/build-flow"); await pg.locator("td a", { hasText: "#" }).first().waitFor();
    const link = pg.locator("td a", { hasText: "#" }).first(); const id = (await link.innerText()).replace("#", ""); await link.click();
    await pg.getByText("阶段与任务").waitFor();
    await pg.locator(".ant-tag", { hasText: /^passed$/ }).first().waitFor({ timeout: 120000 });
    return id;
  }
  async function readLog() {
    await btn("查看日志").first().click(); await pg.getByTestId("job-log").getByText(/Job Status/).waitFor({ timeout: 30000 });
    const text = await pg.getByTestId("job-log").innerText(); await pg.locator(".ant-drawer-close").click(); await pg.waitForTimeout(600); return text;
  }

  // 1) 清掉 MinIO 里的缓存 → 第一次必然未命中
  minio(`s3.delete_object(Bucket="zadig", Key="${KEY}")`);
  ok(!/zadig-build-cache/.test(minio(`print([o["Key"] for o in s3.list_objects_v2(Bucket="zadig").get("Contents", [])])`)), "MinIO: cache object removed before the first run");
  const id1 = await runViaUi(); ok(true, `run #${id1} via UI passed (real Pod in the cluster)`);
  const log1 = await readLog();
  ok(/CACHE-MISS/.test(log1) && /NoSuchKey|404/.test(log1), "UI log viewer: first run shows cache MISS (download from MinIO → NoSuchKey)");
  ok(/Start tar archive zadig-build-cache\.tar\.gz/.test(log1) && /Job Status: success/.test(log1), "UI log viewer: cache archived + job success");
  const size = Number(minio(`print(s3.head_object(Bucket="zadig", Key="${KEY}")["ContentLength"])`));
  ok(size > 1_900_000, `MinIO: cache archive uploaded by the executor in the Pod (${size} bytes)`);

  // 2) 第二次：命中
  const id2 = await runViaUi(); ok(Number(id2) > Number(id1), `run #${id2} via UI passed`);
  const log2 = await readLog();
  ok(/CACHE-HIT marker=written-\d+/.test(log2) && !/NoSuchKey/.test(log2), "UI log viewer: second run shows cache HIT (restored from MinIO)");
  ok(/2000000 .*blob\.bin/.test(log2.replace(/\s+/g, " ")) || /blob\.bin/.test(log2), "cache content restored (blob.bin present)");

  // 3) 任务详情页：阶段/任务状态与耗时
  ok(await pg.getByText("构建").first().count() > 0 && await pg.getByText("构建", { exact: true }).count() > 0, "task detail: stage and job rows rendered from the real task");
  console.log("page errors:", errs); console.log("5xx:", bad);
  await b.close();
})().catch((e) => { console.error(String(e).slice(0, 900)); process.exit(1); });
