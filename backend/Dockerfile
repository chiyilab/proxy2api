# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=build /out/server /app/server
# sqlite 数据文件落到卷上，容器重建不丢号池/日志/设置
VOLUME /data
ENV PORT=8080 \
    SQLITE_PATH=/data/vivid2api.db
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
  CMD wget -qO- http://127.0.0.1:8080/livez >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/app/server"]
