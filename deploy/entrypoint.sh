#!/bin/sh
# 单容器双进程：app(8080 内部) + nginx(80 对外)。
# 任一进程退出则容器退出（交给 restart 策略）；SIGTERM 转发给两个子进程。
/app/server & app=$!
nginx -g 'daemon off;' & ngx=$!
trap 'kill -TERM $app $ngx 2>/dev/null' TERM INT
while kill -0 $app 2>/dev/null && kill -0 $ngx 2>/dev/null; do sleep 2; done
kill $app $ngx 2>/dev/null
wait
