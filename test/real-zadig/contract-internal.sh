#!/bin/bash
export NO_PROXY="localhost,127.0.0.1"; B=localhost:8090/api; J="content-type: application/json"
call() { local m=$1 p=$2 d=$3; local out; out=$(curl -s -m 20 -w "\n%{http_code}" -X $m -H "$J" ${d:+-d "$d"} "$B$p"); local code=${out##*$'\n'}; local body=${out%$'\n'*}; printf "%-6s %-92s -> %s  %s\n" "$m" "${p:0:92}" "$code" "$(echo "$body" | tr -d '\n' | cut -c1-230)"; }
POD=$(curl -s "$B/environments/dev/service/service1/pods?projectKey=demo" | python3 -c 'import sys,json;print(json.load(sys.stdin)["pods"][0]["pod_name"])')
echo "pod=$POD"
I=/_internal/aslan/environment
call GET  "$I/operations?projectName=demo&envName=dev&production=false&page=1&pageSize=20"
call GET  "$I/environments/dev/sleep/cron?projectName=demo&production=false"
call PUT  "$I/environments/dev/sleep/cron?projectName=demo&production=false" '{"sleep_cron_enable":true,"sleep_cron":"0 23 * * *","awake_cron_enable":false,"awake_cron":"0 8 * * *"}'
call GET  "$I/environments/dev/sleep/cron?projectName=demo&production=false"
call POST "$I/environments/dev/sleep?projectName=demo&action=enable&production=false" '{}'
sleep 4
call GET  "/environments/dev?projectKey=demo"
call POST "$I/environments/dev/sleep?projectName=demo&action=disable&production=false" '{}'
sleep 6
call POST "$I/kube/dev/pods/$POD/debugcontainer?projectName=demo&production=false&targetContainer=service1" '{}'
call GET  "$I/operations?projectName=demo&envName=dev&production=false&page=1&pageSize=3"
