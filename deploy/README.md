# 部署

```bash
docker build -t <仓库>/zadig-lite:<tag> backend
docker build -t <仓库>/zadig-console:<tag> .
docker push ...
# 改 deploy/zadig-console.yaml 里的镜像和 Secret，然后
kubectl apply -f deploy/zadig-console.yaml
kubectl apply -f deploy/buildkitd.yaml     # 构建镜像用的独立 rootless buildkitd（不要特权，要求内核支持用户命名空间；只在集群内部暴露）
```

- 登录用的是 Zadig 现有账号：前端/BFF 直接读 Zadig 的 `user` MySQL 库（`user`、`user_login` 表，bcrypt 校验），
  所以 **Zadig 的 MySQL 要保留**；只用到这两张表，且只读。没有开启 MFA 的账号才能登录；任何能登录的账号都有全部权限（没有角色区分）。
- 访问入口是 `zadig-console` 这个 Service（需要的话自己加 Ingress，并在 Ingress 上开 HTTPS，Cookie 会在 HTTPS 下自动带 Secure）。
- 备份：`zadig-lite-data` 这块卷（SQLite 数据库）定期快照即可。重启 zadig-lite 时，进行中的任务会被标成失败。
- 这些镜像和清单我没有在真实的镜像仓库里构建、推送过；Dockerfile 里的步骤和本地构建命令一致，首次使用请先试构建。
