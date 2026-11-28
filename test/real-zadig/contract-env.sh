#!/bin/bash
# 用前端发出的同样的请求，经 BFF 打真实 Zadig，打印状态码和响应摘要
export NO_PROXY="localhost,127.0.0.1"; B=localhost:8090/api; J="content-type: application/json"
call() { local m=$1 p=$2 d=$3; local out; out=$(curl -s -w "\n%{http_code}" -X $m -H "$J" ${d:+-d "$d"} "$B$p"); local code=${out##*$'\n'}; local body=${out%$'\n'*}; printf "%-6s %-78s -> %s  %s\n" "$m" "${p:0:78}" "$code" "$(echo "$body" | tr -d '\n' | cut -c1-200)"; }
P="projectKey=demo"
call GET  "/environments/dev/service/service1/pods?$P"
call POST "/environments/scale?$P" '{"project_key":"demo","env_key":"dev","service_name":"service1","workload_name":"service1","workload_type":"Deployment","target_replicas":2}'
call POST "/environments/dev/service/service1/restart?$P" '{}'
call POST "/environments/image/deployment/dev?$P" '{"product_name":"demo","env_name":"dev","service_name":"service1","name":"service1","container_name":"service1","image":"mirror.gcr.io/library/busybox:1.35"}'
call GET  "/environments/kube/events?$P&envName=dev&type=Deployment&name=service1&production=false"
call GET  "/environments/service/yaml?$P&envName=dev&serviceName=service1&production=false"
call GET  "/environments/dev/envcfgs?$P&type=ConfigMap"
call POST "/environments/dev/envcfgs?$P" '{"name":"extra-cm","common_env_cfg_type":"ConfigMap","yaml_data":"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: extra-cm\ndata:\n  k: v\n","product_name":"demo","env_key":"dev"}'
call GET  "/environments/dev/envcfgs?$P&type=ConfigMap"
call GET  "/environments/dev/envcfg/extra-cm?$P&type=ConfigMap"
call DELETE "/environments/dev/envcfg/extra-cm?$P&type=ConfigMap" '{}'
call PUT  "/environments/dev/variable?$P" '{"global_variables":[{"key":"REGION","value":"cn","type":"string"}]}'
call GET  "/environments/dev?$P"
call PUT  "/environments/dev/services?$P" '{"service_list":[{"service_name":"service1","variable_kvs":[]}]}'
call POST "/environments/service/yaml?$P" '{"env_key":"dev","service_list":[{"service_name":"service2"}]}'
