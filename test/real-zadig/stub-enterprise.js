// 本地测试用的 plutus-enterprise 替身：只回答健康检查，并报告"没有许可证"（不声明专业版/企业版）。
// 目的是让 user 服务的用户计数和登录签名检查能返回，不会解锁任何需要许可证的功能。
const http = require("http");
http.createServer((req, res) => {
  const j = (o) => { res.setHeader("content-type", "application/json"); res.end(JSON.stringify(o)); };
  console.log(req.method, req.url);
  if (req.url.endsWith("/health")) return j({ ok: true });
  if (req.url.includes("/license") || req.url.includes("status")) return j({ type: "", status: "uninitialized", user_limit: 0, features: [], created_time: 0, updated_time: 0 });
  if (req.url.includes("signature")) return j({ code: 0 });
  j({});
}).listen(28000, "0.0.0.0", () => console.log("stub plutus-enterprise :28000"));
