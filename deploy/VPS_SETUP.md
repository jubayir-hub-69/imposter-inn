# Imposter Inn - VPS Production Deployment Guide (Section 16)

This guide deploys the single static Go binary (with embedded web build) on an Ubuntu/Debian VPS under `systemd` and `Caddy`, with firewall hardening, nightly SQLite backups, and 7-day log retention.

## 1. Firewall Setup (Only SSH, HTTP, HTTPS)

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw enable
sudo ufw status
```

## 2. Create Service User and Directories

```bash
sudo useradd --system --home-dir /opt/imposterinn --shell /usr/sbin/nologin imposterinn
sudo mkdir -p /opt/imposterinn/bin /opt/imposterinn/scripts /etc/imposterinn /var/lib/imposterinn /var/backups/imposterinn /var/log/caddy
sudo chown -R imposterinn:imposterinn /opt/imposterinn /var/lib/imposterinn /var/backups/imposterinn
```

## 3. Secrets File (`chmod 600` Outside the Repo)

Copy `.env.example` to `/etc/imposterinn/env`, fill in production values (`PUBLIC_BASE_URL`, `ALLOWED_ORIGIN`, `SESSION_SECRET`, `ADMIN_TOKEN`, `DB_PATH=/var/lib/imposterinn/imposterinn.sqlite`, Gno.land signer mnemonics, `GNO_REALM_PATH`, and `GROQ_API_KEY` for the default `HOUSE_PROVIDER=groq` and/or `OPENROUTER_API_KEY` for `HOUSE_PROVIDER=openrouter`), and lock permissions:

```bash
sudo chmod 600 /etc/imposterinn/env
sudo chown imposterinn:imposterinn /etc/imposterinn/env
```

Keep encrypted `gnokey` keybase outside the repo (for example `/root/.gno-imposterinn-testnet` with `chmod 700`).

## 4. Build, Deploy Realm, and Install Service

```bash
./scripts/deploy.sh --env /etc/imposterinn/env --restart-service
sudo cp bin/imposterinn /opt/imposterinn/bin/imposterinn
sudo cp scripts/backup_db.sh /opt/imposterinn/scripts/backup_db.sh
sudo chmod +x /opt/imposterinn/bin/imposterinn /opt/imposterinn/scripts/backup_db.sh

sudo cp deploy/imposterinn.service /etc/systemd/system/
sudo cp deploy/imposterinn-backup.service /etc/systemd/system/
sudo cp deploy/imposterinn-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now imposterinn imposterinn-backup.timer
```

## 5. Caddy TLS Reverse Proxy

Edit the domain in `deploy/Caddyfile`, install it, and reload Caddy:

```bash
sudo cp deploy/Caddyfile /etc/caddy/Caddyfile
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
```

## 6. Log Retention (7 Days) and Uptime Monitoring

Configure `systemd-journald` max retention to 7 days in `/etc/systemd/journald.conf`:

```ini
[Journal]
MaxRetentionSec=7day
SystemMaxUse=200M
```

Reload journald: `sudo systemctl restart systemd-journald`.

Point an external uptime monitor (such as UptimeRobot or Better Stack) at `https://<your-domain>/api/health` checking for HTTP `200` and `"status":"ok"`.

## 7. Pre-Launch Seeding (30+ Matches)

Once your active House provider key (`GROQ_API_KEY` for `HOUSE_PROVIDER=groq`, or `OPENROUTER_API_KEY` for `HOUSE_PROVIDER=openrouter`) is configured and verified on 1-3 live matches:

```bash
./scripts/seed_matches.sh --count 30 --env /etc/imposterinn/env --base-url http://127.0.0.1:8080
```

## 8. Emergency Kill Switch (Localhost Only)

```bash
curl -X POST http://127.0.0.1:8080/admin/kill-switch \
  -H "X-Admin-Token: $(grep '^ADMIN_TOKEN=' /etc/imposterinn/env | cut -d= -f2)" \
  -H "Content-Type: application/json" \
  -d '{"enabled":true}'
```
