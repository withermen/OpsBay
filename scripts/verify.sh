#!/usr/bin/env bash
#
# OpsBay full-stack verification script.
#
# Runs every check a change must pass before it is considered good:
#   gofmt, go vet, go test, go build and the frontend production build.
# With --live it additionally probes a running preview server on :2082.
#
# Usage:
#   ./scripts/verify.sh            # static + build checks
#   ./scripts/verify.sh --live     # also probe http://127.0.0.1:2082
#
# Exit: 0 when every check passes, 1 on the first failure.

set -euo pipefail

# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------
PORT="${PORT:-2082}"
BASE_URL="${OPSBAY_BASE_URL:-http://127.0.0.1:${PORT}}"
ADMIN_USER="${OPSBAY_ADMIN_USERNAME:-admin}"
ADMIN_PASS="${OPSBAY_ADMIN_PASSWORD:-opsbay}"
LIVE=0

for arg in "$@"; do
  case "$arg" in
    --live) LIVE=1 ;;
    -h|--help)
      printf 'Usage: %s [--live]\n' "$0"
      printf '  --live  also probe a running server on %s\n' "$BASE_URL"
      exit 0
      ;;
    *)
      printf '[verify] ERROR: unknown argument %s\n' "$arg" >&2
      exit 1
      ;;
  esac
done

# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------
section() {
  printf '\n\033[1m==> %s\033[0m\n' "$*"
}

info() { printf '[verify] %s\n' "$*"; }

fail() {
  printf '\n[verify] FAILED: %s\n' "$*" >&2
  exit 1
}

# ---------------------------------------------------------------------------
# 0. Resolve the repo root and make sure we run from it
# ---------------------------------------------------------------------------
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd -P)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/.." >/dev/null 2>&1 && pwd -P)"
cd "$REPO_ROOT"
info "repo root: ${REPO_ROOT}"

command -v go >/dev/null 2>&1 || fail "go not found on PATH"

# ---------------------------------------------------------------------------
# 1. gofmt — the tree must be canonically formatted
# ---------------------------------------------------------------------------
section "gofmt"
UNFORMATTED="$(gofmt -l .)"
if [ -n "$UNFORMATTED" ]; then
  printf '%s\n' "$UNFORMATTED" >&2
  fail "gofmt found unformatted files (run: gofmt -w .)"
fi
info "all Go files are gofmt-clean"

# ---------------------------------------------------------------------------
# 2. go vet
# ---------------------------------------------------------------------------
section "go vet"
go vet ./...
info "go vet clean"

# ---------------------------------------------------------------------------
# 3. go test
# ---------------------------------------------------------------------------
section "go test"
go test ./...
info "go test passed"

# ---------------------------------------------------------------------------
# 4. go build
# ---------------------------------------------------------------------------
section "go build"
go build ./...
info "go build passed"

# ---------------------------------------------------------------------------
# 5. Frontend production build
# ---------------------------------------------------------------------------
section "web build"
if [ ! -f "${REPO_ROOT}/web/package.json" ]; then
  info "web/package.json not found — skipping frontend build"
elif [ ! -d "${REPO_ROOT}/web/node_modules" ]; then
  info "web/node_modules is missing — skipping frontend build"
  info "run 'npm --prefix web install' first to include the frontend check"
else
  command -v npm >/dev/null 2>&1 || fail "npm not found on PATH"
  npm --prefix web run build
  info "frontend build passed"
fi

# ---------------------------------------------------------------------------
# 6. Optional live probe against a running server
# ---------------------------------------------------------------------------
if [ "$LIVE" -eq 1 ]; then
  section "live probe (${BASE_URL})"
  command -v curl >/dev/null 2>&1 || fail "curl not found on PATH (required for --live)"

  # 6a. /health
  HEALTH_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "${BASE_URL}/health" || true)"
  info "GET /health -> HTTP ${HEALTH_CODE}"
  [ "$HEALTH_CODE" = "200" ] || fail "/health returned HTTP ${HEALTH_CODE} (expected 200)"

  # 6b. log in as the seeded admin (one request, status appended to the body)
  LOGIN_RAW="$(curl -s --max-time 5 -w '\n%{http_code}' \
    -H 'Content-Type: application/json' \
    -X POST "${BASE_URL}/api/v1/auth/login" \
    -d "{\"username\":\"${ADMIN_USER}\",\"password\":\"${ADMIN_PASS}\"}" || true)"
  LOGIN_CODE="$(printf '%s' "$LOGIN_RAW" | tail -n 1)"
  LOGIN_BODY="$(printf '%s' "$LOGIN_RAW" | sed '$d')"
  info "POST /api/v1/auth/login -> HTTP ${LOGIN_CODE}"
  [ "$LOGIN_CODE" = "200" ] || fail "login returned HTTP ${LOGIN_CODE} (expected 200)"

  # Extract the JWT without depending on jq.
  TOKEN="$(printf '%s' "$LOGIN_BODY" | sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"
  [ -n "$TOKEN" ] || fail "could not extract a token from the login response"

  # 6c. web server status, authenticated
  STATUS_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 \
    -H "Authorization: Bearer ${TOKEN}" \
    "${BASE_URL}/api/v1/webserver/status" || true)"
  info "GET /api/v1/webserver/status -> HTTP ${STATUS_CODE}"
  [ "$STATUS_CODE" = "200" ] || fail "/api/v1/webserver/status returned HTTP ${STATUS_CODE} (expected 200)"
fi

# ---------------------------------------------------------------------------
# Done
# ---------------------------------------------------------------------------
printf '\n\033[1mALL CHECKS PASSED\033[0m\n'
