#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

check_http() {
  local name=$1 port=$2 path=$3
  if curl -sf -m 2 "http://localhost:${port}${path}" >/dev/null 2>&1; then
    echo "$name: up (http://localhost:$port)"
  else
    echo "$name: down"
  fi
}

docker compose ps postgres backend 2>/dev/null | tail -n +2 || echo "docker: unavailable"
check_http backend 8080 /health
check_http frontend 5173 /

if [[ -f .dev/frontend.pid ]]; then
  pid=$(cat .dev/frontend.pid)
  if kill -0 "$pid" 2>/dev/null; then
    echo "frontend pid: $pid (running)"
  else
    echo "frontend pid: $pid (stale)"
  fi
fi
