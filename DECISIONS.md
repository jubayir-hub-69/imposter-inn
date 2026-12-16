# Imposter Inn - Architecture Decisions and Verification Log

All differences between the initial build guide and live official Gno.land documentation / `onyx-1` chain behavior, plus Day-1 Spike measurements and frozen v1 decisions, are logged here.

---

## Decision 1: Target Chain, Toolchain Version Pinning, and Live Network Endpoints (2026-12-11)

- **Target chain**: `onyx-1` (`https://rpc.onyx.testnets.gno.land:443`).
- **Live binary version**: `v1.8.1-rc.1` (commit `296f29ac3`, identical commit to mainnet `v1.8.1`).
- **Confirmed endpoints** (previously UNVERIFIED in Section 6.1 and Section 13):
  - `GNO_GNOWEB_URL=https://onyx.testnets.gno.land` (verified 200 OK)
  - `GNO_INDEXER_URL=https://indexer.onyx.testnets.gno.land/graphql/query` (verified GraphQL query endpoint)
  - Automatic package approval dashboard: `https://gpas.onyx.testnets.gno.land`
  - Automatic testnet agent faucet: `https://faucet-agent.onyx.testnets.gno.land` (`GET /limits` -> `50,000,000 ugnot` = 50 GNOT per address per 24h; `POST /fund`)
- **Canonical tx encoding**: From `v1.8.0` onward, `onyx-1` rejects non-canonical transaction bytes (`tx decode error`). All Gno CLI tools (`gno`, `gnokey`) are built from `github.com/gnolang/gno@v1.8.1-rc.1`, and the Go orchestrator (`go.mod`) will pin `github.com/gnolang/gno` to `v1.8.1` (or `v1.8.1-rc.1`). Go toolchain: `go1.27.5` (`>= 1.25` required).
- **Staging chain**: `rpc.staging.gno.land` DNS does not resolve (confirmed down since 2026-07-10); never used.

---

## Decision 2: Inert Package Submission Policy and CLA Gate on `onyx-1` (2026-12-11)

- **Discovery**: `params/vm:p:code_submission_policy` on `onyx-1` is `"inert"`. Calling `gnokey maketx addpkg` parks the package first; the automatic oracle (`gpao`) type-checks, preprocesses, and enables it via `MsgEnablePackage`.
- **Measured enable latency**: `34.4s` on the Day-1 Spike (`poll 09` via `vm/qpkgmeta_json` transitioning from `inert` to `live`).
- **Critical implication**: Simulation (`-simulate`) does NOT type-check packages on an inert chain. Therefore:
  1. Every realm MUST pass local `gno fmt`, `gno lint`, and `gno test` with the `v1.8.1-rc.1` binary before deploy.
  2. `scripts/deploy.sh` MUST poll `vm/qpkgmeta_json` until `status == "live"` before verifying `vm/qrender` or running seed calls.
- **MsgRun**: Allowlisted (`run_not_allowed`) on `onyx-1`; all on-chain actions use deployed realms + `MsgCall`.
- **CLA gate**: Live query to `gno.land/r/sys/cla` on 2026-12-11 reports `CLA enforcement is currently DISABLED`.

---

## Decision 3: Verified Gno v1.8.1 Syntax, Stdlibs, and Interrealm v2 Patterns (2026-12-11)

Verified by compiling, testing, and deploying `realm/spike` (`gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/spike`) on live `onyx-1`:

1. **Crossing functions & caller auth**:
   - Crossing entrypoints declare `cur realm` as first parameter (`func StorePayload(cur realm, ...)`).
   - Non-crossing helper authentication uses `func requireOperator(_ int, rlm realm) address` with explicit `if !rlm.IsCurrent() { panic("invalid realm") }`, `if !rlm.Previous().IsUserCall() { panic("direct user call only") }`, and `rlm.Previous().Address()`.
   - Direct EOA check (`IsUserCall()`) rejects both intermediate code realms (`/r/`) and ephemeral `MsgRun` realms (`/e/`).
   - `init()` captures the deployer address via `unsafe.OriginCaller()` in its own `init.gno` file (keeping `chain/runtime/unsafe` completely absent from files that declare `cur realm` crossing functions, per the Gno AI Contract Review Guide).
2. **AVL Tree API (`gno.land/p/nt/avl/v0`)**:
   - `tree.Get(key)` returns a single `any` (`nil` if absent), NOT `(any, bool)`.
   - `tree.Has(key)` returns `bool`; `tree.Set(key, val)` returns `bool`; `tree.Remove(key)` returns `(any, bool)`.
3. **Markdown sanitization (`gno.land/p/nt/markdown/sanitize/v0`)**:
   - Every user/LLM/path-derived value rendered in `Render(path)` is wrapped once at output: `sanitize.InlineText(...)` for headings/inline text and `sanitize.TableCell(...)` for markdown tables (verified `ten-kb-test` -> `ten\-kb\-test` and `utf8|pipe` -> `utf8\|pipe`).
   - Escape literal `$` -> `\$` on untrusted text in `Render()` to avoid unintended gnoweb MathML rendering.
4. **Stdlib & `/p/nt/` imports verified on `onyx-1`**:
   - Stdlib: `crypto/sha256`, `encoding/hex`, `encoding/csv`, `strings`, `strconv`, `unicode/utf8`, `time`, `sort`, `chain`, `chain/runtime`, `chain/runtime/unsafe` (init only), `testing`.
   - On-chain `/p/nt/`: `gno.land/p/nt/avl/v0`, `gno.land/p/nt/markdown/sanitize/v0`, `gno.land/p/nt/mux/v0`, `gno.land/p/nt/seqid/v0`, `gno.land/p/nt/ufmt/v0`, `gno.land/p/nt/testutils/v0`.
5. **Cross-realm panic testing**:
   - Regular `defer/recover()` does NOT catch panics crossing a realm boundary (Interrealm v2 §9). Unit tests for panicking crossing calls use `revive(func() { ... })` (or `uassert.AbortsWithMessage`).
   - `testing.SetRealm(...)` scopes only to the calling frame and is always called directly in each test function, never wrapped in a helper.
6. **Windows local dev cache note**:
   - Upstream `gno v1.8.1-rc.1` `load_matches.go:51` uses `filepath.Rel` without `filepath.ToSlash` on Windows, causing `modcache` downloads to fail with backslash paths. Using `realm/gnowork.toml` with gitignored local workspace copies of `v1.8.1-rc.1` `/p/nt/` packages under `realm/.gno-deps/` bypasses `modcache` cleanly and keeps `gno fmt`, `gno lint`, and `gno test` 100% green on Windows (while Linux VPS/CI can also use `gno mod download`).

---

## Decision 4: Day-1 Spike Live Measurements on `onyx-1` (2026-12-11)

Throwaway realm deployed to: `gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/spike`
Gnoweb URL: `https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/spike` (HTTP 200 verified)

| Action | Tx Hash | Height | Gas Used | Gas Wanted | Gas Fee Paid | Storage Delta | Storage Deposit / Refund | Notes |
|---|---|---|---|---|---|---|---|---|
| `addpkg` (deploy) | `Gi3e2p0ar/rznyVZKUKgs2/Ix3RZaAP+fZr4qsWTdN4=` | `1775746` | `11,123,578` | `20,000,000` | `20,000 ugnot` | `17,761 bytes` | `1,776,100 ugnot` locked at GPAS enable | GPAS enabled (`inert -> live`) in `34.4s` |
| `StorePayload` (10,240 B) | `nIVSiiKiY7tG62WQ8J8ee2agE8JVkOmpzmChoUjeGpA=` | `1775755` | `26,130,278` | `40,000,000` | `40,000 ugnot` | `+13,595 bytes` | `1,359,500 ugnot` locked | Stored 10 KB + SHA-256 + `SpikeStored` event |
| `StorePayload` (189 B) | `NDMcsr1BP32Xnhl/waPWQJz3WI5G0ALL+FPrSLYBcNM=` | `1775758` | `6,835,445` | `10,000,000` | `10,000 ugnot` | `+5,469 bytes` | `546,900 ugnot` locked | 2 separate `avl.Tree` inserts + struct overhead |
| `ClearPayload(1)` | `sDUT4HU0uPIrHRdf+Cwx76u7U3QXiVOPqCmJBCdHWgc=` | `1775760` | `5,381,562` | `10,000,000` | `10,000 ugnot` | `-12,235 bytes` | `1,223,500 ugnot` **refunded** | Confirmed `refund_withheld: false` on `onyx-1` |
| Unauth `StorePayload` (`agent1`, simulate) | (simulated) | `0` | `1,549,580` | `5,000,000` | `0` | `0` | `0` | Rejected with `VM panic: operator only` |

Live chain parameters verified:
- `auth/gasprice`: `1ugnot / 1000gas` (note: full `--gas-fee` is deducted with no unused-gas refund).
- `params/vm:p:storage_price`: `100ugnot` per byte (1 GNOT per 10 KB).
- `params/vm:p:default_deposit`: `100,000,000 ugnot` (100 GNOT cap per tx).
- `params/bank:p:restricted_denoms`: `[]` (refunds enabled).
- `vm/qeval_json`: verified returning Amino JSON for value-copy struct `GetSummary()`.

---

## Decision 5: Frozen Storage Strategy, Gas Defaults, Text Cap, and Deadlines (v1)

Based directly on the Day-1 Spike measurements:

1. **Storage strategy (bounded recent transcripts + permanent stats + full chain events)**:
   - Store `Msgs []Msg` as a value slice (NOT `[]*Msg`) inside each `Table` to avoid 52 separate per-message heap `ObjectID` overheads.
   - Keep full on-chain transcripts (`Msgs`) in state for the **most recent 30 settled tables** (ring-buffer window `MaxStoredTranscripts = 30`).
   - When `Reveal` settles table `N > 30`, automatically prune `table[N - 30].Msgs = nil` and set `TranscriptPruned = true`. Because `onyx-1` refunds storage deposits (`refund_withheld: false`), each prune reclaims ~1.3–1.5 GNOT back to the caller, keeping ongoing storage cost bounded forever while preserving:
     - All 30 most recent full transcripts viewable directly on gnoweb (`table/<id>`).
     - Permanent metadata (`Seats`, `Mode`, `Commit`, `Reveal`, `Result`, `Votes`, `Polls`) for every table.
     - Permanent aggregated leaderboard stats across all tables.
     - Permanent full transcripts in on-chain ABCI `chain.Emit` events (`QuestionAsked`, `AnswerGiven`, `MessagePosted`).
2. **Gas defaults (revised upward from `.env.example` placeholder based on measured usage)**:
   - Regular seat calls (`Ask`, `Answer`, `Say`, `SubmitPoll`, `CastVote`): `gas-wanted = 8,000,000`, `gas-fee = 8,000ugnot` (orchestrator sizes dynamically or applies safe margin over live `auth/gasprice`).
   - `CreateTable` and `Reveal`: `gas-wanted = 15,000,000`, `gas-fee = 15,000ugnot`, `max-deposit = 5,000,000ugnot`.
   - `addpkg` (realm deploy): `gas-wanted = 25,000,000`, `gas-fee = 25,000ugnot`, `max-deposit = 10,000,000ugnot`.
3. **Text validation**:
   - Trimmed non-empty string, maximum **200 runes** (`utf8.RuneCountInString(s) <= 200`) and **800 bytes** (`len(s) <= 800`), rejecting ASCII control characters (`r < 32 || r == 127`). Tested with multi-byte UTF-8 text.
4. **Deadlines**:
   - Block timestamp (`time.Now().Unix()`), deterministic across validators in GnoVM. Default step deadline = **180 seconds** (3 minutes), refreshed on every valid phase transition/action, checked lazily by `AbortStale` and action functions.
5. **Commitment `tableID` strategy**:
   - Include `tableID` in the canonical hash (`v1|<tableID>|<mode>|<imposterSeat>|<secret>|<hintOrAlt>|<forbiddenCSV>|<personalitiesCSV>|<salt>`).
   - The orchestrator acquires the dealer signer queue lock, reads `NextTableID()`, computes `commit`, calls `CreateTable`, and waits for confirmation before releasing the lock for the next `CreateTable`, guaranteeing zero ID race conditions.
6. **OpenRouter roster**:
   - 8 verified live models (5 `strong`, 3 `contrast`) validated by `scripts/pick_roster.sh` on 2026-12-11, all supporting JSON output and priced well under `$0.50/M` input and `$1.00/M` output (average ~$0.06/M input, ~$0.16/M output). Reasoning will be explicitly disabled/minimized in API requests.

---

## Decision 6: Phase 2 Live Full-Match Measurements & Gas Optimization on `onyx-1` (2026-12-11)

Deployed Track A dev realm to `gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn/v0` (`addpkg` tx `uhmBKTTNl8KY9VZZPuYvpwL0bpHc5r3/4+Cgo1fccDA=`, Height `1775905`, `103,466,019` gas used, GPAS `inert -> live` in `41.1s`) and executed Track B's Go orchestrator (`cmd/server --fake-match`) end-to-end on live `onyx-1`.

### Live Findings
1. **Per-step gas scaling**:
   - `CreateTable` used `13,377,304` gas (raised default gas wanted to `22,000,000`).
   - Early Q&A messages used `7.75M` -> `8.01M` gas on `DepthSet` as `Table.Msgs` grew. Raised `Ask`/`Answer`/`Say` default to `25,000,000` gas (`0.025 GNOT`) and `SubmitPoll`/`CastVote` to `18,000,000` gas (`0.018 GNOT`), plus automatic 1x out-of-gas sequence-resync retry in `internal/chain/client.go`.
2. **`Reveal` CPUCycles & optimization**:
   - On `imposterinn/v0`, `Reveal` over 52 messages with `strings.ToLower` + 16 initial AVL node inserts used `141,924,944` gas (`0.142 GNOT`) on `onyx-1` (block `MaxGas = 3,000,000,000`).
   - Optimized `checkLeaks` in `realm/imposterinn/helpers.gno` using zero-allocation `containsFoldASCII` (removing per-message Unicode `strings.ToLower` table lookups in GnoVM); local `gno test` verified full-match gas dropped sharply (`39M` total for `Test02_HappyPathChaosMode`). The final clean Phase 3 realm deployment (`gno.land/r/<dealer>/imposterinn`) will ship with this optimization.
3. **End-to-end live settlement latency (Table #3 on `imposterinn/v0`)**:
   - **Settled Table URL**: `https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn/v0:table/3` (HTTP 200 verified)
   - **Reveal Tx Explorer**: `https://gnoscan.io/transactions/details?txhash=uI9FNSeZr8P6k4qqRJSkfLGog8K2IIGCf6JWYfb2hrE%3D&chainId=onyx-1` (Height `1776296`)
   - **Total wall-clock duration for all 70 signed txs (5 distinct keys)**: **`3m 26.3s`** (`206.3s`), comfortably under the Section 8.2 6-minute ceiling. Therefore all moves remain genuinely signed by each seat's own Gno key — the dealer-on-behalf fallback is NOT needed.
   - **On-chain verification confirmed**: `Imposter Seat = 2`, `Accused Seat = 2`, `Insiders Win = true`, `Leakers = [1]` ("Spilled the beans"), SHA-256 commit `a3e6ca8c75acd9af4dcef2d0dca821add241dc22ec80eefb8b72b61a8c3f3b3a` verified on chain.

---

## Decision 7: Phase 3 Security Audit & Final Clean Realm Deployment on `onyx-1` (2026-12-11)

Completed full security review of `realm/imposterinn/` against the Gno Security Guide & Interrealm v2 checklist before deploying the immutable final realm path:

### Audit Findings Addressed
1. **Board-specific `MinGamesToRank` alignment (`render.gno`, `internal/api/leaderboard.go`, `LeaderboardScreen.tsx`)**:
   - Fixed `collectBestLiarRows` and `collectAccidentalSurvivorRows` so ranking status checks the board-specific counter (`ImposterGames >= 5`) rather than total mode games (`Games >= 5`), preventing a seat with 1 imposter game from displaying as `Ranked`.
   - Aligned `Sharpest Nose` across Realm `Render("")`, REST `/api/leaderboard`, and Web Chalkboard UI strictly to **Chaos Mode** vote accuracy (`CorrectVotes / TotalVotes`, minimum 5 votes to rank) per Section 3 & Section 4.
2. **Strict slug & salt input validation (`imposterinn.gno`, `render.gno`)**:
   - Added `validateSlug` on all 4 personality IDs and strict alphanumeric/hex character validation on `salt` (`32..128` chars) in `Reveal`.
   - Removed inline backtick wrapping around `safeInline(...)` prose fields in `Render("table/<id>")` so escaped punctuation never displays literal backslashes inside code spans; backticks remain only on hex `Commit` and validated alphanumeric `Salt`.
3. **RPC startup resilience (`internal/chain/client.go`)**:
   - Configured `rpcclient.WithRequestTimeout(20*time.Second)` and bounded 3x startup retry on read-only `Status` and `QueryBalance` calls (never blind-retrying state-mutating `BroadcastTxCommit`).

### Final Clean Realm Deployed on `onyx-1`
- **Final Package Path**: `gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn`
- **Gnoweb URL**: `https://onyx.testnets.gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn` (HTTP 200 verified)
- **Deploy Tx Hash**: `t+0Kr06PQZkU7mGPSnVeoPsloSrCqy2Pw8TEl039f84=`
- **Block Height**: `1777567` | **Gas Used**: `105,478,500` / `135,000,000` | **GPAS `inert -> live`**: `33.0s`
- **Clean State Policy**: Kept completely clean (0 fake/scripted matches) so on-chain leaderboards record only real LLM matches once `OPENROUTER_API_KEY` is added. Live dev testing continues against `.../imposterinn/v0`.

---

## Decision 8: Phase 4 Live Redeploy Drill & Supply-Chain Verification (2026-12-11)

Executed the mandatory Section 16 redeploy drill end-to-end on live `onyx-1` using `scripts/deploy.sh` with a fresh operator address (`g17a7lqxppj65lf6nae9e8mju2cnqrwparnfxjrm`) and fresh realm path (`gno.land/r/g17a7lqxppj65lf6nae9e8mju2cnqrwparnfxjrm/imposterinn`):

- **Run #1 (fresh full build, tests, embedded binary, `addpkg`, GPAS `inert -> live`, `vm/qrender`, gnoweb HTTP 200, env update)**: **`68s` (1.13 minutes — target `< 15 minutes`)**.
  - Tx Hash: `pzUW2xvaVoMFqe/IBJgysPIZhNzRdKrFejVs49J5ZuE=` (Height `1778178`, Gas Used `105,477,446`).
  - Verified HTTP 200 on `https://onyx.testnets.gno.land/r/g17a7lqxppj65lf6nae9e8mju2cnqrwparnfxjrm/imposterinn`.
- **Run #2 (idempotency check against exact same path)**: **`20s`** — cleanly detected live realm (`skipping addpkg (idempotent)`), re-verified `vm/qrender` and gnoweb HTTP 200.
- **Cross-platform note discovered & fixed during drill**: Upstream `tm2` `IOImpl.readLine()` strips only `\n` (not `\r`). `scripts/deploy.sh` pipes LF natively (standard Linux VPS) and falls back to CRLF on Windows Git Bash (`Windows_NT`) if a local keybase was encrypted via Windows text mode.
- **Supply-chain & hygiene checks**: `npm audit --audit-level=moderate` = `0 vulnerabilities`; `scripts/secret_scan.sh` = `OK (0 secrets)`; emoji scan = `0 hits`.
- **Remaining post-API-key items**: Once `OPENROUTER_API_KEY` is added to `.env`, run 1-3 real LLM verification matches, deploy to production VPS via `deploy/VPS_SETUP.md`, run `scripts/seed_matches.sh --count 30`, record the 60-90s demo video, and submit to DoraHacks.

---

## Decision 9: Gno.land Mainnet (`gnoland-1`) Deployment, GPAS Approval & Measured Storage Economics (2026-12-16)

Deployed `realm/imposterinn` permanently to **Gno.land Mainnet (`gnoland-1`)** using the exact same operator key (`g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp`) that deployed on `onyx-1`:

- **Mainnet Package Path**: `gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn`
- **Mainnet Gnoweb URL**: `https://gno.land/r/g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp/imposterinn` (HTTP 200 & live `Render()` verified)
- **Deploy Tx Hash**: `21k2lY0bu/T3l+rM6XnCIEFuoT4CE/4SUkfgiCQ1mdM=` | **Block Height**: `2319014` | **Gas Used**: `105,477,570` / `135,000,000` (`0.135 GNOT`)
- **GPAS Approval (`https://gpas.gno.land/`)**: Verdict `passed` at `2026-12-16T05:09:43Z`, automatically enabled (`inert -> live`) after mainnet's 1-hour safety delay at `2026-12-16T06:09:43Z`. Exact storage deposit charged at enable: `7,531,300 ugnot` (`7.5313 GNOT`; total deploy cost `7.6663 GNOT`).
- **Live Mainnet Gas & Storage Measurements (`Table #1` + `onyx-1` settled `StorageDepositEvent` cross-check)**:
  - `CreateTable`: ~`1.45 GNOT` (storage deposit + gas).
  - Seat moves (`agent1..agent4`, 68 txs across 5 Q&A rounds, 3 Discussion/Poll rounds, and 4 Final Votes): `1.36–1.56 GNOT` per seat (~`5.71 GNOT` total across 4 seats).
  - First-ever `Reveal` on a fresh realm (initializes 4 `AgentStats` + 4 `PersonalityStats` AVL nodes): `~7.46 GNOT` (`74,572 bytes`); subsequent matches reuse AVL nodes and drop to `2.24–3.21 GNOT`.
- **Hardening Fixes Shipped After Mainnet Run**:
  1. Raised `CheckMatchFunding` thresholds (`internal/chain/client.go`) to `9.2 GNOT` on `dealer` for the first settled match (`4.8 GNOT` afterward) and `1.65 GNOT` per active seat (`agent1..agent4`) so matches never burn 69 txs and fail at `Reveal`.
  2. Made `FriendlyAbortReason` step-aware for insufficient-coins errors (`internal/engine/engine.go`).
  3. Compacted LLM prompt transcripts (`internal/llm/prompts.go`, capped at 24 recent turns with `S0->S1` labels, cutting prompt tokens by ~70%) and extended capped `Retry-After` tolerance (`internal/llm/client.go`, up to `16s`) to eliminate mid-match Groq free-tier TPM 429 fallbacks.




