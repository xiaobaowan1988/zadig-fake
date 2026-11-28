export ZLITE_ADDR=:25100 ZLITE_DB=/home/user/zadig-run/lite/zlite.db ZLITE_TOKEN=lite-test-token
export KUBECONFIG=/etc/kubernetes/admin.conf
export ZLITE_NAMESPACE=zlite-jobs
export S3_ENDPOINT=192.0.2.2:9000 S3_AK=minioadmin S3_SK=minioadmin S3_BUCKET=zlite
export BUILD_BASE_IMAGE='mirror.gcr.io/library/buildpack-deps:${BuildOS}-scm'
export NO_PROXY="localhost,127.0.0.1,192.0.2.2,10.96.0.0/12,10.244.0.0/16" no_proxy="localhost,127.0.0.1,192.0.2.2,10.96.0.0/12,10.244.0.0/16"
export DIND_IMAGE=mirror.gcr.io/library/docker:dind
