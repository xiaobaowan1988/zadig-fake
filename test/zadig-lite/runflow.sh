#!/bin/bash
# 用法: runflow.sh <workflow> <inputs-json>   触发并等待结束，打印状态和 job 日志
export NO_PROXY=localhost,127.0.0.1; H="Authorization: Bearer lite-test-token"; J="content-type: application/json"; A=localhost:25100
wf=$1; r=$(curl -s -X POST -H "$H" -H "$J" $A/openapi/workflows/custom/task -d "{\"project_key\":\"demo\",\"workflow_key\":\"$wf\",\"inputs\":$2}"); echo "$r"
id=$(echo "$r" | python3 -c 'import sys,json;print(json.load(sys.stdin)["task_id"])') || exit 1
for i in $(seq 1 60); do t=$(curl -s -H "$H" "$A/openapi/workflows/custom/task?workflowKey=$wf&taskId=$id"); st=$(echo "$t" | python3 -c 'import sys,json;print(json.load(sys.stdin).get("status"))'); case $st in passed|failed|cancelled|timeout) break;; esac; sleep 3; done
echo "status=$st"; echo "$t" | python3 -c 'import sys,json;t=json.load(sys.stdin);[print(" ",s["name"],s["status"],[(j["name"],j["status"],j.get("error","")) for j in s["jobs"]]) for s in t["stages"]]'
for j in $(echo "$t" | python3 -c 'import sys,json;t=json.load(sys.stdin);print(" ".join(j["name"] for s in t["stages"] for j in s["jobs"]))'); do echo "--- log $j"; curl -s -H "$H" "$A/openapi/logs/log/v4/workflow/$wf/$id/$j"; done
