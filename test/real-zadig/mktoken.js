const crypto = require("crypto");
const b64 = (o) => Buffer.from(typeof o === "string" ? o : JSON.stringify(o)).toString("base64url");
const [uid, secret] = process.argv.slice(2);
const head = b64({ alg: "HS256", typ: "JWT" });
const body = b64({ uid, name: "admin", preferred_username: "admin", email: "admin@example.com", exp: Math.floor(Date.now() / 1000) + 3600 });
console.log(`${head}.${body}.${crypto.createHmac("sha256", secret).update(`${head}.${body}`).digest("base64url")}`);
