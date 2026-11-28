"""假的 GitHub API：记录收到的请求，对 PR 创建返回 201。"""
import http.server, json, sys
LOG = sys.argv[2]
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(s):
        body = json.loads(s.rfile.read(int(s.headers.get('content-length', 0))) or b'{}')
        open(LOG, 'a').write(json.dumps({"path": s.path, "auth": bool(s.headers.get("Authorization")), "body": body}) + "\n")
        if s.path.endswith("/pulls"):
            out, code = {"number": 7, "html_url": "http://github.example/o/r/pull/7"}, 201
        else:
            out, code = {}, 200
        s.send_response(code); s.send_header("content-type", "application/json"); s.end_headers(); s.wfile.write(json.dumps(out).encode())
    def log_message(*a): pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
