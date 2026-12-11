#!/usr/bin/env bash
# Idempotent full-stack deploy script for Imposter Inn (Section 16).
#
# Steps performed:
#   1. Run secret scan, Go vet/tests, Gno fmt/lint/tests, and Web production build.
#   2. Compile single static binary with embedded web assets (-tags embedweb).
#   3. Deploy realm/imposterinn to target GNO_REALM_PATH (or --pkgpath override) on configured chain.
#      - If already deployed at the exact target path, skips addpkg cleanly (idempotent).
#      - Polls vm/qpkgmeta_json until GPAS status == "live" (handles inert chains like onyx-1).
#   4. Verify live vm/qrender output and HTTP 200 on GNO_GNOWEB_URL.
#   5. Update GNO_REALM_PATH in the env file idempotently.
#   6. Optionally install/restart systemd service (--restart-service) and check /api/health.
#
# Usage:
#   ./scripts/deploy.sh [options]
#
# Options:
#   --env FILE             Path to env file (default: .env)
#   --pkgpath PATH         Target realm path (default: GNO_REALM_PATH from env)
#   --key-name NAME        gnokey key name for dealer (default: dealer)
#   --key-home DIR         gnokey home directory (default: $GNO_KEY_HOME or $HOME/.gno-imposterinn-testnet)
#   --pass-file FILE       File containing gnokey keybase passphrase (chmod 600)
#   --skip-deploy          Build & test only; skip on-chain addpkg
#   --restart-service      Restart systemd service 'imposterinn' after build & deploy
#   --dry-run              Run all builds/tests and print deploy command without broadcasting tx

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

ENV_FILE=".env"
PKG_PATH_OVERRIDE=""
KEY_NAME="dealer"
KEY_HOME="${GNO_KEY_HOME:-$HOME/.gno-imposterinn-testnet}"
PASS_FILE=""
SKIP_DEPLOY=0
RESTART_SERVICE=0
DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --env) ENV_FILE="$2"; shift 2 ;;
    --pkgpath) PKG_PATH_OVERRIDE="$2"; shift 2 ;;
    --key-name) KEY_NAME="$2"; shift 2 ;;
    --key-home) KEY_HOME="$2"; shift 2 ;;
    --pass-file) PASS_FILE="$2"; shift 2 ;;
    --skip-deploy) SKIP_DEPLOY=1; shift ;;
    --restart-service) RESTART_SERVICE=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help)
      sed -n '2,28p' "$0"
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" --version >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

# Read non-secret chain vars from env file safely (without echoing secrets).
read_env_var() {
  local key="$1"
  local default_val="${2:-}"
  if [[ -f "$ENV_FILE" ]]; then
    local val
    val="$("$PYTHON_BIN" - "$ENV_FILE" "$key" <<'PY'
import sys
path, target = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    for line in f:
        s = line.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, v = s.split("=", 1)
        if k.strip() == target:
            v = v.strip()
            if len(v) >= 2 and v[0] == v[-1] and v[0] in ("'", '"'):
                v = v[1:-1]
            elif " #" in v:
                v = v.split(" #", 1)[0].strip()
            print(v)
            sys.exit(0)
PY
)"
    if [[ -n "$val" ]]; then
      echo "$val"
      return
    fi
  fi
  echo "$default_val"
}

CHAIN_ID="${GNO_CHAIN_ID:-$(read_env_var GNO_CHAIN_ID onyx-1)}"
RPC_URL="${GNO_RPC_URL:-$(read_env_var GNO_RPC_URL https://rpc.onyx.testnets.gno.land:443)}"
GNOWEB_URL="${GNO_GNOWEB_URL:-$(read_env_var GNO_GNOWEB_URL https://onyx.testnets.gno.land)}"
TARGET_PKG_PATH="${PKG_PATH_OVERRIDE:-$(read_env_var GNO_REALM_PATH)}"
PORT_NUM="${PORT:-$(read_env_var PORT 8080)}"

if [[ -z "$TARGET_PKG_PATH" ]]; then
  echo "ERROR: target realm path is empty. Set GNO_REALM_PATH in $ENV_FILE or pass --pkgpath." >&2
  exit 1
fi

START_TS="$(date +%s)"
echo "=== Imposter Inn Deploy ==="
echo "Chain ID:    $CHAIN_ID"
echo "RPC URL:     $RPC_URL"
echo "Realm Path:  $TARGET_PKG_PATH"
echo "Env File:    $ENV_FILE"

echo ""
echo "[1/7] Running secret scan..."
./scripts/secret_scan.sh

echo ""
echo "[2/7] Running Gno realm fmt, lint, and tests..."
if [[ -z "${GNOROOT:-}" ]]; then
  GOMODCACHE_DIR="$(go env GOMODCACHE)"
  if [[ -d "$GOMODCACHE_DIR/github.com/gnolang/gno@v1.8.1-rc.1" ]]; then
    export GNOROOT="$GOMODCACHE_DIR/github.com/gnolang/gno@v1.8.1-rc.1"
  fi
fi
(
  cd "$ROOT_DIR/realm"
  gno fmt -w ./imposterinn
  gno lint ./imposterinn
  gno test ./imposterinn
)

echo ""
echo "[3/7] Building web frontend (/web)..."
(
  cd "$ROOT_DIR/web"
  if [[ ! -d node_modules ]]; then
    npm ci
  fi
  npm run build
)

echo ""
echo "[4/7] Running Go vet, Go tests, and compiling embedded binary..."
go vet ./...
go test ./...
mkdir -p "$ROOT_DIR/bin"
BIN_NAME="imposterinn"
if [[ "${OS:-}" == "Windows_NT" ]]; then
  BIN_NAME="imposterinn.exe"
fi
go build -tags embedweb -o "$ROOT_DIR/bin/$BIN_NAME" ./cmd/server
echo "Compiled binary: $ROOT_DIR/bin/$BIN_NAME"

echo ""
echo "[5/7] Deploying Gno realm to $TARGET_PKG_PATH..."
if [[ "$SKIP_DEPLOY" -eq 1 ]]; then
  echo "Skipping realm deploy (--skip-deploy)."
elif [[ "$DRY_RUN" -eq 1 ]]; then
  echo "[DRY-RUN] Would check vm/qpkgmeta_json and broadcast gnokey maketx addpkg to $TARGET_PKG_PATH on $CHAIN_ID."
else
  # Idempotency check: if already live at TARGET_PKG_PATH, skip addpkg cleanly.
  EXISTING_META="$(gnokey query -remote "$RPC_URL" vm/qpkgmeta_json -data "$TARGET_PKG_PATH" 2>&1 || true)"
  if echo "$EXISTING_META" | grep -Eq '"status"\s*:\s*"live"'; then
    echo "Realm already live at $TARGET_PKG_PATH; skipping addpkg (idempotent)."
  else
    STAGE_DIR="$(mktemp -d)"
    trap 'rm -rf "$STAGE_DIR"' EXIT
    cp "$ROOT_DIR/realm/imposterinn/"*.gno "$STAGE_DIR/"
    cat > "$STAGE_DIR/gnomod.toml" <<EOF
module = "$TARGET_PKG_PATH"
gno = "0.9"
EOF

    if [[ -z "$PASS_FILE" && -f "$KEY_HOME/.keypass" ]]; then
      PASS_FILE="$KEY_HOME/.keypass"
    fi

    GNOKEY_HOME_ARG="$KEY_HOME"
    GNOKEY_PKGDIR_ARG="$STAGE_DIR"
    if command -v cygpath >/dev/null 2>&1; then
      GNOKEY_HOME_ARG="$(cygpath -w "$KEY_HOME")"
      GNOKEY_PKGDIR_ARG="$(cygpath -w "$STAGE_DIR")"
    fi

    ADD_ARGS=(
      maketx addpkg
      -home "$GNOKEY_HOME_ARG"
      -pkgpath "$TARGET_PKG_PATH"
      -pkgdir "$GNOKEY_PKGDIR_ARG"
      -gas-wanted 135000000
      -gas-fee 135000ugnot
      -max-deposit 25000000ugnot
      -broadcast
      -chainid "$CHAIN_ID"
      -remote "$RPC_URL"
    )

    if [[ -n "$PASS_FILE" && -f "$PASS_FILE" ]]; then
      if ! { tr -d '\r\n' < "$PASS_FILE"; printf '\n'; } | gnokey "${ADD_ARGS[@]}" -insecure-password-stdin "$KEY_NAME"; then
        if [[ "${OS:-}" == "Windows_NT" ]]; then
          echo "Retrying gnokey stdin with CRLF (Windows tm2 readLine compatibility)..."
          { tr -d '\r\n' < "$PASS_FILE"; printf '\r\n'; } | gnokey "${ADD_ARGS[@]}" -insecure-password-stdin "$KEY_NAME"
        else
          exit 1
        fi
      fi
    else
      gnokey "${ADD_ARGS[@]}" "$KEY_NAME"
    fi

    echo "Waiting for GPAS package approval (inert -> live)..."
    LIVE=0
    for poll in $(seq 1 36); do
      sleep 4
      META="$(gnokey query -remote "$RPC_URL" vm/qpkgmeta_json -data "$TARGET_PKG_PATH" 2>&1 || true)"
      if echo "$META" | grep -Eq '"status"\s*:\s*"live"'; then
        echo "Realm is LIVE on $CHAIN_ID (poll $poll)!"
        LIVE=1
        break
      fi
      echo "  poll $poll: waiting for live status..."
    done
    if [[ "$LIVE" -ne 1 ]]; then
      echo "ERROR: timed out waiting for $TARGET_PKG_PATH to become live." >&2
      exit 1
    fi
  fi
fi

echo ""
echo "[6/7] Verifying live Render() and gnoweb HTTP 200..."
if [[ "$DRY_RUN" -eq 1 ]]; then
  echo "[DRY-RUN] Would verify vm/qrender and HTTP 200 on ${GNOWEB_URL}${TARGET_PKG_PATH#gno.land}."
else
  RENDER_OUT="$(gnokey query -remote "$RPC_URL" vm/qrender -data "$TARGET_PKG_PATH:" 2>&1)"
  echo "$RENDER_OUT" | grep -q "Imposter Inn" || {
    echo "ERROR: vm/qrender did not return expected Imposter Inn header" >&2
    exit 1
  }
  echo "vm/qrender verified OK."

  REL_PATH="${TARGET_PKG_PATH#gno.land}"
  CHECK_URL="${GNOWEB_URL%/}${REL_PATH}"
  "$PYTHON_BIN" - "$CHECK_URL" <<'PY'
import sys, urllib.request
url = sys.argv[1]
req = urllib.request.urlopen(url, timeout=20)
body = req.read().decode("utf-8", errors="replace")
assert req.status == 200 and "Imposter Inn" in body, f"Unexpected gnoweb response: {req.status}"
print(f"Gnoweb verified HTTP {req.status}: {url} ({len(body)} bytes)")
PY
fi

echo ""
echo "[7/7] Updating env config and service..."
if [[ "$DRY_RUN" -eq 1 ]]; then
  echo "[DRY-RUN] Would update GNO_REALM_PATH=$TARGET_PKG_PATH in $ENV_FILE."
elif [[ -f "$ENV_FILE" ]]; then
  "$PYTHON_BIN" - "$ENV_FILE" "$TARGET_PKG_PATH" <<'PY'
import sys
from pathlib import Path
env_path = Path(sys.argv[1])
target = sys.argv[2]
lines = env_path.read_text(encoding="utf-8").splitlines()
updated = False
out = []
for line in lines:
    if line.strip().startswith("GNO_REALM_PATH="):
        out.append(f"GNO_REALM_PATH={target}")
        updated = True
    else:
        out.append(line)
if not updated:
    out.append(f"GNO_REALM_PATH={target}")
env_path.write_text("\n".join(out) + "\n", encoding="utf-8")
print(f"Updated GNO_REALM_PATH in {env_path}")
PY
fi

if [[ "$RESTART_SERVICE" -eq 1 && "$DRY_RUN" -eq 0 ]]; then
  if command -v systemctl >/dev/null 2>&1; then
    sudo systemctl restart imposterinn
    sleep 3
    "$PYTHON_BIN" - "http://127.0.0.1:${PORT_NUM}/api/health" <<'PY'
import json, sys, urllib.request
url = sys.argv[1]
with urllib.request.urlopen(url, timeout=15) as resp:
    data = json.loads(resp.read().decode("utf-8"))
    assert resp.status == 200 and data.get("status") == "ok", f"Unhealthy: {data}"
    print("Service /api/health OK:", data)
PY
  else
    echo "systemctl not found on this host; skipping service restart."
  fi
fi

ELAPSED="$(( $(date +%s) - START_TS ))"
echo ""
echo "=== Deploy complete in ${ELAPSED}s ==="
echo "Realm URL: ${GNOWEB_URL%/}${TARGET_PKG_PATH#gno.land}"
