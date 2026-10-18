# syntax=docker/dockerfile:1
# 单容器全量部署：Go 后端(8080 内部) + nginx(80 对外，托管前端 + 反代 /cell /v1)
FROM golang:1.26-alpine AS app
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/server ./cmd/server

FROM node:22-alpine AS web
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ .
RUN npm run build

FROM nginx:1.27-alpine
RUN apk add --no-cache ca-certificates tzdata
COPY --from=app /out/server /app/server
COPY --from=web /src/dist /usr/share/nginx/html
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY deploy/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh && mkdir -p /data
# sqlite 落 /data，挂卷持久化（不挂则容器重建丢数据）
VOLUME /data
ENV PORT=8080 \
    SQLITE_PATH=/data/vivid2api.db
EXPOSE 80
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD wget -qO- http://127.0.0.1/livez >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/entrypoint.sh"]
