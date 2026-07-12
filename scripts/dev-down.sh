#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if [[ -f .dev/frontend.pid ]]; then
  pid=$(cat .dev/frontend.pid)
  if kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    echo "stopped frontend (pid $pid)"
  fi
  rm -f .dev/frontend.pid
fi

docker compose stop backend
echo "stopped backend container (postgres still running — use 'docker compose down' to stop all)"
