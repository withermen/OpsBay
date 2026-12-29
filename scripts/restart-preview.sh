#!/usr/bin/env bash
#
# OpsBay preview restart script.
#
# Idempotent: safe to run repeatedly. It builds the Go backend (and the React
# frontend when present), stops whatever is holding port 2082, starts a fresh
# preview process detached from the terminal, then waits for /health to return
# HTTP 200 before reporting success.
#
# Usage:  ./scripts/restart-preview.sh
# Exit:   0 on healthy start, 1 on any failure (with log tail on stdout).

set -euo pipefail

# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------
PORT="${PORT:-2082}"
HEALTH_URL="http://127.0.0.1:${PORT}/health"
BIN="/tmp/opsbay-preview"
LOG="/tmp/preview.log"
DATA_DIR="${OPSBAY_DATA_DIR:-/tmp/opsbay-data}"
BUILD_TIMEOUT_POLLS=30   # x1s  => up to 30s for /health
PORT_FREE_POLLS=25       # x0.2s => up to 5s for the port to free

log() { printf '[restart-preview] %s\n' "$*"; }
fail() { printf '[restart-preview] ERROR: %s\n' "$*" >&2; exit 1; }

# ---------------------------------------------------------------------------
# 1. Resolve repo root from this script's location (works via symlinks)
# ---------------------------------------------------------------------------
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd -P)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/.." >/dev/null 2>&1 && pwd -P)"
cd "$REPO_ROOT"
log "repo root: ${REPO_ROOT}"

# ---------------------------------------------------------------------------
# 2. Build the backend (fail loudly)
# ---------------------------------------------------------------------------
if [ ! -d "${REPO_ROOT}/cmd/opsbay" ]; then
  fail "cmd/opsbay not found in ${REPO_ROOT}; cannot build backend"
fi

log "building backend -> ${BIN}"
if ! go build -o "$BIN" ./cmd/opsbay; then
  fail "go build ./cmd/opsbay failed"
fi
[ -x "$BIN" ] || fail "build produced no executable at ${BIN}"
log "backend build ok"

# ---------------------------------------------------------------------------
# 3. Build the frontend when web/package.json exists
# ---------------------------------------------------------------------------
if [ -f "${REPO_ROOT}/web/package.json" ]; then
  if [ ! -d "${REPO_ROOT}/web/node_modules" ]; then
    log "installing web dependencies (node_modules missing)"
    npm --prefix web install --no-audit --no-fund || fail "npm install failed"
  else
    log "web/node_modules present, skipping npm install"
  fi

  log "building web bundle"
  npm --prefix web run build || fail "npm run build failed"
  log "frontend build ok"
else
  log "web/package.json not found, skipping frontend build"
fi

# ---------------------------------------------------------------------------
# 4. Stop any previous preview process holding the port
# ---------------------------------------------------------------------------
port_in_use() {
  # Prefer ss, then lsof, then a raw TCP connect probe. Returns 0 when busy.
  if command -v ss >/dev/null 2>&1; then
    ss -ltnH "sport = :${PORT}" 2>/dev/null | grep -q . && return 0
  fi
  if command -v lsof >/dev/null 2>&1; then
    lsof -nP -iTCP:"${PORT}" -sTCP:LISTEN >/dev/null 2>&1 && return 0
  fi
  # Bash built-in /dev/tcp probe: succeeds only if something is accepting.
  if (exec 3<>"/dev/tcp/127.0.0.1/${PORT}") >/dev/null 2>&1; then
    return 0
  fi
  return 1
}

# Kill processes whose command line references the preview binary, never
# signalling this script or its parent shell (a `pkill -f` on a short pattern
# can otherwise match the invoking command line and abort the run).
kill_preview_binary() {
  local sig="$1" pid
  if command -v pgrep >/dev/null 2>&1; then
    while read -r pid; do
      [ -n "${pid}" ] || continue
      [ "${pid}" = "$$" ] && continue
      [ "${pid}" = "${PPID}" ] && continue
      kill "-${sig}" "${pid}" >/dev/null 2>&1 || true
    done < <(pgrep -f "${BIN}" 2>/dev/null || true)
  else
    pkill "-${sig}" -f "${BIN}" >/dev/null 2>&1 || true
  fi
}

stop_existing() {
  local i
  if ! port_in_use; then
    log "port ${PORT} already free"
    return 0
  fi

  log "port ${PORT} in use, stopping previous preview process"
  if command -v fuser >/dev/null 2>&1; then
    fuser -k "${PORT}/tcp" >/dev/null 2>&1 || true
  fi
  # Also catch the preview binary by path (covers the no-fuser case and any
  # process that outlived its listener).
  kill_preview_binary TERM

  for ((i = 0; i < PORT_FREE_POLLS; i++)); do
    port_in_use || { log "port ${PORT} freed"; return 0; }
    sleep 0.2
  done

  log "port ${PORT} still busy after 5s, escalating to SIGKILL"
  if command -v fuser >/dev/null 2>&1; then
    fuser -k -9 "${PORT}/tcp" >/dev/null 2>&1 || true
  fi
  kill_preview_binary KILL

  for ((i = 0; i < PORT_FREE_POLLS; i++)); do
    port_in_use || { log "port ${PORT} freed after SIGKILL"; return 0; }
    sleep 0.2
  done

  fail "could not free port ${PORT}"
}

stop_existing

# ---------------------------------------------------------------------------
# 5. Start the preview server detached from this shell
# ---------------------------------------------------------------------------
mkdir -p "$DATA_DIR"
: > "$LOG"

log "starting preview on port ${PORT} (log: ${LOG})"
PORT="${PORT}" OPSBAY_DATA_DIR="${DATA_DIR}" \
  nohup "$BIN" >"$LOG" 2>&1 &
PREVIEW_PID=$!
disown "$PREVIEW_PID" 2>/dev/null || true
log "preview pid ${PREVIEW_PID}"

# ---------------------------------------------------------------------------
# 6. Poll /health until HTTP 200 (up to 30s)
# ---------------------------------------------------------------------------
for ((i = 1; i <= BUILD_TIMEOUT_POLLS; i++)); do
  if body="$(curl -fsS --max-time 2 "$HEALTH_URL" 2>/dev/null)"; then
    log "healthy after ${i}s"
    printf '%s\n' "$body"
    exit 0
  fi

  # Bail out early if the process died instead of waiting the full 30s.
  if ! kill -0 "$PREVIEW_PID" 2>/dev/null; then
    printf '[restart-preview] ERROR: preview process exited early\n' >&2
    printf -- '----- last 60 lines of %s -----\n' "$LOG" >&2
    tail -n 60 "$LOG" >&2 || true
    exit 1
  fi

  sleep 1
done

printf '[restart-preview] ERROR: %s did not return HTTP 200 within %ss\n' \
  "$HEALTH_URL" "$BUILD_TIMEOUT_POLLS" >&2
printf -- '----- last 60 lines of %s -----\n' "$LOG" >&2
tail -n 60 "$LOG" >&2 || true
exit 1
