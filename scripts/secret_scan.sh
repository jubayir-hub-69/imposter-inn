#!/usr/bin/env bash
set -euo pipefail

# Scans staged and tracked files in the repository for leaked secrets.
# Run automatically by .git/hooks/pre-commit and manually before every push.

ROOT_DIR="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
cd "$ROOT_DIR"

FOUND=0

# 1. Reject forbidden filenames in staged or tracked index
FORBIDDEN_FILES="$(git ls-files --cached --others --exclude-standard | grep -E '(^|/)\.env($|\..+)|\.pem$|\.key$|\.sqlite($|-)|mnemonic' | grep -vE '(^|/)\.env\.example$' || true)"
STAGED_FORBIDDEN="$(git diff --cached --name-only | grep -E '(^|/)\.env($|\..+)|\.pem$|\.key$|\.sqlite($|-)|mnemonic' | grep -vE '(^|/)\.env\.example$' || true)"

if [ -n "$STAGED_FORBIDDEN" ]; then
  echo "SECRET SCAN FAILED: forbidden file(s) staged for commit:"
  echo "$STAGED_FORBIDDEN"
  FOUND=1
fi
if [ -n "$FORBIDDEN_FILES" ]; then
  echo "SECRET SCAN FAILED: forbidden untracked/tracked file(s) not ignored:"
  echo "$FORBIDDEN_FILES"
  FOUND=1
fi

# Collect list of files to scan (staged + tracked, excluding .research/ and binary assets)
FILES=()
while IFS= read -r f; do
  [ -f "$f" ] || continue
  case "$f" in
    .research/*|*.png|*.jpg|*.woff2|*.ttf|*.ogg|*.mp3|*.wav|web/package-lock.json|go.sum) continue ;;
  esac
  FILES+=("$f")
done < <( (git ls-files; git diff --cached --name-only --diff-filter=ACM) | sort -u )

if [ "${#FILES[@]}" -eq 0 ]; then
  echo "secret_scan: no files to scan (clean)"
  exit "$FOUND"
fi

# 2. Scan for high-risk secret patterns
for f in "${FILES[@]}"; do
  # OpenRouter / Groq / xAI / Google AI / OpenAI / Anthropic / GitHub / AWS key prefixes
  if grep -nE '(sk-or-v1-[A-Za-z0-9]{20,}|sk-or-[A-Za-z0-9_-]{20,}|gsk_[A-Za-z0-9]{20,}|xai-[A-Za-z0-9]{20,}|AIza[0-9A-Za-z_-]{35}|sk-proj-[A-Za-z0-9_-]{20,}|sk-ant-[A-Za-z0-9_-]{20,}|ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|AKIA[0-9A-Z]{16})' "$f" >/dev/null 2>&1; then
    echo "SECRET SCAN FAILED: API key pattern found in $f"
    grep -nE '(sk-or-v1-[A-Za-z0-9]{20,}|sk-or-[A-Za-z0-9_-]{20,}|gsk_[A-Za-z0-9]{20,}|xai-[A-Za-z0-9]{20,}|AIza[0-9A-Za-z_-]{35}|sk-proj-[A-Za-z0-9_-]{20,}|sk-ant-[A-Za-z0-9_-]{20,}|ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|AKIA[0-9A-Z]{16})' "$f" | sed -E 's/(sk-or-v1-|sk-or-|gsk_|xai-|AIza|sk-proj-|sk-ant-|ghp_|github_pat_|AKIA)[A-Za-z0-9_-]+/\1<REDACTED>/g'
    FOUND=1
  fi

  # PEM private keys
  if grep -nE 'BEGIN (RSA |EC |OPENSSH |DSA )?PRIVATE KEY' "$f" >/dev/null 2>&1; then
    echo "SECRET SCAN FAILED: private key header found in $f"
    FOUND=1
  fi

  # Non-empty sensitive env assignments (allow empty or change-me placeholders in .env.example / docs)
  if [ "$f" != ".env.example" ] && [ "$f" != "scripts/secret_scan.sh" ]; then
    if grep -nE '^[[:space:]]*(DEALER_MNEMONIC|AGENT_[1-8]_MNEMONIC|GROQ_API_KEY|OPENROUTER_API_KEY)=[^[:space:]#]+' "$f" >/dev/null 2>&1; then
      echo "SECRET SCAN FAILED: populated secret env assignment found in $f"
      FOUND=1
    fi
  fi

  # 12-word or 24-word mnemonic phrase pattern in quoted strings or env values
  if [ "$f" != "scripts/secret_scan.sh" ]; then
    if grep -nE '((MNEMONIC|mnemonic|seed_phrase|SEED_PHRASE)[[:space:]]*[:=][[:space:]]*["'"'"']?([a-z]{3,10}[[:space:]]+){11,23}[a-z]{3,10}["'"'"']?)' "$f" >/dev/null 2>&1; then
      echo "SECRET SCAN FAILED: possible BIP39 mnemonic phrase found in $f"
      FOUND=1
    fi
  fi

  # Suspicious Authorization Bearer tokens with real values
  if grep -nE 'Authorization:[[:space:]]*Bearer[[:space:]]+[A-Za-z0-9._-]{24,}' "$f" >/dev/null 2>&1; then
    echo "SECRET SCAN FAILED: bearer token found in $f"
    FOUND=1
  fi
done

if [ "$FOUND" -ne 0 ]; then
  echo "secret_scan: FAILED. Remove secrets before committing or pushing."
  exit 1
fi

echo "secret_scan: OK (${#FILES[@]} files scanned, no secrets detected)"
