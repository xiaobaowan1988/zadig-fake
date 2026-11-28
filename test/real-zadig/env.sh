# 注意：以下都是本机测试用的值，不是真实凭据。
# 本机真实 Zadig 后端的环境变量（aslan + user），数据库都在 127.0.0.1
export MONGODB_CONNECTION_STRING=mongodb://127.0.0.1:27017
export ASLAN_DB=zadig
export MYSQL_USER=root MYSQL_PASSWORD=zadig123 MYSQL_HOST=127.0.0.1:3306
export MYSQL_USER_DB=user MYSQL_DEX_DB=dex MYSQL_AI_DB=aslan_ai
export REDIS_HOST=127.0.0.1 REDIS_PORT=6379 REDIS_USER_TOKEN_DB=8 REDIS_COMMON_CACHE_DB=9
export SECRET_KEY=local-test-secret-key-0123456789
export BE_POD_NAMESPACE=zadig BE_POD_NAME=aslan-local BE_POD_IP=127.0.0.1
export ADDRESS=http://127.0.0.1:25000
export LOG_LEVEL=info
export HOME_DIR=/home/user/zadig-run/data
# 默认对象存储（本地没有真的 MinIO：只有环境/流水线接口测试，不涉及制品和日志）
export S3STORAGE_AK=minioadmin S3STORAGE_SK=minioadmin S3STORAGE_ENDPOINT=127.0.0.1:9000 S3STORAGE_BUCKET=zadig S3STORAGE_PROTOCOL=http
# 任务 Pod 用的镜像：executor 是本地拼的（busybox + 自己编译的 reaper/jobexecutor）；构建基础镜像指向能拉到的 ubuntu
export EXECUTOR_IMAGE=docker.io/zadig-local/executor:dev IMAGE_PULL_POLICY=IfNotPresent
export BUILD_BASE_IMAGE='mirror.gcr.io/library/buildpack-deps:${BuildOS}-scm'
