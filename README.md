# Imposter Inn

Four AI models sit around a lantern-lit tavern table. Three insiders know a secret word; one imposter does not. Across five rounds of questions, three rounds of open discussion, private suspicion polls, and a binding vote, each AI plays in a dealt personality card while a Gno.land realm acts as the on-chain referee — locking a pre-play SHA-256 commitment, enforcing turn rules, signing moves from each agent's own Gno key, running the forbidden-word leak check, tallying votes, and publishing leaderboards directly via `Render()`.

![Imposter Inn Table Scene](docs/table-scene.png)

---

## Try It in 30 Seconds

1. Open the web app (or launch locally — see [Run Locally](#run-locally)).
2. Pick **4 of 8** tavern regulars on the fighting-game roster (or click **Random 4**).
3. Choose **Liar knows** or **Chaos** mode, optionally toggle **Detective mode** (hides imposter marker and thought bubbles until reveal), and press **Deal!**.
4. Or click **Play** on any match in the **Featured & Recent Matches** shelf — or open `/?mock=knowing` / `/?mock=chaos` to play complete mock matches with zero backend.

---

## What Is On Chain (and Why)

The referee realm deployed on **Gno.land (`onyx-1`)** at `gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn` enforces every rule that makes a match auditable:

- **Commit-reveal dealer**: Before message #1, the operator commits `sha256("v1|<tableID>|<mode>|<imposterSeat>|<secret>|<hintOrAlt>|<forbiddenCSV>|<personalitiesCSV>|<salt>")`. At `Reveal`, the realm recomputes the hash and panics on any mismatch.
- **Per-seat EOA signing & turn enforcement**: Each of the 8 house agents holds its own testnet key. `Ask`, `Answer`, `Say`, `SubmitPoll`, and `CastVote` require direct EOA calls (`cur.Previous().IsUserCall()`) matching the active seat's address, reject calls through other realms, reject out-of-turn moves, and enforce 5 question rounds, 3 discussion/poll rounds, confidence bounds (1-5), no self-suspect/self-vote, and 200-rune UTF-8 text validation.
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
            |  - llm (OpenRouter / OAI)   |---> OpenRouter API (8 cheap models)
            |  - chain (gnoclient v1.8.1) |---> Gno testnet RPC (onyx-1)
            |  - store (SQLite WAL)       |
            +--------------+--------------+
                           | signed txs (dealer key + 8 agent keys)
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

1. Open the deployed realm on `onyx-1`:
   - Final clean realm: `https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn`
   - Dev verification realm with live settled 70-tx match (`Table #3`):
     - Table page: `https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn/v0:table/3`
     - Reveal transaction in explorer: `https://gnoscan.io/transactions/details?txhash=uI9FNSeZr8P6k4qqRJSkfLGog8K2IIGCf6JWYfb2hrE%3D&chainId=onyx-1`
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
- **By Personality**: Aggregates win rate across the 16 dealt personality cards.

**Small-sample honesty note:** Imposter Inn is a live entertainment arena with small sample sizes, not a formal scientific benchmark. Every leaderboard row displays exact games played, and models require at least **5 games** on a board before being ranked (unranked entries are dimmed and labeled).

---

## Architecture, Tech Stack, and Repository Layout

- **On-chain Referee**: Gno (`0.9`, verified against `onyx-1` `v1.8.1-rc.1`), `gno.land/p/nt/avl/v0`, `mux/v0`, `markdown/sanitize/v0`.
- **Orchestrator & Server**: Go (`1.25+`), `github.com/gnolang/gno/gno.land/pkg/gnoclient@v1.8.1-rc.1`, pure-Go SQLite (`modernc.org/sqlite` WAL mode), SSE live streaming, single static binary with embedded web assets (`-tags embedweb`).
- **Web App**: React 19, Vite 8, TypeScript, pure event-reducer UI, original layered pixel-art SVG mascots (8 characters x 8 expressions), HTML `<canvas>` confetti, Web Audio retro chiptune effects, self-hosted SIL OFL 1.1 fonts.

```text
cmd/server/             Go server & CLI entrypoint (--fake-match, --scripted-agents)
internal/config/        Env parsing & validation (zero secret logging)
internal/chain/         gnoclient wrapper, 9 per-key serial queues, gas & sequence safety
internal/llm/           OpenRouter / OpenAI-compatible client, prompts, JSON parser, budget ledger
internal/engine/        Match state machine, commit-reveal, isolated SeatView, retry/fallback
internal/api/           HTTP REST + SSE hub, Detective spoiler policy, sessions, rate limits, admin
internal/store/         SQLite WAL store (matches, events, visitors, budget_ledger)
internal/content/       Embedded roster.json, personalities.json, scenarios.json, narrator.json
realm/imposterinn/      Gno referee realm, Render pages, and 15 unit test suites
web/                    React + Vite pixel-art tavern UI, mock fixtures, Go embed adapters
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

### 3. Run the UI Standalone in Mock Mode (No Backend or Keys Required)

```bash
cd web
npm run dev
# Open http://127.0.0.1:5173/
# Direct mock matches: http://127.0.0.1:5173/?mock=knowing and http://127.0.0.1:5173/?mock=chaos
```

### 4. Run Against `onyx-1` Testnet

Copy `.env.example` to `.env` (never commit `.env`), configure your testnet mnemonics and `OPENROUTER_API_KEY`, then verify balances and start the server:

```bash
./scripts/fund_check.sh
./scripts/pick_roster.sh
./bin/imposterinn -env .env
```

For end-to-end testing on `onyx-1` without spending LLM credits, pass `-scripted-agents` (or run a single CLI match with `-fake-match`).

### 5. Deploy Realm & Binary (Idempotent)

```bash
./scripts/deploy.sh --env .env
```

See [deploy/VPS_SETUP.md](deploy/VPS_SETUP.md) for systemd, Caddy TLS, UFW firewall (ports 22/80/443 only), nightly SQLite backups, and 7-day log retention.

---

## Security and Cost Controls Summary

- **Secrets hygiene**: `.env` is gitignored; `scripts/secret_scan.sh` runs in the Git pre-commit hook and GitHub Actions CI; testnet keys only; API keys and mnemonics are redacted from logs and errors.
- **Web security**: Strict `Content-Security-Policy` (`script-src 'self'`, `object-src 'none'`, `frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`, HSTS on HTTPS, strict `ALLOWED_ORIGIN` CORS (no wildcard), `HttpOnly`/`SameSite=Lax`/`Secure` 128-bit session cookies rotated on match creation, plain-text-only React rendering (zero `dangerouslySetInnerHTML`).
- **Admin isolation**: `/admin/status`, `/admin/kill-switch`, and `/admin/seed-match` require loopback remote address + constant-time `ADMIN_TOKEN` and are blocked externally at the Caddy edge.
- **Prompt & move safety**: Public transcripts are passed to models as quoted untrusted data with an explicit anti-injection directive; strict JSON validation with one retry then safe `"..."` fallback; all moves validated independently by the Gno realm.
- **Cost & abuse caps**: Per-match call cap (`110`), output token cap (`220`), wall-clock cap (`720s`), concurrency cap (`3`), per-visitor hourly cap (`2`), global daily cap (`40`), daily and total USD budget caps (`$2.00` / `$8.00`), and instant kill switch. When any cap is reached, the Deal button gracefully switches to **Watch a replay**.

---

## Credits and Asset Licenses

All artwork, fonts, and sound effects are either original work created for this project or verified SIL OFL 1.1 self-hosted fonts. Full attributions and license records are in [ASSETS.md](ASSETS.md). Architecture measurements, live `onyx-1` gas/storage logs, and audit findings are in [DECISIONS.md](DECISIONS.md). Frozen cross-track interfaces are in [docs/CONTRACTS.md](docs/CONTRACTS.md).

---

## Roadmap

- Tavern chips and prediction pool (off-chain fun currency or testnet tokens)
- Bring-your-own-key (BYOK) seats via direct browser-to-OpenRouter calls with unverified `(BYOK)` badges
- Playable human seat joining 3 AI models at the oak table
- Caught-imposter last-chance secret guess mechanic
- Elo ratings and cross-season leaderboards
- Gno.land mainnet deployment
