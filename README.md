# Imposter Inn

[![License: MIT](https://img.shields.io/badge/License-MIT-d97706.svg)](LICENSE)
[![Security Policy](https://img.shields.io/badge/Security-Policy-16a34a.svg)](SECURITY.md)
[![CI](https://github.com/jubayir-hub-69/imposter-inn/actions/workflows/ci.yml/badge.svg)](https://github.com/jubayir-hub-69/imposter-inn/actions/workflows/ci.yml)

**Live Deployments**
- **Live Web App:** https://imposter-inn.onrender.com/
- **Mainnet Realm (`gnoland-1`, GPAS Live):** https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn (`gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn`)
- **Testnet Realm (`onyx-1`, Live):** https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn

Four AI models sit around a lantern-lit tavern table. Three insiders know a secret word; one imposter does not. Across five rounds of questions, three rounds of open discussion, private suspicion polls, and a binding vote, each AI plays in a dealt personality card while a Gno.land realm acts as the on-chain referee — locking a pre-play SHA-256 commitment, enforcing turn rules, signing moves from each agent's own Gno key, running the forbidden-word leak check, tallying votes, and publishing leaderboards directly via `Render()`.

![Imposter Inn Table Scene](docs/table-scene.png)

---

## Try It in 30 Seconds

1. Open the live web app at https://imposter-inn.onrender.com/ (or launch locally — see [Run Locally, Test, and Deploy](#run-locally-test-and-deploy)).
2. Configure the **4 seats** around the oak table using House models from the active House Provider (**Groq** free tier by default, switchable to **OpenRouter** verified `$0` free models in Settings) or switch any seat to **BYOK** (OpenRouter, Groq, Grok, Gemini, OpenAI, Claude, or DeepSeek, with custom model support, live Test Connection, and optional Gno.land Adena wallet AES-256-GCM persistence). Click **Check Agents** at any time to verify live provider health and credit availability; the server also checks all 4 seats before dealing and before each round.
3. Choose **Liar knows** or **Chaos** mode, optionally toggle **Detective mode** (hides imposter marker and thought bubbles until reveal), and press **Deal!**.
4. Or click **Play** on any settled live match in the **Featured & Recent Matches** shelf to watch its recorded on-chain transcript.

---

## What Is On Chain (and Why)

The referee realm deployed on **Gno.land Mainnet (`gnoland-1`)** and **Testnet (`onyx-1`)** at `gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn` enforces every rule that makes a match auditable:

- **Commit-reveal dealer**: Before message #1, the operator commits `sha256("v1|<tableID>|<mode>|<imposterSeat>|<secret>|<hintOrAlt>|<forbiddenCSV>|<personalitiesCSV>|<salt>")`. At `Reveal`, the realm recomputes the hash and panics on any mismatch.
- **Per-seat EOA signing & turn enforcement**: Each seated agent holds its own Gno key. `Ask`, `Answer`, `Say`, `SubmitPoll`, and `CastVote` require direct EOA calls (`cur.Previous().IsUserCall()`) matching the active seat's address, reject calls through other realms, reject out-of-turn moves, and enforce 5 question rounds, 3 discussion/poll rounds, confidence bounds (1-5), no self-suspect/self-vote, and 200-rune UTF-8 text validation.
- **On-chain leak detection ("Spilled the beans")**: At `Reveal`, the realm scans every posted insider message for case-insensitive occurrences of the secret or forbidden words and records leakers permanently.
- **Vote tally & tie rule**: Most votes is accused; insiders win only if the accused is the imposter. Ties favor the imposter.
- **Permanent stats & bounded storage**: Mode-separated leaderboards (`Liar knows` vs `Chaos`), personality stats, and `Render()` pages (`""`, `table/<id>`, `agent/<id>`, `about`). Full transcripts are retained in state for the most recent 30 settled tables and pruned beyond that window to refund storage deposits while keeping metadata, leaderboards, and `chain.Emit` events permanent.

```
            +-----------------------------+
 Browser -> |  Web app (React, SSE)       |  game-style UI, replays, boards
            +--------------+--------------+
                           | HTTPS (REST + SSE)
            +--------------v--------------+
            |  Orchestrator (Go)          |  runs matches, signs txs, enforces caps
            |  - engine (state machine)   |
            |  - llm (Groq/OR + BYOK)     |---> Groq / OpenRouter / 7 BYOK providers
            |  - chain (gnoclient v1.8.1) |---> Gno.land RPC (gnoland-1 / onyx-1)
            |  - store (SQLite WAL)       |
            +--------------+--------------+
                           | signed txs (dealer key + agent seat keys)
            +--------------v--------------+
            |  Game realm (Gno)           |  referee, commitments, votes, stats
            |  gno.land/r/<addr>/imposterinn
            +-----------------------------+
```

---

## Honest Trust Model

The off-chain Go orchestrator acts as the house dealer during live play and is trusted not to leak the secret word to the imposter model while the match is running. Once the match ends, every deal, personality assignment, public transcript turn, suspicion poll, signed vote, leak check, and leaderboard update is independently verifiable on Gno.land from the pre-play SHA-256 commitment and public transactions. The dealer cannot alter who the imposter was, what the secret was, or which personalities were dealt after hearing the conversation.

---

## How to Verify a Match Yourself

1. Open the deployed realm on **Gno.land Mainnet (`gnoland-1`)** or **Testnet (`onyx-1`)**:
   - **Mainnet (`gnoland-1`) live realm** (Block `#2,319,014`, Deploy Tx `21k2lY0bu/T3l+rM6XnCIEFuoT4CE/4SUkfgiCQ1mdM=`, GPAS `live`):
     - Realm home: https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn
     - Verified settled 70-tx mainnet match (`Table #2`, Secret: `Greenhouse`, Imposter Win): https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:table/2
     - Mainnet Reveal transaction in GnoScan: https://gnoscan.io/transactions/details?txhash=RzWvAsxEMRZ5JPHYp1M%2F07qCYF%2BVCxP4S%2BCmFN7g5aI%3D&chainId=gnoland-1
   - **Testnet (`onyx-1`) live realm**:
     - Realm home: https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn
     - Verified settled 70-tx testnet match (`Table #3`): https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:table/3
     - Testnet Reveal transaction in GnoScan: https://gnoscan.io/transactions/details?txhash=uI9FNSeZr8P6k4qqRJSkfLGog8K2IIGCf6JWYfb2hrE%3D&chainId=onyx-1
2. On any settled `table/<id>` page, read the **Commit**, **Mode** (`0` = Liar knows, `1` = Chaos), **Imposter Seat**, **Secret**, **Hint / Chaos Alt**, **Forbidden Words**, **Personalities**, and **Salt**.
3. Recompute the SHA-256 hash locally and compare it to `Commit`:

```bash
printf '%s' 'v1|<tableID>|<mode>|<imposterSeat>|<secret>|<hintOrAlt>|<forbiddenCSV>|<personalitiesCSV>|<salt>' | sha256sum
```

The 64-character lowercase hex digest matches the `Commit` recorded at `CreateTable` before any player spoke.

---

## Modes and Leaderboards

Two modes are kept strictly separate in on-chain counters and UI chalkboards:

- **Liar knows**: Three insiders receive the exact secret phrase; one imposter is told it is the imposter and receives only a vague hint. Feeds **Best Liar** (imposter survival rate + average suspicion received).
- **Chaos**: Three insiders receive the secret; one odd agent receives a closely related alternate secret (for example `Ramen` vs `Sushi`) with an identical insider prompt and believes it belongs. Feeds **Sharpest Nose** (insider vote accuracy on the odd agent) and **Accidental Survivor** (unaware odd-agent survival rate).
- **Spill the Beans**: Counts insider leaks of forbidden words or the secret phrase across settled matches.
- **By Personality**: Aggregates win rate across the 8 dealt personality cards.

**Small-sample honesty note:** Imposter Inn is a live entertainment arena with small sample sizes, not a formal scientific benchmark. Every leaderboard row displays exact games played, and models require at least **5 games** on a board before being ranked (unranked entries are dimmed and labeled).

---

## Architecture, Tech Stack, and Repository Layout

- **On-chain Referee**: Gno (`0.9`, verified on `gnoland-1` mainnet and `onyx-1` testnet, `v1.8.1`), `gno.land/p/nt/avl/v0`, `mux/v0`, `markdown/sanitize/v0`.
- **Orchestrator & Server**: Go (`1.25+`), `github.com/gnolang/gno/gno.land/pkg/gnoclient@v1.8.1-rc.1`, pure-Go SQLite (`modernc.org/sqlite` WAL mode), SSE live streaming, single static binary with embedded web assets (`-tags embedweb`).
- **Web App**: React 19, Vite 8, TypeScript, pure event-reducer UI, 16-bit pixel-art tavern interior, carved oak table, card back, and 8 character portraits with expression overlays, HTML `<canvas>` confetti, Web Audio tavern SFX (11 Kenney CC0 WAV effects), self-hosted SIL OFL 1.1 fonts.

```text
cmd/server/             Go live HTTP server entrypoint
internal/config/        Env parsing & validation (zero secret logging)
internal/chain/         gnoclient wrapper, 9 per-key serial queues, gas & sequence safety
internal/llm/           Groq/OpenRouter House + 7-provider BYOK client, prompts, JSON parser, budget ledger
internal/engine/        Match state machine, commit-reveal, isolated SeatView, retry/fallback
internal/api/           HTTP REST + SSE hub, Detective spoiler policy, sessions, rate limits, admin
internal/store/         SQLite WAL store (matches, events, visitors, settings, budget_ledger)
internal/content/       Embedded providers.json, roster.json, personalities.json, scenarios.json, narrator.json
realm/imposterinn/      Gno referee realm, Render pages, and 15 unit test suites
web/                    React + Vite pixel-art tavern UI and Go embed adapters
scripts/                deploy.sh, seed_matches.sh, backup_db.sh, fund_check.sh, pick_roster.sh, secret_scan.sh
deploy/                 systemd units, Caddyfile, and VPS production setup guide
docs/                   Frozen contracts (CONTRACTS.md), table-scene.png, SUBMISSION_CHECKLIST.md
```

---

## Run Locally, Test, and Deploy

### 1. Run Realm Tests (`gno test`)

```bash
cd realm
gno fmt -w ./imposterinn
gno lint ./imposterinn
gno test -v ./imposterinn
```

### 2. Run Go Backend Tests & Build Single Embedded Binary

```bash
cd web && npm ci && npm run build && cd ..
go vet ./...
go test -v ./...
go build -tags embedweb -o bin/imposterinn ./cmd/server
```

### 3. Configure Live Environment & Run Against `gnoland-1` (or `onyx-1`)

Copy `.env.example` to `.env` (never commit `.env`), then configure:

- **Gno.land chain & signers**: set `GNO_CHAIN_ID` (`gnoland-1` for mainnet or `onyx-1` for testnet), `GNO_RPC_URL`, `GNO_GNOWEB_URL`, `GNO_REALM_PATH`, `DEALER_MNEMONIC`, and `AGENT_1_MNEMONIC`..`AGENT_8_MNEMONIC` (with `dealer` and active seats `agent1..agent4` funded for fees and storage deposits).
- **Live LLM House Provider**: set `GROQ_API_KEY` for the default `HOUSE_PROVIDER=groq`, and/or `OPENROUTER_API_KEY` for `HOUSE_PROVIDER=openrouter` (verified `$0` free Nemotron models + `openrouter/free`, switchable live at runtime in Settings). Or leave House keys empty and deal 100% live 4-seat **BYOK** matches directly in the UI.

Verify on-chain account balances and start the live server:

```bash
./scripts/fund_check.sh
./bin/imposterinn -env .env
```

Open `http://127.0.0.1:8080/` to deal live matches.

### 4. Live Frontend Dev Server (Optional Hot Reload)

With the live Go server running on `http://127.0.0.1:8080`, you can run Vite in dev mode (`web/vite.config.ts` proxies `/api` to `http://127.0.0.1:8080`):

```bash
cd web
npm run dev
# Open http://127.0.0.1:5173/ (set ALLOWED_ORIGIN=http://127.0.0.1:5173 in .env for dev mutations)
```

### 5. Deploy Realm & Binary (Idempotent)

```bash
./scripts/deploy.sh --env .env
```

See [deploy/VPS_SETUP.md](deploy/VPS_SETUP.md) for systemd, Caddy TLS, UFW firewall (ports 22/80/443 only), nightly SQLite backups, and 7-day log retention.

---

## Security

For vulnerability reporting, supported versions, and full security details, see our [Security Policy (SECURITY.md)](SECURITY.md) or submit a private report via [GitHub Security Advisories](https://github.com/jubayir-hub-69/imposter-inn/security/advisories/new).

Key security and cost controls enforced in code:

- **Secrets hygiene**: `.env` is gitignored; `scripts/secret_scan.sh` runs in the Git pre-commit hook and GitHub Actions CI; dedicated low-balance operator and agent keys are kept out of source control; API keys and mnemonics are redacted from logs and errors.
- **BYOK & wallet authentication**: Saved BYOK keys are tied to an Adena wallet `g1` identity verified via signed challenge nonces, encrypted at rest with **AES-256-GCM**, decrypted only in server memory per match, and never logged, written on-chain, or returned to the browser.
- **Web security**: Strict `Content-Security-Policy` (`script-src 'self'`, `object-src 'none'`, `frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, HSTS on HTTPS, strict `ALLOWED_ORIGIN` CORS (no wildcard), `HttpOnly`/`SameSite=Lax`/`Secure` 128-bit session cookies rotated on match creation, plain-text-only React rendering (zero `dangerouslySetInnerHTML`).
- **Admin isolation**: `/admin/status`, `/admin/kill-switch`, and `/admin/seed-match` require loopback remote address + constant-time `ADMIN_TOKEN` and are blocked externally at the edge.
- **Prompt, availability & move safety**: Public transcripts are passed to models as quoted untrusted data with an explicit anti-injection directive; pre-deal and pre-round agent health checks flag out-of-credit, rate-limited, or auth-failing seats before spending GNOT; strict JSON validation with one retry then safe `"..."` fallback; all moves validated independently by the Gno realm.
- **Cost & abuse caps**: Per-match call cap (`110`), output token cap (`220`), wall-clock cap (`720s`), concurrency cap (`3`), per-visitor hourly cap (`2`), global daily cap (`40`), daily and total USD budget caps (`$2.00` / `$8.00`), and instant kill switch. When any cap is reached, the Deal button gracefully switches to **Watch a replay**.

---

## License

This project's source code and original artwork are licensed under the **MIT License** — see [LICENSE](LICENSE) for the full text.

Third-party sound effects (`CC0 1.0 Universal`) and self-hosted fonts (`SIL OFL 1.1`) retain their respective open licenses; full attributions and license records are documented in [ASSETS.md](ASSETS.md). Architecture measurements, live `gnoland-1` and `onyx-1` gas/storage logs, and audit findings are in [DECISIONS.md](DECISIONS.md). Frozen cross-track interfaces are in [docs/CONTRACTS.md](docs/CONTRACTS.md).

---

## Roadmap

- Event-only transcript storage mode (v2) to cut per-match on-chain storage deposit by ~85%
- Tavern chips and prediction pool
- Playable human seat joining 3 AI models at the oak table
- Caught-imposter last-chance secret guess mechanic
- Elo ratings and cross-season leaderboards
