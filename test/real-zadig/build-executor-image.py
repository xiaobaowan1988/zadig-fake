#!/usr/bin/env python3
"""
手工拼 Zadig 的 executor 镜像（没有 Docker 时用）：busybox（静态）+ /app/reaper + /app/jobexecutor，导入 K8s 的 containerd。

真实镜像（docker/executor.Dockerfile）是 alpine + 这两个二进制；任务 Pod 的 init 容器只做 `cp /app/* /executor`，
所以只要有 sh、cp 和这两个文件即可。用法：
  apt install busybox-static
  CGO_ENABLED=0 go build -o bin/reaper ./cmd/reaper/main.go && CGO_ENABLED=0 go build -o bin/jobexecutor ./cmd/jobexecutor/main.go   # 在 Zadig 源码里
  python3 build-executor-image.py            # 在放着 bin/ 的目录里运行，生成 executor.tar
  ctr -a /run/k8s-containerd/containerd.sock -n k8s.io images import executor.tar
然后 aslan 的环境变量设 EXECUTOR_IMAGE=docker.io/zadig-local/executor:dev IMAGE_PULL_POLICY=IfNotPresent。
"""
import tarfile, io, json, hashlib, os

layer = io.BytesIO()
with tarfile.open(fileobj=layer, mode="w") as t:
    for d in ["bin", "app", "tmp", "root"]:
        i = tarfile.TarInfo(d); i.type = tarfile.DIRTYPE; i.mode = 0o755; t.addfile(i)
    t.add("/bin/busybox", arcname="bin/busybox", filter=lambda i: (setattr(i, "mode", 0o755), i)[1])
    for cmd in ["sh", "cp", "cat", "mkdir", "ls", "mv", "rm", "echo", "sleep", "date", "env", "tar", "sed", "grep", "wc", "head", "tail", "touch", "chmod", "ln", "pwd", "true", "false", "test", "find", "sort", "id", "uname"]:
        i = tarfile.TarInfo(f"bin/{cmd}"); i.type = tarfile.SYMTYPE; i.linkname = "busybox"; i.mode = 0o755; t.addfile(i)
    for b in ["reaper", "jobexecutor"]:
        t.add(f"bin/{b}", arcname=f"app/{b}", filter=lambda i: (setattr(i, "mode", 0o755), i)[1])
data = layer.getvalue()
config = {"architecture": "amd64", "os": "linux", "config": {"Cmd": ["/bin/sh"], "WorkingDir": "/app", "Env": ["PATH=/bin"]},
          "rootfs": {"type": "layers", "diff_ids": ["sha256:" + hashlib.sha256(data).hexdigest()]}}
cfg = json.dumps(config).encode()
cfg_name = hashlib.sha256(cfg).hexdigest() + ".json"
with tarfile.open("executor.tar", "w") as t:
    def put(name, b):
        i = tarfile.TarInfo(name); i.size = len(b); t.addfile(i, io.BytesIO(b))
    put("layer0/layer.tar", data)
    put(cfg_name, cfg)
    put("manifest.json", json.dumps([{"Config": cfg_name, "RepoTags": ["zadig-local/executor:dev"], "Layers": ["layer0/layer.tar"]}]).encode())
print("executor.tar", os.path.getsize("executor.tar") // 1024, "KB")
