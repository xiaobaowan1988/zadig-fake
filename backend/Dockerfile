# zadig-lite 后端。构建上下文是 backend/ 目录：docker build -t zadig-lite backend
FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN GOFLAGS=-mod=mod go mod download
COPY . .
RUN CGO_ENABLED=0 GOFLAGS=-mod=mod go build -o /out/zlite ./cmd/zlite

# 运行时需要 git：环境用 Argo CD 部署时，要把清单提交到配置仓库
FROM alpine:3.20
RUN apk add --no-cache git ca-certificates
COPY --from=build /out/zlite /usr/local/bin/zlite
VOLUME /data
ENV ZLITE_DB=/data/zlite.db ZLITE_LOG_DIR=/data/blob
EXPOSE 25100
ENTRYPOINT ["zlite"]
