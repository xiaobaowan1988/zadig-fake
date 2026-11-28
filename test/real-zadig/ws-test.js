const WebSocket = require("ws");
const [pod, container] = process.argv.slice(2);
const ws = new WebSocket(`ws://localhost:8090/api/_ws/exec?project=demo&env=dev&pod=${pod}&container=${container}&production=false&cols=100&rows=30`);
let out = "";
ws.on("open", () => { setTimeout(() => ws.send(JSON.stringify({ operation: "stdin", data: "echo hello-from-real-pod; hostname; exit\r" })), 600); });
ws.on("message", (m) => { const j = JSON.parse(m.toString()); if (j.operation === "stdout") out += j.data; });
ws.on("close", () => { console.log("closed. output:\n" + out.replace(/\r/g, "").slice(0, 400)); });
ws.on("error", (e) => console.log("ws error", e.message));
setTimeout(() => { ws.close(); }, 8000);
