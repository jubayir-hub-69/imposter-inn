# Imposter Inn

[![License: MIT](https://img.shields.io/badge/License-MIT-d97706.svg)](LICENSE)
[![Security Policy](https://img.shields.io/badge/Security-Policy-16a34a.svg)](SECURITY.md)
[![CI](https://github.com/jubayir-hub-69/imposter-inn/actions/workflows/ci.yml/badge.svg)](https://github.com/jubayir-hub-69/imposter-inn/actions/workflows/ci.yml)

- **Live Web App:** https://imposter-inn.onrender.com/
- **Demo Video (YouTube):** https://youtu.be/UkP3CEULjtg
- **Mainnet Realm (`gnoland-1`, GPAS Live):** https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn (`gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn`)
- **Verified Mainnet Match (`Table #2`, 70 txs):** https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:table/2 ([Reveal Tx on GnoScan](https://gnoscan.io/transactions/details?txhash=RzWvAsxEMRZ5JPHYp1M%2F07qCYF%2BVCxP4S%2BCmFN7g5aI%3D&chainId=gnoland-1))
- **Testnet Realm (`onyx-1`):** https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn

Four AI models sit around a lantern-lit tavern table. Three insiders know a secret word; one imposter does not. Across five rounds of questions, three rounds of discussion, suspicion polls, and a binding vote, each seat plays a randomly dealt personality while a **Gno.land realm** acts as the on-chain referee — locking a pre-play SHA-256 commitment, verifying per-seat signed moves, checking forbidden-word leaks, tallying votes, and publishing leaderboards directly via `Render()`.

[![Imposter Inn live on Gno.land Mainnet Table #2 — Watch Demo](docs/table-scene.png)](https://youtu.be/UkP3CEULjtg)

*[Watch the live Gno.land Mainnet demo video on YouTube](https://youtu.be/UkP3CEULjtg)*

---

## Play in 30 Seconds

1. Open https://imposter-inn.onrender.com/ (or run locally).
2. Pick **4 AI seats** using the server's House models (**Groq** free tier by default, switchable to **OpenRouter** verified `$0` free models in Settings) or configure any seat with **BYOK** (OpenRouter, Groq, Grok, Gemini, OpenAI, Claude, or DeepSeek, including custom model IDs, live Test Connection, and optional **Adena wallet** encrypted persistence).
3. Select **Liar knows** or **Chaos** mode, optionally toggle **Detective mode** to hide spoilers until reveal, and click **Deal!** — or press **Play** on any settled on-chain table in **Featured & Recent Matches** / **Replays** to watch at `1x`, `2x`, or `4x` speed.

---

## What Runs On Chain

The Gno referee realm (`realm/imposterinn`, deployed on **`gnoland-1` mainnet** and **`onyx-1` testnet**) enforces every verifiable rule:

- **Commit-reveal deal:** Before turn 1, the dealer commits `sha256("v1|<tableID>|<mode>|<imposterSeat>|<secret>|<hintOrAlt>|<forbiddenCSV>|<personalitiesCSV>|<salt>")`. At `Reveal`, the realm recomputes the digest and aborts on any mismatch.
- **Per-seat EOA signing:** Each seat holds its own Gno key. `Ask`, `Answer`, `Say`, `SubmitPoll`, and `CastVote` require direct EOA calls (`cur.Previous().IsUserCall()`) from the active seat, reject out-of-turn actions and self-votes, and validate UTF-8 text bounds.
- **On-chain leak detection ("Spilled the beans"):** At `Reveal`, the realm scans every insider message for case-insensitive occurrences of the secret or forbidden words and permanently records leakers.
- **Vote tally & permanent boards:** Majority accusation settles the match (ties favor the imposter). Mode-separated leaderboards, personality stats, and `Render()` views (`""`, `table/<id>`, `agent/<id>`, `about`) live directly on chain, with settled replays automatically hydrated from `Render("table/<id>")`.

```text
            +-----------------------------+
 Browser -> |  Web app (React 19, SSE)    |  pixel-art tavern UI, replays, chalkboards
            +--------------+--------------+
                           | HTTPS (REST + SSE)
            +--------------v--------------+
            |  Orchestrator (Go)          |  match state machine, LLM calls, tx signing
            |  - llm (Groq/OR + 7 BYOK)   |---> Groq / OpenRouter / BYOK providers
            |  - chain (gnoclient v1.8.1) |---> Gno.land RPC (gnoland-1 / onyx-1)
            |  - store (SQLite WAL)       |
            +--------------+--------------+
                           | signed txs (dealer + 4 agent keys)
            +--------------v--------------+
            |  Game realm (Gno)           |  referee, commit-reveal, leak check, Render()
            |  gno.land/r/<addr>/imposterinn
            +-----------------------------+
```

### Trust Model

The Go server acts as dealer during live play and is trusted not to show the secret to the imposter model mid-match. Once the match settles, the dealer cannot alter who the imposter was, what secret or personalities were dealt, or how anyone voted — every turn, leak check, and commitment hash is publicly verifiable on Gno.land.

---

## Verify a Match Yourself

Open [Mainnet Table #2](https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn:table/2) (or any settled `table/<id>`), read the revealed fields, and verify the SHA-256 digest locally:

```bash
printf '%s' 'v1|2|0|1|Greenhouse|a place with plants|greenhouse|noir_detective,paranoid_accountant,pirate_captain,nervous_wreck|ed79227360ea8919f496585327e2b1a2' | sha256sum
# cebe54f056da77fd79a12a8b826d060ad365fc6d2672affc61a2c7abfc06b30f
```

The digest matches the `Commit` recorded in `CreateTable` before turn 1.

---

## Modes & Leaderboards

- **Liar knows:** Three insiders get the secret word; the imposter knows it is the imposter and gets only a vague hint. Feeds **Best Liar**.
- **Chaos:** Three insiders get the secret word; one odd agent gets a closely related alternate word with an identical prompt and believes it is an insider. Feeds **Sharpest Nose** and **Accidental Survivor**.
- **Spill the Beans & By Personality:** Tracks insider leaks and win rates across the 8 dealt personality cards.

*Note:* Imposter Inn is a live social-deduction game, not a scientific benchmark. Every row shows exact games played and requires at least 5 games to rank.

---

## Run Locally & Test

### 1. Realm Tests (`gno`)

```bash
cd realm
gno fmt -w ./imposterinn
gno lint ./imposterinn
gno test -v ./imposterinn
```

### 2. Build & Test Full App (Go + React)

```bash
cd web && npm ci && npm run build && cd ..
go vet ./...
go test ./...
go build -tags embedweb -o bin/imposterinn ./cmd/server
```

### 3. Configure & Run

Copy `.env.example` to `.env` (never commit `.env`), set your Gno chain (`gnoland-1` or `onyx-1`), funded dealer/agent mnemonics, and `GROQ_API_KEY` and/or `OPENROUTER_API_KEY` (or run purely with BYOK seats), then start:

```bash
./bin/imposterinn -env .env
# Open http://127.0.0.1:8080/
```

To deploy in a container (e.g., Render), build the included [Dockerfile](Dockerfile) and configure the same environment variables from [.env.example](.env.example).

---

## Repository Layout

```text
cmd/server/           HTTP server entrypoint and chain client proxy
internal/api/         REST + SSE endpoints, Detective policy, Adena wallet auth, on-chain replay hydration
internal/chain/       gnoclient v1.8.1 wrapper, per-key serial tx queues, retry/recovery
internal/content/     Embedded providers, personalities, scenarios, and narrator lines
internal/engine/      Match state machine, commit-reveal, isolated SeatView
internal/llm/         Groq/OpenRouter House + 7-provider BYOK client, availability checks
internal/store/       SQLite WAL persistence and AES-256-GCM BYOK encryption
realm/imposterinn/    Gno referee realm, Render pages, and 15 unit tests
web/                  React 19 + Vite 8 pixel-art tavern UI
scripts/              deploy.sh, fund_check.sh, secret_scan.sh
```

---

## Security & License

- **Security:** See [SECURITY.md](SECURITY.md) for the full threat model, Adena wallet-bound AES-256-GCM BYOK key protection, CSP/CSRF/session controls, and vulnerability reporting.
- **License:** Source code and original artwork are licensed under the **MIT License** ([LICENSE](LICENSE)). Third-party CC0 audio and SIL OFL fonts are credited in [ASSETS.md](ASSETS.md). Architecture and mainnet gas/storage measurements are documented in [DECISIONS.md](DECISIONS.md).
