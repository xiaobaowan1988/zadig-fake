export ZLITE_ADDR=:25100 ZLITE_DB=/home/user/zadig-run/lite/zlite.db ZLITE_TOKEN=lite-test-token
export KUBECONFIG=/etc/kubernetes/admin.conf
export ZLITE_NAMESPACE=zlite-jobs
export S3_ENDPOINT=192.0.2.2:9000 S3_AK=minioadmin S3_SK=minioadmin S3_BUCKET=zlite
export BUILD_BASE_IMAGE='mirror.gcr.io/library/buildpack-deps:${BuildOS}-scm'
export NO_PROXY="localhost,127.0.0.1,192.0.2.2,10.96.0.0/12,10.244.0.0/16" no_proxy="localhost,127.0.0.1,192.0.2.2,10.96.0.0/12,10.244.0.0/16"
export BUILDKIT_IMAGE=mirror.gcr.io/moby/buildkit:v0.23.2
export ZLITE_ARGOCD_SERVER=https://10.107.106.154 ZLITE_ARGOCD_INSECURE=true ZLITE_ARGOCD_PASSWORD="$(kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath={.data.password} | base64 -d)"
export ZLITE_GITOPS_REPO=git://gitops.zlite-jobs:9418/config.git ZLITE_GITOPS_PUSH_URL=git://10.98.64.252:9418/config.git
export BUILDKIT_ADDR=tcp://buildkitd-rootless.zlite-jobs:1234
