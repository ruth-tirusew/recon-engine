#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

mkdir -p .dev/logs backend/data/uploads backend/data/exports

export PATH="${HOME}/.local/go/bin:${PATH}"
[[ -f .env ]] && set -a && source .env && set +a

health() {
  curl -sf -m 2 "http://localhost:$1$2" >/dev/null 2>&1
}

start_backend() {
  if health 8080 /health; then
    echo "backend already running on :8080"
    return
  fi
  echo "starting postgres + backend (docker)..."
  docker compose up -d --build postgres backend
  for _ in $(seq 1 60); do
    if health 8080 /health; then
      echo "backend ready at http://localhost:8080"
      return
    fi
    sleep 1
  done
  echo "backend failed to start — run: docker compose logs backend" >&2
  exit 1
}

start_frontend() {
  if health 5173 /; then
    echo "frontend already running on :5173"
    return
  fi
  if [[ -f .dev/frontend.pid ]] && kill -0 "$(cat .dev/frontend.pid)" 2>/dev/null; then
    echo "stopping stale frontend pid $(cat .dev/frontend.pid)"
    kill "$(cat .dev/frontend.pid)" 2>/dev/null || true
    sleep 1
  fi
  (
    cd frontend
    setsid npm run dev >>"$ROOT/.dev/logs/frontend.log" 2>&1 < /dev/null &
    echo $! >"$ROOT/.dev/frontend.pid"
  )
  echo "starting frontend (pid $(cat .dev/frontend.pid))..."
  for _ in $(seq 1 30); do
    if health 5173 /; then
      echo "frontend ready at http://localhost:5173"
      return
    fi
    sleep 1
  done
  echo "frontend failed to start — see .dev/logs/frontend.log" >&2
  tail -20 .dev/logs/frontend.log >&2 || true
  exit 1
}

start_backend
start_frontend
echo "dev stack is up — backend runs in docker (restart: unless-stopped)"
