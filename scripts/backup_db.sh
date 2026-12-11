#!/usr/bin/env bash
# Nightly WAL-safe SQLite backup script with 7-day rolling retention (Section 16).
# Uses Python's stdlib sqlite3.Connection.backup() so live WAL writes never corrupt the snapshot.
#
# Usage:
#   ./scripts/backup_db.sh [db_path] [backup_dir]

set -euo pipefail

DB_PATH="${1:-${DB_PATH:-/var/lib/imposterinn/imposterinn.sqlite}}"
BACKUP_DIR="${2:-/var/backups/imposterinn}"
RETENTION_DAYS="${RETENTION_DAYS:-7}"

if [[ ! -f "$DB_PATH" ]]; then
  echo "ERROR: SQLite database not found at $DB_PATH" >&2
  exit 1
fi

mkdir -p "$BACKUP_DIR"

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" --version >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
OUT_GZ="$BACKUP_DIR/imposterinn-${STAMP}.sqlite.gz"

"$PYTHON_BIN" - "$DB_PATH" "$OUT_GZ" "$BACKUP_DIR" "$RETENTION_DAYS" <<'PY'
import gzip
import os
import shutil
import sqlite3
import sys
import tempfile
import time
from pathlib import Path

db_path = Path(sys.argv[1])
out_gz = Path(sys.argv[2])
backup_dir = Path(sys.argv[3])
retention_days = int(sys.argv[4])

with tempfile.NamedTemporaryFile(suffix=".sqlite", delete=False) as tmp:
    tmp_path = Path(tmp.name)

try:
    src = sqlite3.connect(str(db_path), timeout=30.0)
    dst = sqlite3.connect(str(tmp_path))
    with dst:
        src.backup(dst)
    dst.close()
    src.close()

    with open(tmp_path, "rb") as f_in, gzip.open(out_gz, "wb", compresslevel=6) as f_out:
        shutil.copyfileobj(f_in, f_out)
    os.chmod(out_gz, 0o600)
    print(f"Backup created: {out_gz} ({out_gz.stat().st_size} bytes)")
finally:
    if tmp_path.exists():
        tmp_path.unlink()

cutoff = time.time() - retention_days * 86400
pruned = 0
for old in backup_dir.glob("imposterinn-*.sqlite.gz"):
    if old.stat().st_mtime < cutoff:
        old.unlink()
        pruned += 1
if pruned:
    print(f"Pruned {pruned} backup(s) older than {retention_days} days.")
PY
