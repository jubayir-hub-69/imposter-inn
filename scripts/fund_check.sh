#!/usr/bin/env bash
set -euo pipefail

# Verifies RPC chain ID matches GNO_CHAIN_ID and checks ugnot balances for dealer + 8 agents.
# Reads addresses from scripts/testnet_addresses.json (or ADDR_FILE). Never prints mnemonics.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [ -f "$ROOT_DIR/.env" ]; then
  # Read only non-secret chain config keys from .env
  while IFS='=' read -r k v; do
    case "$k" in
      GNO_CHAIN_ID|GNO_RPC_URL|GNO_MIN_BALANCE_UGNOT|GNO_REALM_PATH)
        v="${v%%#*}"
        v="$(echo "$v" | tr -d '\r' | xargs)"
        export "$k=$v"
        ;;
    esac
  done < "$ROOT_DIR/.env"
fi

GNO_CHAIN_ID="${GNO_CHAIN_ID:-onyx-1}"
GNO_RPC_URL="${GNO_RPC_URL:-https://rpc.onyx.testnets.gno.land:443}"
GNO_MIN_BALANCE_UGNOT="${GNO_MIN_BALANCE_UGNOT:-5000000}"
ADDR_FILE="${ADDR_FILE:-$ROOT_DIR/scripts/testnet_addresses.json}"

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" --version >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

"$PYTHON_BIN" - "$GNO_CHAIN_ID" "$GNO_RPC_URL" "$GNO_MIN_BALANCE_UGNOT" "$ADDR_FILE" <<'PY'
import base64, json, os, re, sys, urllib.request

expected_chain, rpc_url, min_bal_str, addr_file = sys.argv[1:5]
min_bal = int(min_bal_str)

def rpc_get(path):
    url = rpc_url.rstrip("/") + path
    req = urllib.request.Request(url, headers={"User-Agent": "imposter-inn-fund-check/1.0"})
    with urllib.request.urlopen(req, timeout=20) as r:
        return json.loads(r.read().decode("utf-8"))

def abci_query(path, data=""):
    body = json.dumps({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "abci_query",
        "params": {
            "path": path,
            "data": base64.b64encode(data.encode("utf-8")).decode("ascii"),
        },
    }).encode("utf-8")
    req = urllib.request.Request(
        rpc_url,
        data=body,
        headers={"Content-Type": "application/json", "User-Agent": "imposter-inn-fund-check/1.0"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=20) as r:
        res = json.loads(r.read().decode("utf-8"))
    raw = res.get("result", {}).get("response", {}).get("ResponseBase", {}).get("Data")
    if not raw:
        return ""
    return base64.b64decode(raw).decode("utf-8", errors="replace")

status = rpc_get("/status")["result"]
live_chain = status["node_info"]["network"]
height = status["sync_info"]["latest_block_height"]
build_ver = status.get("build_version", "unknown")

print(f"RPC: {rpc_url}")
print(f"Live chain: {live_chain} (build {build_ver}, height {height})")
if live_chain != expected_chain:
    print(f"ERROR: chain ID mismatch! expected={expected_chain}, live={live_chain}")
    sys.exit(1)

if not os.path.exists(addr_file):
    print(f"ERROR: address file not found: {addr_file}")
    sys.exit(1)

with open(addr_file, "r", encoding="utf-8") as f:
    addrs = json.load(f)

low = 0
print(f"\nChecking balances (threshold: {min_bal} ugnot = {min_bal/1e6:.2f} GNOT):")
print(f"{'ROLE':<12} {'ADDRESS':<44} {'BALANCE (ugnot)':>18} {'STATUS'}")
for role, addr in addrs.items():
    raw = abci_query(f"bank/balances/{addr}")
    m = re.search(r"(\d+)ugnot", raw)
    bal = int(m.group(1)) if m else 0
    st = "OK" if bal >= min_bal else ("ZERO" if bal == 0 else "LOW")
    if bal < min_bal:
        low += 1
    print(f"{role:<12} {addr:<44} {bal:>18} {st}")

if low > 0:
    print(f"\nWARNING: {low} account(s) below {min_bal} ugnot threshold.")
    sys.exit(2)

print("\nAll accounts meet the minimum balance threshold.")
PY
