#!/bin/bash
# 重新编译并重启 zadig-lite
cd /home/user/zadig-fake/backend && export GOFLAGS=-mod=mod GOTOOLCHAIN=go1.25.9 && go build -o $(dirname "$0")/zlite ./cmd/zlite || exit 1
pkill -x zlite; sleep 1
cd $(dirname "$0") && . ./env.sh && (nohup ./zlite >> zlite.log 2>&1 &)
sleep 3; curl -s localhost:25100/api/health; echo
