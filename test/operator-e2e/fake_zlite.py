"""假的 zadig-lite：健康检查正常，但"创建环境"对合法请求返回 500——探针会把它判成 code 类缺陷。"""
import http.server, json, sys
class H(http.server.BaseHTTPRequestHandler):
    def _send(s, code, body):
        s.send_response(code); s.send_header("content-type", "application/json"); s.end_headers(); s.wfile.write(json.dumps(body).encode())
    def do_GET(s):
        if s.path.startswith("/api/health"): return s._send(200, {"status": "ok"})
        s._send(404, {"message": "Not Found"})
    def do_POST(s):
        s.rfile.read(int(s.headers.get('content-length', 0)))
        if s.path.startswith("/openapi/environments"): return s._send(500, {"code": 500, "message": "Internal Error", "description": "runtime error: invalid memory address or nil pointer dereference"})
        s._send(200, {"message": "success"})
    def do_DELETE(s): s._send(404, {"message": "Not Found"})
    def log_message(*a): pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
