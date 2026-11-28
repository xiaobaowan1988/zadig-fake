#!/bin/bash
# Agent 修复链路的本机端到端测试：3 个探针 × 3 种"Agent"，需要集群里已装 CRD（kubectl apply -f operator/config/crd/）。
# 预期：api-dry → Verified（第一次被策略拒绝，看到反馈后第二次改对，dry-run 不开 PR）
#      api-live → PROpened（推 auto-fix/* 分支 + draft PR，main 不变）
#      api-bad → Failed，Incident 变成 Escalated
set -e
cd "$(dirname "$0")"; ROOT=$(cd ../.. && pwd)
export KUBECONFIG=${KUBECONFIG:-/etc/kubernetes/admin.conf} GOFLAGS=-mod=mod
(cd $ROOT/operator && go build -o /tmp/zadig-operator ./cmd/operator && go build -o /tmp/fixer ./cmd/fixer)
./setup.sh
pkill -f /tmp/zadig-operator || true; pkill -f fake_github.py || true; pkill -f fake_zlite.py || true
rm -f /tmp/e2e/gh.log
(setsid nohup python3 fake_github.py 9955 /tmp/e2e/gh.log >/dev/null 2>&1 < /dev/null &)
(setsid nohup python3 fake_zlite.py 9966 >/dev/null 2>&1 < /dev/null &)
kubectl create ns zadig-ops 2>/dev/null || true
kubectl -n zadig-ops create secret generic zlite-token --from-literal=token=x 2>/dev/null || true
kubectl -n zadig-ops delete hp,incidents,fixproposals --all >/dev/null 2>&1 || true
(POD_NAMESPACE=zadig-ops setsid nohup /tmp/zadig-operator --fixer-runner=local --fixer-bin=/tmp/fixer > /tmp/operator.log 2>&1 < /dev/null &)
probe() { cat <<YAML
apiVersion: ops.zadig-lite.io/v1alpha1
kind: HealthProbe
metadata: { name: $1, namespace: zadig-ops }
spec:
  type: synthetic
  intervalSeconds: 600
  failureThreshold: 1
  target: { url: "http://127.0.0.1:9966", tokenSecretRef: { name: zlite-token } }
  synthetic: { project: demo, clusterID: "c", registryID: "r", services: [svc] }
  autofix:
    enabled: true
    dryRun: $3
    maxAttempts: $4
    repo: { url: "file:///tmp/e2e/remote.git", pushURL: "file:///tmp/e2e/remote.git", baseBranch: main, slug: o/r, apiURL: "http://127.0.0.1:9955" }
    agent: { command: "E_PATCH_DIR=/tmp/e2e /tmp/e2e/$2", timeoutSeconds: 300 }
    verify: { workdir: backend }
YAML
}
{ probe api-dry agent-learns.sh true 2; echo ---; probe api-live agent-good.sh false 2; echo ---; probe api-bad agent-bad.sh true 2; } | kubectl apply -f - >/dev/null
for i in $(seq 1 150); do p=$(kubectl -n zadig-ops get fp --no-headers 2>/dev/null | awk '{print $3}' | grep -cE "^(Verified|PROpened|Failed)$" || true); [ "$p" -ge 3 ] && break; sleep 3; done
kubectl -n zadig-ops get fp; kubectl -n zadig-ops get incidents
echo "--- remote branches (main must stay at the base commit):"; git -C /tmp/e2e/remote.git for-each-ref --format='%(refname) %(objectname:short)'
echo "--- requests the fake GitHub received:"; cat /tmp/e2e/gh.log | cut -c1-200
pkill -f /tmp/zadig-operator; pkill -f fake_github.py; pkill -f fake_zlite.py
