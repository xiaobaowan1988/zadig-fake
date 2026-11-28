/** 服务端错误：Zadig 的错误体是 {code, message, description}，把它整理成能直接给用户看的文字 */
export class ApiError extends Error {
  constructor(public status: number, public code: number | undefined, message: string) {
    super(message);
    this.name = "ApiError";
  }
  /** 让 String(e) 直接得到可读文字，而不是 "ApiError: ..." */
  toString() { return this.message; }
}

// 7050：Zadig 的许可证校验失败。这类功能（如全局变量、环境配置、并发数量）需要专业版许可证，不是前端能解决的
const LICENSE_CODE = 7050;

function describe(status: number, text: string): { code?: number; message: string } {
  try {
    const j = JSON.parse(text) as { code?: number; message?: string; description?: string };
    const parts = [j.message, j.description].filter((x): x is string => !!x && x !== "Internal Error: ");
    let msg = parts.join("：") || `请求失败（${status}）`;
    if (j.code === LICENSE_CODE) msg += "（该功能需要在 Zadig 中配置有效的专业版许可证）";
    return { code: j.code, message: msg };
  } catch {
    return { message: text.trim() ? `${status} ${text.trim().slice(0, 200)}` : `服务端错误（${status}，无详情）` };
  }
}

/** 响应可能是 JSON，也可能是纯文本（如导出 YAML）：能解析成 JSON 就返回对象，否则返回文本 */
export async function api<T>(path: string, init?: RequestInit & { json?: unknown }): Promise<T> {
  const res = await fetch("/api" + path, {
    ...init,
    headers: { "Content-Type": "application/json", ...init?.headers },
    body: init?.json !== undefined ? JSON.stringify(init.json) : init?.body,
  });
  const text = await res.text();
  if (res.status === 401) window.dispatchEvent(new Event("zl-unauthorized"));
  if (!res.ok) { const d = describe(res.status, text); throw new ApiError(res.status, d.code, d.message); }
  if (!text) return undefined as T;
  try { return JSON.parse(text) as T; } catch { return text as unknown as T; }
}
