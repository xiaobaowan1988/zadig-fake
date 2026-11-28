#!/bin/bash
# 给 zadig-lite 造测试数据：和对真实 Zadig 用的一样（项目 demo、仓库、service1-3），环境在 lite-dev 命名空间
export NO_PROXY="localhost,127.0.0.1"; A=${A:-localhost:25100}; H="Authorization: Bearer ${TOKEN:-lite-test-token}"; J="content-type: application/json"
post() { curl -s -w " -> %{http_code}\n" -X POST -H "$H" -H "$J" "$A$1" -d "$2" | cut -c1-240; }
post /openapi/projects/project '{"project_name":"demo","project_key":"demo","is_public":true,"description":"local test","project_type":"yaml"}'
post /openapi/system/registry '{"address":"https://registry.example.com","provider":"native","namespace":"demo","is_default":true,"access_key":"u","secret_key":"p","enable_tls":false}'
mk() { python3 - "$1" "$2" "$3" <<'PY'
import json,sys
n,img,cmd=sys.argv[1:4]
y=f"""apiVersion: apps/v1
kind: Deployment
metadata:
  name: {n}
spec:
  replicas: 1
  selector:
    matchLabels:
      app: {n}
  template:
    metadata:
      labels:
        app: {n}
    spec:
      containers:
      - name: {n}
        image: {img}
        command: {cmd}
"""
print(json.dumps({"service_name":n,"yaml":y,"production":False,"variable_yaml":[]}))
PY
}
for s in service1 service2; do printf "%s: " $s; post "/openapi/service/yaml/raw?projectKey=demo" "$(mk $s mirror.gcr.io/library/busybox:1.36 '["sleep","3600"]')"; done
printf "service3: "; post "/openapi/service/yaml/raw?projectKey=demo" "$(mk service3 mirror.gcr.io/library/busybox:1.36 '["sh","-c","i=0; while true; do i=$((i+1)); echo tick $i; sleep 1; done"]')"
REG=$(curl -s -H "$H" "$A/openapi/system/registry/project?projectKey=demo" | python3 -c 'import sys,json;print(json.load(sys.stdin)[0]["registry_id"])')
echo "registry=$REG"
post "/openapi/environments?projectKey=demo" "{\"production\":false,\"project_key\":\"demo\",\"env_key\":\"dev\",\"cluster_id\":\"0123456789abcdef12345678\",\"namespace\":\"lite-dev\",\"registry_id\":\"$REG\",\"global_variables\":[],\"services\":[{\"service_name\":\"service1\"},{\"service_name\":\"service2\"},{\"service_name\":\"service3\"}]}"
