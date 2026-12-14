#!/usr/bin/env python3
"""
Deploy Imposter Inn to Hugging Face Spaces (Docker SDK) safely.

Security guarantees:
- NEVER copies or pushes `.env`, `data/`, `bin/`, or any secret into the Space git repo.
- Runs `scripts/secret_scan.sh` before uploading source files.
- Sets all API keys, wallet mnemonics, SESSION_SECRET, and ADMIN_TOKEN strictly via
  Hugging Face's encrypted Space Secrets API (`add_space_secret`), never logging values.
- Forces production-safe defaults (`PORT=7860`, `DB_PATH=/data/imposterinn.sqlite`,
  `MAX_MATCHES_PER_VISITOR_PER_HOUR=2`, `FRAME_ANCESTOR_ORIGIN=https://huggingface.co`,
  `TRUST_PROXY=true`).
"""

import argparse
import os
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

from huggingface_hub import HfApi

SECRET_KEYS = {
    "SESSION_SECRET",
    "BYOK_ENCRYPTION_KEY",
    "ADMIN_TOKEN",
    "DEALER_MNEMONIC",
    "AGENT_1_MNEMONIC",
    "AGENT_2_MNEMONIC",
    "AGENT_3_MNEMONIC",
    "AGENT_4_MNEMONIC",
    "AGENT_5_MNEMONIC",
    "AGENT_6_MNEMONIC",
    "AGENT_7_MNEMONIC",
    "AGENT_8_MNEMONIC",
    "GROQ_API_KEY",
    "OPENROUTER_API_KEY",
}

NON_SECRET_KEYS = {
    "LOG_LEVEL",
    "GNO_CHAIN_ID",
    "GNO_RPC_URL",
    "GNO_RPC_FALLBACK_URLS",
    "GNO_FAUCET_URL",
    "GNO_EXPLORER_URL",
    "GNO_GNOWEB_URL",
    "GNO_INDEXER_URL",
    "GNO_REALM_PATH",
    "GNO_GAS_FEE",
    "GNO_GAS_WANTED_DEFAULT",
    "GNO_MIN_BALANCE_UGNOT",
    "HOUSE_PROVIDER",
    "GROQ_BASE_URL",
    "OPENROUTER_BASE_URL",
    "LLM_TIMEOUT_SECONDS",
    "LLM_MAX_OUTPUT_TOKENS",
    "LLM_TEMPERATURE",
    "MAX_CONCURRENT_MATCHES",
    "MAX_MATCHES_PER_DAY_GLOBAL",
    "MAX_LLM_CALLS_PER_MATCH",
    "MATCH_WALL_CLOCK_LIMIT_SECONDS",
    "DAILY_BUDGET_USD",
    "TOTAL_BUDGET_USD",
    "KILL_SWITCH",
}


def parse_env_file(path: Path) -> dict[str, str]:
    out: dict[str, str] = {}
    if not path.exists():
        return out
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        k = k.strip()
        v = v.strip()
        if len(v) >= 2 and ((v[0] == '"' and v[-1] == '"') or (v[0] == "'" and v[-1] == "'")):
            v = v[1:-1]
        out[k] = v
    return out


def hf_space_subdomain(username: str, space_name: str) -> str:
    slug = f"{username}-{space_name}".lower().replace("_", "-")
    return f"https://{slug}.hf.space"


def build_space_readme(repo_readme: Path) -> str:
    # Zero-emoji policy in repo; Hugging Face emoji field is optional.
    frontmatter = """---
title: Imposter Inn
colorFrom: yellow
colorTo: red
sdk: docker
app_port: 7860
pinned: false
short_description: On-chain AI social deduction game on Gno.land
---

"""
    body = repo_readme.read_text(encoding="utf-8") if repo_readme.exists() else "# Imposter Inn\n"
    if body.startswith("---\n"):
        parts = body.split("---\n", 2)
        if len(parts) == 3:
            body = parts[2].lstrip("\n")
    return frontmatter + body


def main() -> int:
    parser = argparse.ArgumentParser(description="Deploy Imposter Inn to Hugging Face Spaces (Docker SDK)")
    parser.add_argument("--space", default="imposter-inn", help="Space name (default: imposter-inn)")
    parser.add_argument("--env", default=".env", help="Path to local .env to sync secrets/vars from")
    parser.add_argument("--private", action="store_true", help="Create Space as private instead of public")
    parser.add_argument("--wait-seconds", type=int, default=600, help="Max seconds to wait for RUNNING health")
    args = parser.parse_args()

    root = Path(__file__).resolve().parent.parent
    env_path = (root / args.env).resolve() if not Path(args.env).is_absolute() else Path(args.env)

    # 1. Verify secret scan before touching anything.
    bash = r"C:\Program Files\Git\bin\bash.exe" if os.name == "nt" else "bash"
    scan = subprocess.run([bash, "-lc", "./scripts/secret_scan.sh"], cwd=root, capture_output=True, text=True)
    if scan.returncode != 0:
        print("ERROR: secret_scan.sh failed:\n", scan.stdout, scan.stderr, file=sys.stderr)
        return 1
    print(scan.stdout.strip())

    # 2. Authenticate with Hugging Face Hub using logged-in token or HF_TOKEN.
    api = HfApi()
    try:
        who = api.whoami()
    except Exception as exc:
        print(
            "ERROR: Not logged into Hugging Face. Run `hf auth login` (with a Write token) or set HF_TOKEN, then re-run.",
            file=sys.stderr,
        )
        print(f"Detail: {exc}", file=sys.stderr)
        return 2

    username = who.get("name")
    if not username:
        print("ERROR: Could not determine Hugging Face username from token.", file=sys.stderr)
        return 2

    repo_id = f"{username}/{args.space}"
    direct_url = hf_space_subdomain(username, args.space)
    space_page_url = f"https://huggingface.co/spaces/{repo_id}"
    print(f"Target Space: {repo_id}")
    print(f"Direct URL:   {direct_url}")
    print(f"Space Page:   {space_page_url}")

    # 3. Create or reuse Docker Space.
    api.create_repo(
        repo_id=repo_id,
        repo_type="space",
        space_sdk="docker",
        private=args.private,
        exist_ok=True,
    )

    # 4. Sync non-secret Variables and encrypted Secrets (NEVER print secret values).
    env_vals = parse_env_file(env_path)
    if not env_vals:
        print(f"WARNING: {env_path} not found or empty; only Space platform defaults will be configured.")

    space_vars: dict[str, str] = {}
    for k in sorted(NON_SECRET_KEYS):
        if env_vals.get(k):
            space_vars[k] = env_vals[k]

    # Always enforce production-safe Hugging Face Space runtime settings:
    space_vars["PORT"] = "7860"
    space_vars["DB_PATH"] = "/data/imposterinn.sqlite"
    space_vars["PUBLIC_BASE_URL"] = direct_url
    space_vars["ALLOWED_ORIGIN"] = direct_url
    space_vars["FRAME_ANCESTOR_ORIGIN"] = "https://huggingface.co"
    space_vars["TRUST_PROXY"] = "true"
    space_vars["MAX_MATCHES_PER_VISITOR_PER_HOUR"] = "2"
    if not space_vars.get("GNO_RPC_FALLBACK_URLS") and space_vars.get("GNO_CHAIN_ID", "onyx-1") == "onyx-1":
        space_vars["GNO_RPC_FALLBACK_URLS"] = "https://gnoland-testnet-rpc.itrocket.net"

    for k, v in space_vars.items():
        api.add_space_variable(repo_id=repo_id, key=k, value=v)
    print(f"Synced {len(space_vars)} Space variables (PORT=7860, MAX_MATCHES_PER_VISITOR_PER_HOUR=2, TRUST_PROXY=true).")

    secret_count = 0
    for k in sorted(SECRET_KEYS):
        val = env_vals.get(k, "").strip()
        if k in ("SESSION_SECRET", "ADMIN_TOKEN") and (not val or "change-me" in val):
            val = secrets.token_hex(32)
        if val:
            api.add_space_secret(repo_id=repo_id, key=k, value=val)
            secret_count += 1
    print(f"Synced {secret_count} encrypted Space secrets (values hidden).")

    # 5. Stage ONLY git-tracked runtime files + Dockerfile/.dockerignore (never .env, data/, bin/) + Space README frontmatter.
    tracked = subprocess.run(["git", "ls-files"], cwd=root, capture_output=True, text=True, check=True)
    file_set = {line.strip() for line in tracked.stdout.splitlines() if line.strip()}
    for required_root_file in ("Dockerfile", ".dockerignore"):
        if (root / required_root_file).is_file():
            file_set.add(required_root_file)
    files = sorted(file_set)

    with tempfile.TemporaryDirectory(prefix="imposter-inn-hf-") as tmp:
        stage = Path(tmp)
        for rel in files:
            # Skip local-only or non-runtime directories to keep Space clean and lean.
            if rel.startswith((".github/", ".research/", "deploy/", "docs/", "realm/", "scripts/")):
                continue
            if rel in (".env", "scripts/testnet_addresses.json") or rel.startswith(".env.") and rel != ".env.example":
                continue
            src = root / rel
            if not src.is_file():
                continue
            dst = stage / rel
            dst.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(src, dst)

        if not (stage / "Dockerfile").is_file():
            print("ERROR: Dockerfile missing from staged Space bundle.", file=sys.stderr)
            return 1

        (stage / "README.md").write_text(build_space_readme(root / "README.md"), encoding="utf-8")

        print("Uploading clean Docker source bundle to Hugging Face Space...")
        api.upload_folder(
            repo_id=repo_id,
            repo_type="space",
            folder_path=str(stage),
            commit_message="Deploy Imposter Inn Docker Space",
            delete_patterns=["cmd/**", "internal/**", "web/**"],
        )

    # 6. Wait for Space runtime to reach RUNNING and verify /api/health.
    if args.wait_seconds > 0:
        deadline = time.time() + args.wait_seconds
        last_stage = ""
        while time.time() < deadline:
            rt = api.get_space_runtime(repo_id=repo_id)
            stage_name = getattr(rt, "stage", "") or ""
            if stage_name != last_stage:
                print(f"Space runtime stage: {stage_name}")
                last_stage = stage_name
            if stage_name == "RUNNING":
                try:
                    with urllib.request.urlopen(direct_url + "/api/health", timeout=15) as r:
                        body = r.read(1000).decode("utf-8", errors="replace")
                        print(f"Live /api/health -> HTTP {r.status}: {body}")
                        return 0
                except Exception as exc:
                    print(f"Waiting for /api/health... ({exc})")
            elif stage_name in ("BUILD_ERROR", "RUNTIME_ERROR", "CONFIG_ERROR"):
                print(f"ERROR: Space entered {stage_name}. Check Space logs at {space_page_url}?logs=build", file=sys.stderr)
                return 3
            time.sleep(10)
        print("Timed out waiting for Space to reach RUNNING; check build logs at:", space_page_url)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
