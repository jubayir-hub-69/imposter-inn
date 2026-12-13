#!/usr/bin/env bash
# Pre-seeds settled matches (mix of Liar Knows and Chaos) before launch so leaderboards
# and the Featured Replays shelf have real on-chain data (Section 15).
#
# Uses the localhost-only ADMIN_TOKEN endpoint POST /admin/seed-match so per-visitor
# rate limits are not tripped, while still enforcing USD budget caps and kill switch.
#
# Usage:
#   ./scripts/seed_matches.sh [--count 30] [--base-url http://127.0.0.1:8080] [--env .env] [--dry-run]

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

COUNT=30
BASE_URL="http://127.0.0.1:8080"
ENV_FILE=".env"
DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --count) COUNT="$2"; shift 2 ;;
    --base-url) BASE_URL="$2"; shift 2 ;;
    --env) ENV_FILE="$2"; shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help)
      sed -n '2,12p' "$0"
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

"$PYTHON_BIN" - "$ROOT_DIR" "$ENV_FILE" "$BASE_URL" "$COUNT" "$DRY_RUN" <<'PY'
import json
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

root = Path(sys.argv[1])
env_file = Path(sys.argv[2])
base_url = sys.argv[3].rstrip("/")
count = int(sys.argv[4])
dry_run = int(sys.argv[5]) == 1

def strip_env_val(raw: str) -> str:
    v = raw.strip()
    if len(v) >= 2 and v[0] == v[-1] and v[0] in ("'", '"'):
        return v[1:-1]
    if " #" in v:
        v = v.split(" #", 1)[0].strip()
    return v

house_provider = "groq"
if env_file.exists():
    for line in env_file.read_text(encoding="utf-8").splitlines():
        s = line.strip()
        if s.startswith("HOUSE_PROVIDER="):
            val = strip_env_val(s.split("=", 1)[1]).lower()
            if val in ("groq", "openrouter"):
                house_provider = val
            break

providers_doc = json.loads((root / "internal" / "content" / "providers.json").read_text(encoding="utf-8"))
house_catalog = providers_doc["houseProviders"][house_provider]["models"]
agent_ids = [a["id"] for a in house_catalog]
assert len(agent_ids) >= 4, f"Expected at least 4 house models for {house_provider}, got {len(agent_ids)}"

admin_token = ""
if env_file.exists():
    for line in env_file.read_text(encoding="utf-8").splitlines():
        s = line.strip()
        if s.startswith("ADMIN_TOKEN="):
            admin_token = strip_env_val(s.split("=", 1)[1])
            break

# Build balanced schedule: ~60% knowing, ~40% chaos, rotating all active house models evenly
schedule = []
n_models = len(agent_ids)
for i in range(count):
    mode = "knowing" if (i % 5) in (0, 1, 2) else "chaos"
    start = (i * 2) % n_models
    seats = [agent_ids[(start + k) % n_models] for k in range(4)]
    featured = i < 6
    schedule.append((i + 1, mode, seats, featured))

if dry_run:
    print(f"[DRY-RUN] Planned {len(schedule)} seed matches against {base_url}:")
    knowing_cnt = sum(1 for _, m, _, _ in schedule if m == "knowing")
    chaos_cnt = len(schedule) - knowing_cnt
    per_agent = {aid: 0 for aid in agent_ids}
    for _, _, seats, _ in schedule:
        for s in seats:
            per_agent[s] += 1
    print(f"  Modes: {knowing_cnt} knowing, {chaos_cnt} chaos")
    print(f"  Appearances per agent: {per_agent}")
    for idx, mode, seats, feat in schedule[:5]:
        print(f"  Match #{idx:02d}: mode={mode:7s} featured={str(feat):5s} seats={seats}")
    if len(schedule) > 5:
        print(f"  ... ({len(schedule) - 5} more)")
    sys.exit(0)

if not admin_token:
    print(f"ERROR: ADMIN_TOKEN not found in {env_file}", file=sys.stderr)
    sys.exit(1)

def api_req(method, path, body=None):
    hdrs = {"X-Admin-Token": admin_token}
    data = json.dumps(body).encode("utf-8") if body is not None else None
    if data is not None:
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(f"{base_url}{path}", data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=30) as resp:
        return resp.status, json.loads(resp.read().decode("utf-8"))

# Verify server health first
st, health = api_req("GET", "/api/health")
print(f"Server health OK: chain={health.get('chainId')} realm={health.get('realmPath')} llmReady={health.get('llmReady')}")

settled_ok = 0
for idx, mode, seats, featured in schedule:
    print(f"\n[{idx}/{count}] Starting {mode} match (featured={featured}) seats={seats}...")
    try:
        st, created = api_req("POST", "/admin/seed-match", {
            "mode": mode,
            "seatAgentIds": seats,
            "featured": featured,
        })
    except urllib.error.HTTPError as e:
        err_body = e.read().decode("utf-8", errors="replace")
        print(f"  STOPPED by server cap (HTTP {e.code}): {err_body}")
        break

    match_id = created["matchId"]
    t0 = time.time()
    while True:
        time.sleep(5)
        _, snap = api_req("GET", f"/api/matches/{match_id}")
        status = snap.get("status", "running")
        if status in ("settled", "aborted"):
            elapsed = time.time() - t0
            print(f"  Finished match={match_id[:12]} tableId={snap.get('tableId')} status={status} elapsed={elapsed:.1f}s")
            if status == "settled":
                settled_ok += 1
            break
        if time.time() - t0 > 780:
            print(f"  Timed out waiting for match {match_id}")
            break

print(f"\nSeed run complete: {settled_ok}/{count} matches settled.")
PY
