# Imposter Inn - v1 Contracts (Frozen at Phase 1)

This document freezes the interfaces shared across Track A (Realm), Track B (Orchestrator), and Track C (Web App), strictly following Sections 7, 10, and 13 of the project build specification.

Any contract change requires updating this document and `DECISIONS.md` first.

---

## 1. Realm API Contract (Track A <-> Track B)

Package path: `gno.land/r/<operator-g1-address>/imposterinn`
Package name: `imposterinn`
Gno version: `0.9` (target chain: `onyx-1`, binary `v1.8.1-rc.1`).

### 1.1 Constants and Enums

- Mode (`int`):
  - `ModeKnowing = 0` ("Liar knows" - imposter knows it is the imposter, receives hint)
  - `ModeChaos = 1` ("Chaos" - odd agent receives `chaos_alt` with identical insider prompt)
- Phase (`int`):
  - `PhaseCreated = 0` (unused after `CreateTable`; `CreateTable` transitions directly to `PhaseQuestions`)
  - `PhaseQuestions = 1` (5 rounds x 4 seats ask+answer = 40 messages)
  - `PhaseDiscussion = 2` (3 rounds x 4 seats = 12 messages; interleaves with `PhasePolling`)
  - `PhasePolling = 3` (after each discussion round, all 4 seats submit private suspicion poll)
  - `PhaseVoting = 4` (all 4 seats cast 1 vote each)
  - `PhaseAwaitingReveal = 5` (waiting for operator `Reveal`)
  - `PhaseSettled = 6` (terminal; stats updated)
  - `PhaseAborted = 7` (terminal; not counted in win/loss stats, increments aborted count)
- Source (`string`): `"house"` or `"byok"` (v1 uses `"house"`; `"byok"` preserved for future compatibility).
- Text limits:
  - Non-empty after `strings.TrimSpace`
  - Maximum 200 runes (`utf8.RuneCountInString(s) <= 200`; byte cap also bounded at `<= 800` bytes to prevent pathological storage attacks)
  - Zero ASCII control characters (`r < 32 || r == 127`) and no bidi/NUL hazards
- Deadlines:
  - Lazy check via block time (`time.Now().Unix()` - deterministic block timestamp in Gno, default step deadline = 180 seconds, verified in Day-1 spike).

### 1.2 Authorization Rules (Interrealm v2)

- Every state-changing function is a crossing function taking `cur realm` as first parameter.
- Direct EOA calls only (`cur.Previous().IsUserCall()` must be true; calls through other realms `/r/` or ephemeral `MsgRun` `/e/` are rejected).
- Operator address is captured in `init()` via `unsafe.OriginCaller()` (persisted as `address`).
- Seat functions authenticate `cur.Previous().Address() == table.Seats[expectedSeatIdx].Addr`.
- No exported function returns a pointer or aliased slice to internal mutable state.

### 1.3 Exported Functions

#### Operator-only (crossing)

1. `CreateTable(cur realm, mode int, seatAddrsCSV string, agentIDsCSV string, modelLabelsCSV string, sourcesCSV string, commit string) int`
   - Note: CSV parameters (4 comma-separated items each; validated no commas inside values) make `gnokey maketx call` and `gnoclient` MsgCall argument encoding clean and deterministic in Gno (`MsgCall` args are strings/scalars!).
   - Validates: `mode` in `{0, 1}`; 4 valid distinct `address` entries; 4 non-empty `agentIDs`, `modelLabels`; each `source` in `{"house", "byok"}`; `commit` is exactly 64 lowercase hex characters.
   - Allocates monotonically increasing `tableID` (starting at `1`), initializes phase to `PhaseQuestions`, round `1`, turn `0`, expecting question, sets deadline, emits `TableCreated`, returns `tableID`.

2. `Reveal(cur realm, tableID int, imposterSeat int, secret string, forbiddenCSV string, personalitiesCSV string, hintOrAlt string, salt string)`
   - Allowed only when `Phase == PhaseAwaitingReveal`.
   - Validates `imposterSeat` in `[0, 3]`, non-empty `secret`, 4 personality IDs in `personalitiesCSV`, `len(salt) >= 32` (at least 16 random bytes hex-encoded).
   - Recomputes SHA-256 commitment (Section 1.4 below) and panics on mismatch.
   - Leak check: case-insensitive substring check of `secret` and every non-empty token in `forbiddenCSV` across all posted `Msgs`:
     - Any non-imposter seat (`msg.From != imposterSeat`) matching any forbidden term or `secret` is recorded in `Result.Leakers` (unique sorted seat indices) and increments that seat's `Leaks` stat ("Spilled the beans").
     - In `ModeKnowing`, if the imposter speaks the secret, it is recorded in `RevealData.ImposterSpokeSecret` (informational only, NOT a leak and does NOT increment `Leaks`).
     - In `ModeChaos`, the odd agent holds `chaos_alt` (believes it is an insider); speaking the real `secret` is also NOT counted as an insider leak in v1 (documented clearly in code comment and tested).
   - Tally votes: counts `Votes[0..3]`. Highest vote count is `Accused`. If there is a tie for highest vote count, `Accused = -1`.
   - Win condition: `InsidersWin = (Accused != -1 && Accused == imposterSeat)`. Otherwise imposter wins.
   - Updates stats strictly within `table.Mode` counters (never mixing `ModeKnowing` and `ModeChaos`), per `(ModelLabel|Source)`, per `AgentID`, and per `personalityID`.
   - Sets `Phase = PhaseSettled`, emits `TableSettled`.

#### Seat-signed (crossing)

3. `Ask(cur realm, tableID int, to int, text string)`
   - Allowed only in `PhaseQuestions` when awaiting a question.
   - Signer must be the active asker seat (`Seats[turnSeat].Addr`).
   - `to` in `[0, 3]` and `to != turnSeat`.
   - Appends `Msg{Kind: "question"}`, sets pending answerer to `to`, refreshes deadline, emits `QuestionAsked`.

4. `Answer(cur realm, tableID int, text string)`
   - Allowed only in `PhaseQuestions` when awaiting an answer.
   - Signer must be `Seats[pendingAnswerSeat].Addr`.
   - Appends `Msg{Kind: "answer"}`, advances turn (0->1->2->3; after seat 3 increments question round 1..5; after round 5 transitions to `PhaseDiscussion`, round 1), refreshes deadline, emits `AnswerGiven`.

5. `Say(cur realm, tableID int, text string)`
   - Allowed only in `PhaseDiscussion`.
   - Starting seat rotates by discussion round: round `r` (1..3) starts at seat `(r - 1) % 4` and proceeds modulo 4.
   - Signer must be current speaker.
   - Appends `Msg{Kind: "discuss"}`. After 4th message of the round, transitions to `PhasePolling` (poll round = `r`), refreshes deadline, emits `MessagePosted`.

6. `SubmitPoll(cur realm, tableID int, suspect int, confidence int)`
   - Allowed only in `PhasePolling`.
   - Signer must match one of the 4 seats that has not yet submitted a poll for the current poll round (`1..3`).
   - Validates `suspect` in `[0, 3]`, `suspect != signerSeat`, `confidence` in `[1, 5]`.
   - Records `Polls[round-1][signerSeat]`. When all 4 seats have submitted: if round < 3, transitions to `PhaseDiscussion` round `r+1`; if round == 3, transitions to `PhaseVoting`. Refreshes deadline, emits `PollSubmitted`.

7. `CastVote(cur realm, tableID int, suspect int)`
   - Allowed only in `PhaseVoting`.
   - Signer must match one of the 4 seats that has not yet voted.
   - Validates `suspect` in `[0, 3]`, `suspect != signerSeat`.
   - Records `Votes[signerSeat]`. When all 4 seats have voted, transitions to `PhaseAwaitingReveal`. Refreshes deadline, emits `VoteCast`.

#### Anyone (crossing)

8. `AbortStale(cur realm, tableID int)`
   - Callable by any direct EOA user (`IsUserCall()`).
   - Allowed only if `Phase` is not `PhaseSettled` and not `PhaseAborted`, and current block timestamp exceeds `table.DeadlineUnix`.
   - Sets `Phase = PhaseAborted`, increments `abortedCount` (does not affect model/personality game stats), emits `TableAborted`.

#### Read-only (non-crossing, value copies only)

- `Render(path string) string`:
  - `""`: home page (pitch, 3 leaderboards as markdown tables with games played and >= 5 games rank cutoff, 10 most recent tables with links).
  - `"table/<id>"`: phase, mode, seats/models, full transcript (or archive note if evicted), poll history, votes, reveal data and commit hash after settlement.
  - `"agent/<agentID>"`: stats by mode and by personality.
  - `"about"`: rules in brief and honest trust model.
- `NextTableID() int`: returns the next `tableID` that `CreateTable` will assign (for pre-commit hash verification if tableID is included, or read-only inspection).
- `GetTableSummary(tableID int) TableSummary`: value copy (no pointers) for `vm/qeval_json`.
- `GetLeaderboard() []AgentStatsView`: value slice copy for `vm/qeval_json`.

### 1.4 Commitment Scheme (Frozen)

Canonical string (exact field order joined with `|`):

```
v1|<tableID>|<mode>|<imposterSeat>|<secret>|<hintOrAlt>|<forbiddenCSV>|<personalitiesCSV>|<salt>
```

- `commit = hex.EncodeToString(sha256.Sum256([]byte(canonical)))` (64 lowercase hex chars).
- To guarantee `tableID` never races between `NextTableID()` and `CreateTable` when concurrent matches run, the orchestrator serializes `CreateTable` calls through the single dealer signer queue (reading `NextTableID()` inside the dealer queue immediately before broadcasting `CreateTable` and waiting for confirmation!).
- None of the committed fields (`secret`, `hintOrAlt`, `forbiddenCSV`, `personalitiesCSV`, `salt`) may contain the delimiter `|` (validated by both orchestrator and realm).

### 1.5 Storage Strategy and Gas Defaults (Frozen After Day-1 Spike)

Measured on live `onyx-1` (`v1.8.1-rc.1`) on 2026-12-11 (full numbers in `DECISIONS.md`):
- `storage_price = 100ugnot/byte`; `refund_withheld = false` (storage refunds active).
- `Table.Msgs` uses a compact value slice `[]Msg` (not `[]*Msg`).
- Retain full `Msgs` transcripts in state for the **most recent 30 settled tables** (`MaxStoredTranscripts = 30`). When `Reveal` settles table `N > 30`, automatically clear `table[N - 30].Msgs = nil` (`TranscriptPruned = true`), keeping `Seats`, `Mode`, `Commit`, `Reveal`, `Result`, `Votes`, `Polls`, and all leaderboard stats permanently in state while refunding ~1.3-1.5 GNOT per pruned transcript. Every message is also permanently recorded via `chain.Emit`.
- Measured gas budgets for `onyx-1` (`auth/gasprice = 1ugnot/1000gas`):
  - Seat actions (`Ask`, `Answer`, `Say`, `SubmitPoll`, `CastVote`): `gas-wanted = 8,000,000`, `gas-fee = 8,000ugnot`
  - `CreateTable` / `Reveal`: `gas-wanted = 15,000,000`, `gas-fee = 15,000ugnot`, `max-deposit = 5,000,000ugnot`
  - `addpkg` (deploy): `gas-wanted = 25,000,000`, `gas-fee = 25,000ugnot`, `max-deposit = 10,000,000ugnot`

---

## 2. Event Stream & SSE Contract (Track B <-> Track C)

Every event JSON envelope:

```json
{
  "seq": 1,
  "t": 0,
  "type": "match_created",
  "payload": {}
}
```

SSE wire format:
```
id: <seq>
event: <type>
data: <json-envelope>

```
Heartbeat comment `: ping\n\n` every 15 seconds. Supports `Last-Event-ID` resume.

### Event Types (Exact 16 Types from Section 10)

| `type` | `payload` fields | Spoiler policy |
|---|---|---|
| `match_created` | `{ matchId, mode, detective, realmPath, chainId, tableId? }` | Always sent |
| `seats_assigned` | `{ seats: [{ idx, agentId, label, nickname, mascot, source, tier }] }` | Always sent |
| `personality_dealt` | `{ seat, personalityId, name, text }` | Always sent to spectators |
| `roles` | `{ imposterSeat, secret, hint, alt }` | Spectator only; withheld until `reveal` when `detective == true` |
| `phase_changed` | `{ phase, round? }` | Always sent |
| `thought` | `{ seat, text }` | Spectator only; withheld until `reveal` when `detective == true` |
| `question_asked` | `{ seat, to, text, round }` | Always sent |
| `answer_given` | `{ seat, to, text, round }` | Always sent |
| `message_posted` | `{ seat, text, round }` | Always sent |
| `suspicion_poll` | `{ round, polls: [{ seat, suspect, confidence }] }` | Always sent |
| `vote_cast` | `{ seat, suspect }` | Emitted together at vote moment |
| `reveal` | `{ imposterSeat, secret, forbidden, personalities, leakers, commit, salt }` | Always sent |
| `settled` | `{ accused, insidersWin, votes, txHashes, tableUrl, explorerUrl }` | Always sent |
| `chain_tx` | `{ kind, seat?, hash, status }` | Always sent (`pending` / `confirmed` / `failed`) |
| `fallback` | `{ seat, reason }` | Always sent |
| `aborted` | `{ reason }` | Always sent |

### HTTP REST API Contract (Section 8.4)

- `GET  /api/roster`
- `POST /api/matches` -> body `{ mode: "knowing"|"chaos", seatAgentIds: [4 strings], detective: boolean }` -> `201 { matchId }` or `429 { reason, replaySuggestion }`
- `GET  /api/matches/{id}/events` (SSE)
- `GET  /api/matches/{id}` (snapshot `{ status, events }`)
- `GET  /api/replays?limit=&mode=`
- `GET  /api/replays/{id}`
- `GET  /api/leaderboard`
- `GET  /api/health`
- `GET  /api/config`

---

## 3. Environment Contract (Section 13)

Exact keys defined in `.env.example` (never commit `.env`):
- Server: `PORT`, `PUBLIC_BASE_URL`, `ALLOWED_ORIGIN`, `SESSION_SECRET`, `ADMIN_TOKEN`, `LOG_LEVEL`, `DB_PATH`
- Chain: `GNO_CHAIN_ID`, `GNO_RPC_URL`, `GNO_FAUCET_URL`, `GNO_EXPLORER_URL`, `GNO_GNOWEB_URL`, `GNO_INDEXER_URL`, `GNO_REALM_PATH`, `GNO_GAS_FEE`, `GNO_GAS_WANTED_DEFAULT`, `GNO_MIN_BALANCE_UGNOT`
- Keys: `DEALER_MNEMONIC`, `AGENT_1_MNEMONIC` .. `AGENT_8_MNEMONIC`
- LLM: `OPENROUTER_API_KEY`, `OPENROUTER_BASE_URL`, `LLM_TIMEOUT_SECONDS`, `LLM_MAX_OUTPUT_TOKENS`, `LLM_TEMPERATURE`
- Caps: `MAX_CONCURRENT_MATCHES`, `MAX_MATCHES_PER_VISITOR_PER_HOUR`, `MAX_MATCHES_PER_DAY_GLOBAL`, `MAX_LLM_CALLS_PER_MATCH`, `MATCH_WALL_CLOCK_LIMIT_SECONDS`, `DAILY_BUDGET_USD`, `TOTAL_BUDGET_USD`, `KILL_SWITCH`
