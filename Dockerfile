# 前端 + BFF（一个镜像）。构建上下文是仓库根目录：docker build -t zadig-console .
FROM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY server/package.json server/
COPY web/package.json web/
RUN npm ci
COPY server server
COPY web web
RUN npm run build

FROM node:22-alpine
WORKDIR /app
COPY package.json package-lock.json ./
COPY server/package.json server/
COPY web/package.json web/
RUN npm ci --omit=dev -w server
COPY --from=build /app/server/dist server/dist
COPY --from=build /app/web/dist web/dist
ENV NODE_ENV=production PORT=8080 WEB_DIR=/app/web/dist
EXPOSE 8080
CMD ["node", "server/dist/index.js"]
