#!/usr/bin/env bash
set -euo pipefail

# Fetches live OpenRouter model catalog (no API key needed), lists cheap JSON-capable
# non-batch candidates, and validates every slug configured in internal/content/roster.json.
# Usage:
#   ./scripts/pick_roster.sh             # validate roster.json and list candidates
#   ./scripts/pick_roster.sh --list-only # only list live candidates

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROSTER_PATH="${ROSTER_PATH:-$ROOT_DIR/internal/content/roster.json}"
MODELS_URL="${OPENROUTER_MODELS_URL:-https://openrouter.ai/api/v1/models}"
MAX_INPUT_PER_M="${MAX_INPUT_PER_M:-0.50}"
MAX_OUTPUT_PER_M="${MAX_OUTPUT_PER_M:-1.00}"
LIST_ONLY="${1:-}"

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" --version >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

"$PYTHON_BIN" - "$MODELS_URL" "$ROSTER_PATH" "$MAX_INPUT_PER_M" "$MAX_OUTPUT_PER_M" "$LIST_ONLY" <<'PY'
import json, os, sys, urllib.request

models_url, roster_path, max_in, max_out, mode = sys.argv[1:6]
max_in = float(max_in)
max_out = float(max_out)

req = urllib.request.Request(models_url, headers={"User-Agent": "imposter-inn-roster-check/1.0"})
with urllib.request.urlopen(req, timeout=30) as resp:
    payload = json.loads(resp.read().decode("utf-8"))

models = payload.get("data", [])
by_id = {}
candidates = []

for m in models:
    mid = m.get("id", "")
    pricing = m.get("pricing") or {}
    try:
        pin = float(pricing.get("prompt", "0")) * 1e6
        pout = float(pricing.get("completion", "0")) * 1e6
    except (ValueError, TypeError):
        continue
    sp = m.get("supported_parameters") or []
    supports_json = ("response_format" in sp) or ("structured_outputs" in sp)
    has_reasoning = ("reasoning" in sp) or ("include_reasoning" in sp)
    by_id[mid] = {
        "id": mid,
        "name": m.get("name", mid),
        "in_per_m": pin,
        "out_per_m": pout,
        "supports_json": supports_json,
        "has_reasoning": has_reasoning,
        "context_length": m.get("context_length", 0),
    }
    if ":batch" in mid or ":free" in mid or ":tee" in mid or mid.startswith("~"):
        continue
    if pin <= 0 or pin > max_in or pout > max_out:
        continue
    if not supports_json:
        continue
    candidates.append(by_id[mid])

candidates.sort(key=lambda x: (x["in_per_m"] + x["out_per_m"], x["id"]))
print(f"OpenRouter catalog: {len(models)} total models, {len(candidates)} live cheap JSON-capable candidates (in<=${max_in}/M, out<=${max_out}/M).")

if mode == "--list-only" or not os.path.exists(roster_path):
    print("\nTop 40 cheapest non-batch JSON-capable models:")
    print(f"{'SLUG':<45} {'IN($/M)':>8} {'OUT($/M)':>9} {'REASONING':>10} {'CTX':>8}")
    for c in candidates[:40]:
        print(f"{c['id']:<45} {c['in_per_m']:>8.3f} {c['out_per_m']:>9.3f} {str(c['has_reasoning']):>10} {c['context_length']:>8}")
    if not os.path.exists(roster_path) and mode != "--list-only":
        print(f"\nNote: {roster_path} does not exist yet.")
    sys.exit(0)

with open(roster_path, "r", encoding="utf-8") as f:
    roster = json.load(f)

agents = roster if isinstance(roster, list) else roster.get("agents", [])
if len(agents) != 8:
    print(f"ERROR: roster must contain exactly 8 agents, found {len(agents)}")
    sys.exit(1)

errors = 0
print(f"\nValidating {len(agents)} agents in {roster_path}:")
print(f"{'ID':<22} {'TIER':<10} {'SLUG':<36} {'IN($/M)':>8} {'OUT($/M)':>9} {'JSON':>6} {'STATUS'}")
for a in agents:
    slug = a.get("slug", "")
    info = by_id.get(slug)
    if not info:
        print(f"{a.get('id','?'):<22} {a.get('tier','?'):<10} {slug:<36} {'-':>8} {'-':>9} {'-':>6} MISSING")
        errors += 1
        continue
    status = "OK"
    if info["in_per_m"] > max_in or info["out_per_m"] > max_out:
        status = "OVER_BUDGET"
        errors += 1
    elif not info["supports_json"]:
        status = "NO_JSON"
        errors += 1
    elif ":batch" in slug:
        status = "BATCH_NOT_ALLOWED"
        errors += 1
    print(f"{a.get('id','?'):<22} {a.get('tier','?'):<10} {slug:<36} {info['in_per_m']:>8.3f} {info['out_per_m']:>9.3f} {str(info['supports_json']):>6} {status}")

if errors > 0:
    print(f"\nROSTER VALIDATION FAILED ({errors} error(s)).")
    sys.exit(1)

print("\nROSTER VALIDATION PASSED: all 8 slugs exist live and meet price/JSON criteria.")
PY
