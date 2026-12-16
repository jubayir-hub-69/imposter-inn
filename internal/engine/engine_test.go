package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"imposter-inn/internal/chain"
	"imposter-inn/internal/content"
	"imposter-inn/internal/store"
)

type mockChain struct {
	mu      sync.Mutex
	nextID  int
	commits map[int]string
	calls   int
}

func newMockChain() *mockChain {
	return &mockChain{nextID: 1, commits: make(map[int]string)}
}

func (m *mockChain) AddressForRole(role string) (string, error) {
	return "g1mockaddress000000000000000000000" + role, nil
}
func (m *mockChain) RealmPath() string             { return "gno.land/r/g1mock/imposterinn" }
func (m *mockChain) ChainID() string               { return "onyx-1" }
func (m *mockChain) TableURL(tableID int) string   { return fmt.Sprintf("https://onyx.testnets.gno.land/r/g1mock/imposterinn:table/%d", tableID) }
func (m *mockChain) TxExplorerURL(h string) string { return "https://gnoscan.io/transactions/details?txhash=" + h }

func (m *mockChain) nextTx(kind string) chain.TxResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return chain.TxResult{Hash: fmt.Sprintf("tx-%s-%d", kind, m.calls), Height: int64(100 + m.calls)}
}

func (m *mockChain) CreateTableWithCommit(_ context.Context, _ int, _, _, _, _ [4]string, buildCommit func(int) string) (int, string, chain.TxResult, error) {
	m.mu.Lock()
	id := m.nextID
	m.nextID++
	commit := buildCommit(id)
	m.commits[id] = commit
	m.mu.Unlock()
	return id, commit, m.nextTx("create"), nil
}

func (m *mockChain) Ask(_ context.Context, _ string, _, _ int, _ string) (chain.TxResult, error) {
	return m.nextTx("ask"), nil
}
func (m *mockChain) Answer(_ context.Context, _ string, _ int, _ string) (chain.TxResult, error) {
	return m.nextTx("answer"), nil
}
func (m *mockChain) Say(_ context.Context, _ string, _ int, _ string) (chain.TxResult, error) {
	return m.nextTx("say"), nil
}
func (m *mockChain) SubmitPoll(_ context.Context, _ string, _, _, _ int) (chain.TxResult, error) {
	return m.nextTx("poll"), nil
}
func (m *mockChain) CastVote(_ context.Context, _ string, _, _ int) (chain.TxResult, error) {
	return m.nextTx("vote"), nil
}
func (m *mockChain) Reveal(_ context.Context, tableID, imposterSeat int, secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt string) (chain.TxResult, error) {
	m.mu.Lock()
	want := m.commits[tableID]
	m.mu.Unlock()
	// Verify knowing mode commit matches (mode=0) or chaos (mode=1)
	c0 := ComputeCommitment(tableID, 0, imposterSeat, secret, hintOrAlt, forbiddenCSV, personalitiesCSV, salt)
	c1 := ComputeCommitment(tableID, 1, imposterSeat, secret, hintOrAlt, forbiddenCSV, personalitiesCSV, salt)
	if want != c0 && want != c1 {
		return chain.TxResult{}, fmt.Errorf("commitment mismatch in mock chain")
	}
	return m.nextTx("reveal"), nil
}
func (m *mockChain) AbortStale(_ context.Context, _ int) (chain.TxResult, error) {
	return m.nextTx("abort"), nil
}

type stubAgentProvider struct {
	targetImposter int
	causeLeakSeat  int
}

func newStubAgentProvider() *stubAgentProvider {
	return &stubAgentProvider{
		targetImposter: -1,
		causeLeakSeat:  -1,
	}
}

func (s *stubAgentProvider) Ask(_ context.Context, view SeatView, _ string) (AskMove, error) {
	target := (view.SeatIdx + view.Round) % 4
	if target == view.SeatIdx {
		target = (view.SeatIdx + 1) % 4
	}
	questions := []string{
		"Would you expect to encounter this indoors or outdoors most often?",
		"Does it remind you of a specific season, climate, or region?",
		"How long does a typical person interact with it at one time?",
		"Is it something you associate more with tradition or modern travel?",
		"If you had to describe its shape or texture in two words, what would you pick?",
	}
	q := questions[(view.Round-1+view.SeatIdx)%len(questions)]
	thought := fmt.Sprintf("Testing %s in round %d.", view.Seats[target].Nickname, view.Round)
	if view.IsImposter {
		thought = fmt.Sprintf("Bluffing carefully with hint (%s).", view.ImposterHint)
	}
	if s.causeLeakSeat == view.SeatIdx && view.Round == 2 && !view.IsImposter {
		q = fmt.Sprintf("Wait, are we talking about %s right now? Oops!", view.SecretOrAlt)
	}
	return AskMove{Thought: thought, Target: target, Text: q}, nil
}

func (s *stubAgentProvider) Answer(_ context.Context, view SeatView, _ string) (TextMove, error) {
	answers := []string{
		"Definitely something recognizable right away if you have seen it before.",
		"More tied to a classic experience than an everyday office routine.",
		"You notice the details up close, especially the silhouette and atmosphere.",
		"People travel or plan around it, though it feels familiar once you know.",
		"Hard to miss, yet tricky to describe without giving away the obvious name.",
	}
	a := answers[(view.Round+view.SeatIdx)%len(answers)]
	return TextMove{Thought: "Giving a careful clue.", Text: a}, nil
}

func (s *stubAgentProvider) Discuss(_ context.Context, view SeatView, _ string) (TextMove, error) {
	suspect := (view.SeatIdx + 2) % 4
	if s.targetImposter >= 0 && s.targetImposter != view.SeatIdx {
		suspect = s.targetImposter
	}
	text := fmt.Sprintf("Round %d read: %s sounded vague back there.", view.Round, view.Seats[suspect].Nickname)
	return TextMove{Thought: "Comparing notes.", Text: text}, nil
}

func (s *stubAgentProvider) Poll(_ context.Context, view SeatView, _ string) (PollMove, error) {
	suspect := (view.SeatIdx + 1) % 4
	if s.targetImposter >= 0 && s.targetImposter != view.SeatIdx {
		suspect = s.targetImposter
	}
	conf := 2 + view.Round
	if conf > 5 {
		conf = 5
	}
	return PollMove{Thought: "Tracking suspicion.", Suspect: suspect, Confidence: conf}, nil
}

func (s *stubAgentProvider) Vote(_ context.Context, view SeatView, _ string) (VoteMove, error) {
	suspect := (view.SeatIdx + 1) % 4
	if s.targetImposter >= 0 && s.targetImposter != view.SeatIdx {
		suspect = s.targetImposter
	}
	return VoteMove{Thought: "Locking final vote.", Suspect: suspect}, nil
}

func TestEngineRunMatchKnowingAndStoreReplay(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	mc := newMockChain()
	prov := newStubAgentProvider()
	prov.targetImposter = 2
	prov.causeLeakSeat = 1

	eng := New(bundle, mc, st, prov, 110, 2*time.Minute, nil)
	outcome, err := eng.RunMatch(context.Background(), MatchRequest{
		Mode:             ModeKnowing,
		SeatAgentIDs:     [4]string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
		ForcedScenarioID: "landmark_eiffel_tower",
		ForcedImposter:   2,
	}, nil)
	if err != nil {
		t.Fatalf("RunMatch failed: %v", err)
	}
	if outcome.TableID != 1 || !outcome.InsidersWin || outcome.Accused != 2 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	if len(outcome.Leakers) != 1 || outcome.Leakers[0] != 1 {
		t.Fatalf("expected seat 1 leaker, got %v", outcome.Leakers)
	}

	// Verify replay persisted in SQLite
	saved, err := st.GetMatch(context.Background(), outcome.MatchID)
	if err != nil || saved.Status != "settled" || saved.Winner != "insiders" {
		t.Fatalf("unexpected saved match: %+v, err=%v", saved, err)
	}
	evs, err := st.GetEvents(context.Background(), outcome.MatchID, 0)
	if err != nil || len(evs) != len(outcome.Events) {
		t.Fatalf("saved event count mismatch: %d vs %d (err=%v)", len(evs), len(outcome.Events), err)
	}
}

func TestEngineMixedHouseAndBYOKNoKeyLeakAndRandom8Personalities(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	if len(bundle.Personalities) != 8 {
		t.Fatalf("expected 8 personalities in pool, got %d", len(bundle.Personalities))
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	mc := newMockChain()
	prov := newStubAgentProvider()
	eng := New(bundle, mc, st, prov, 110, 2*time.Minute, nil)

	const secretBYOKKey = "byok-ephemeral-secret-never-emit-987654"
	outcome, err := eng.RunMatch(context.Background(), MatchRequest{
		Mode:          ModeChaos,
		HouseProvider: "groq",
		HasSeatSpecs:  true,
		Seats: [4]SeatConfig{
			{Source: "house", AgentID: bundle.Roster[0].ID},
			{Source: "house", AgentID: bundle.Roster[1].ID},
			{Source: "byok", Provider: "claude", ModelID: "claude-sonnet-5-5", ModelLabel: "Claude Sonnet 5.5", APIKey: secretBYOKKey},
			{Source: "byok", Provider: "grok", ModelID: "grok-4.3", APIKey: secretBYOKKey},
		},
		ForcedImposter: 2,
	}, nil)
	if err != nil {
		t.Fatalf("mixed House+BYOK RunMatch failed: %v", err)
	}

	// Verify NO event payload ever leaks the BYOK key and BYOK label includes "(BYOK)"
	sawBYOKLabel := false
	for _, ev := range outcome.Events {
		s := string(ev.Payload)
		if containsSubstr(s, secretBYOKKey) {
			t.Fatalf("event %s leaked BYOK API key!", ev.Type)
		}
		if ev.Type == "seats_assigned" && containsSubstr(s, "Claude Sonnet 5.5 (BYOK)") && containsSubstr(s, "Grok 4.3 (BYOK)") {
			sawBYOKLabel = true
		}
	}
	if !sawBYOKLabel {
		t.Fatalf("expected seats_assigned to include formatted BYOK labels")
	}

	// Verify consecutive personality deals avoid repeating the exact same 4-personality set
	p1 := eng.dealPersonalities()
	p2 := eng.dealPersonalities()
	same := 0
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			if p1[i].ID == p2[j].ID {
				same++
			}
		}
	}
	if same == 4 {
		t.Fatalf("consecutive deals repeated identical 4-personality combination")
	}
}

type failingChain struct {
	*mockChain
	failCreateErr error
	failAskErr    error
}

func (f *failingChain) CreateTableWithCommit(
	ctx context.Context,
	mode int,
	seatAddrs, agentIDs, modelLabels, sources [4]string,
	buildCommit func(int) string,
) (int, string, chain.TxResult, error) {
	chain.EmitStatus(ctx, chain.StatusEvent{
		Kind:        "CreateTable",
		State:       chain.StatusRetrying,
		Attempt:     2,
		MaxAttempts: 4,
		Message:     "Chain is slow, retrying CreateTable (attempt 2/4)...",
	})
	if f.failCreateErr != nil {
		chain.EmitStatus(ctx, chain.StatusEvent{
			Kind:        "CreateTable",
			State:       chain.StatusFailed,
			Attempt:     4,
			MaxAttempts: 4,
			Message:     "CreateTable could not be confirmed on onyx-1.",
		})
		return 0, "", chain.TxResult{}, f.failCreateErr
	}
	chain.EmitStatus(ctx, chain.StatusEvent{
		Kind:    "CreateTable",
		State:   chain.StatusConfirmed,
		Message: "CreateTable confirmed on onyx-1.",
	})
	return f.mockChain.CreateTableWithCommit(ctx, mode, seatAddrs, agentIDs, modelLabels, sources, buildCommit)
}

func (f *failingChain) Ask(ctx context.Context, role string, tableID, to int, text string) (chain.TxResult, error) {
	if f.failAskErr != nil {
		chain.EmitStatus(ctx, chain.StatusEvent{
			Kind:        "Ask",
			State:       chain.StatusChecking,
			Attempt:     1,
			MaxAttempts: 4,
			Message:     "Checking if Ask landed on onyx-1...",
		})
		return chain.TxResult{}, f.failAskErr
	}
	return f.mockChain.Ask(ctx, role, tableID, to, text)
}

func TestEngineChainStatusAndFriendlyAbortNoRawLeak(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	rawSecretDetail := "Post https://rpc.onyx.testnets.gno.land:443: dial tcp 3.218.61.37:443: context deadline exceeded"
	fc := &failingChain{
		mockChain:     newMockChain(),
		failCreateErr: errors.New(rawSecretDetail),
	}
	eng := New(bundle, fc, st, newStubAgentProvider(), 110, 2*time.Minute, nil)

	var streamed []Event
	_, err = eng.RunMatch(context.Background(), MatchRequest{
		MatchID:        "abort-create-match-01",
		Mode:           ModeKnowing,
		SeatAgentIDs:   [4]string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
		Featured:       true, // Must be cleared to false on abort!
		ForcedImposter: 1,
	}, func(ev Event) {
		streamed = append(streamed, ev)
	})
	if err == nil {
		t.Fatalf("expected error on CreateTable failure")
	}

	var sawChainStatus bool
	var abortedReason string
	for _, ev := range streamed {
		if ev.Type == "chain_status" {
			sawChainStatus = true
		}
		if ev.Type == "aborted" {
			var p struct {
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			abortedReason = p.Reason
		}
		// No SSE event may ever leak raw RPC URLs, IPs, or Go deadline errors.
		s := string(ev.Payload)
		for _, bad := range []string{"https://", "rpc.onyx", "3.218.61.37", "context deadline exceeded", "dial tcp"} {
			if strings.Contains(strings.ToLower(s), strings.ToLower(bad)) {
				t.Fatalf("SSE event %s leaked raw error detail %q: %s", ev.Type, bad, s)
			}
		}
	}
	if !sawChainStatus {
		t.Fatalf("expected live chain_status events to be emitted")
	}
	if abortedReason == "" {
		t.Fatalf("expected friendly aborted reason in SSE stream")
	}

	// Verify SQLite archive: status="aborted", featured=false, friendly abort_reason stored, events archived.
	rec, err := st.GetMatch(context.Background(), "abort-create-match-01")
	if err != nil {
		t.Fatalf("GetMatch aborted: %v", err)
	}
	if rec.Status != "aborted" || rec.Featured || rec.AbortReason != abortedReason {
		t.Fatalf("unexpected archived aborted match: %+v", rec)
	}
	for _, bad := range []string{"https://", "rpc.onyx", "deadline exceeded"} {
		if strings.Contains(strings.ToLower(rec.AbortReason), bad) {
			t.Fatalf("stored abort_reason leaked raw error detail %q: %q", bad, rec.AbortReason)
		}
	}
	evs, err := st.GetEvents(context.Background(), "abort-create-match-01", 0)
	if err != nil || len(evs) < 2 {
		t.Fatalf("expected archived events for aborted match, got %d (err=%v)", len(evs), err)
	}

	// Second check: mid-match failure during Ask also archives partial transcript cleanly without raw error leak.
	fcMid := &failingChain{
		mockChain:  newMockChain(),
		failAskErr: errors.New("agent1.Ask broadcast error: Post https://rpc.onyx.testnets.gno.land:443: EOF"),
	}
	engMid := New(bundle, fcMid, st, newStubAgentProvider(), 110, 2*time.Minute, nil)
	_, err = engMid.RunMatch(context.Background(), MatchRequest{
		MatchID:        "abort-mid-match-02",
		Mode:           ModeChaos,
		SeatAgentIDs:   [4]string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
		ForcedImposter: 0,
	}, nil)
	if err == nil {
		t.Fatalf("expected error on Ask failure")
	}
	recMid, err := st.GetMatch(context.Background(), "abort-mid-match-02")
	if err != nil || recMid.Status != "aborted" || recMid.Featured || recMid.TableID != 1 {
		t.Fatalf("unexpected mid-match abort record: %+v (err=%v)", recMid, err)
	}
	if strings.Contains(recMid.AbortReason, "https://") || strings.Contains(recMid.AbortReason, "EOF") {
		t.Fatalf("mid-match abort reason leaked raw error: %q", recMid.AbortReason)
	}
}

type failFirstAttemptProvider struct {
	inner *stubAgentProvider
}

func (p *failFirstAttemptProvider) Ask(ctx context.Context, v SeatView, hint string) (AskMove, error) {
	if hint == "" {
		return AskMove{}, errors.New("simulated first-attempt parse error")
	}
	return p.inner.Ask(ctx, v, hint)
}
func (p *failFirstAttemptProvider) Answer(ctx context.Context, v SeatView, hint string) (TextMove, error) {
	if hint == "" {
		return TextMove{}, errors.New("simulated first-attempt parse error")
	}
	return p.inner.Answer(ctx, v, hint)
}
func (p *failFirstAttemptProvider) Discuss(ctx context.Context, v SeatView, hint string) (TextMove, error) {
	if hint == "" {
		return TextMove{}, errors.New("simulated first-attempt parse error")
	}
	return p.inner.Discuss(ctx, v, hint)
}
func (p *failFirstAttemptProvider) Poll(ctx context.Context, v SeatView, hint string) (PollMove, error) {
	if hint == "" {
		return PollMove{}, errors.New("simulated first-attempt parse error")
	}
	return p.inner.Poll(ctx, v, hint)
}
func (p *failFirstAttemptProvider) Vote(ctx context.Context, v SeatView, hint string) (VoteMove, error) {
	if hint == "" {
		return VoteMove{}, errors.New("simulated first-attempt parse error")
	}
	return p.inner.Vote(ctx, v, hint)
}

func TestEngineEnforcesMinLLMCallFloorWhenLegacyCapPassed(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	// Pass legacy cap of 110; engine.New must lift it to >= 150 so worst-case 136 calls (68 turns x 2)
	// settle cleanly instead of self-aborting before Voting.
	eng := New(bundle, newMockChain(), st, &failFirstAttemptProvider{inner: newStubAgentProvider()}, 110, 2*time.Minute, nil)
	if eng.maxLLMCalls < 150 {
		t.Fatalf("expected min LLM call floor >= 150, got %d", eng.maxLLMCalls)
	}
	outcome, err := eng.RunMatch(context.Background(), MatchRequest{
		Mode:           ModeKnowing,
		SeatAgentIDs:   [4]string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
		ForcedImposter: 2,
	}, nil)
	if err != nil {
		t.Fatalf("expected 136-call worst-case match to settle cleanly under floor, got err: %v", err)
	}
	if outcome.TxCount != 70 {
		t.Fatalf("expected 70 on-chain txs for settled match, got %d", outcome.TxCount)
	}
}

func TestFriendlyAbortReasonInsufficientCoinsIsNotNetworkBusy(t *testing.T) {
	raw := errors.New("dealer.CreateTable deliver failed: storage deposit processing encountered one or more errors: lockStorageDeposit failed for realm gno.land/r/g17y/imposterinn: unable to transfer deposit, insufficient coins error")
	msg := FriendlyAbortReason("CreateTable", "onyx-1", raw)
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "network was busy") || strings.Contains(lower, "gno.land/r/") || strings.Contains(lower, "lockstoragedeposit") {
		t.Fatalf("unexpected/misleading friendly abort reason: %q", msg)
	}
	if !strings.Contains(lower, "wallet") || !strings.Contains(lower, "deposit") {
		t.Fatalf("expected wallet/deposit explanation in friendly abort reason, got %q", msg)
	}
	revMsg := FriendlyAbortReason("Reveal", "gnoland-1", raw)
	if strings.Contains(strings.ToLower(revMsg), "could not open the table") || !strings.Contains(revMsg, "Reveal") {
		t.Fatalf("expected step-specific Reveal wallet message, got %q", revMsg)
	}
}

func TestEngineWallClockFloorAndDeadlineAbortReason(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	// 1. Legacy 720s wall-clock cap must be lifted to >= 1200s floor.
	eng := New(bundle, newMockChain(), st, newStubAgentProvider(), 110, 720*time.Second, nil)
	if eng.wallClockCap < 1200*time.Second {
		t.Fatalf("expected wallClockCap floor >= 1200s, got %s", eng.wallClockCap)
	}

	// 2. Expiring match deadline during a mid-match chain call must classify as time-limit abort,
	// NOT "Lost connection to onyx-1".
	shortCtx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()

	fc := &failingChain{
		mockChain: newMockChain(),
	}
	fc.failAskErr = context.DeadlineExceeded
	// Use a dedicated deadline-waiting chain wrapper on Ask so CreateMatch & CreateTable succeed first.
	dc := &deadlineWaitAskChain{mockChain: newMockChain()}
	_ = fc
	eng2 := New(bundle, dc, st, newStubAgentProvider(), 160, 1200*time.Second, nil)
	var abortedReason string
	_, err = eng2.RunMatch(shortCtx, MatchRequest{
		MatchID:        "wall-clock-abort-test-01",
		Mode:           ModeChaos,
		SeatAgentIDs:   [4]string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
		ForcedImposter: 0,
	}, func(ev Event) {
		if ev.Type == "aborted" {
			var p struct {
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			abortedReason = p.Reason
		}
	})
	if err == nil {
		t.Fatalf("expected error on expired match deadline")
	}
	want := "This match ran past its time limit and was closed. Partial transcript archived."
	if abortedReason != want {
		t.Fatalf("unexpected deadline abort reason:\n got: %q\nwant: %q", abortedReason, want)
	}
}

type deadlineWaitAskChain struct {
	*mockChain
}

func (d *deadlineWaitAskChain) Ask(ctx context.Context, _ string, _, _ int, _ string) (chain.TxResult, error) {
	<-ctx.Done()
	return chain.TxResult{}, ctx.Err()
}

type creditFailingProvider struct {
	*stubAgentProvider
	checkCalls int
	failSeat   int
}

func (p *creditFailingProvider) Ask(ctx context.Context, v SeatView, retryHint string) (AskMove, error) {
	if v.SeatIdx == p.failSeat && v.Round >= 2 {
		return AskMove{}, errors.New("llm HTTP 402 (openai/gpt-4o-mini): insufficient_quota")
	}
	return p.stubAgentProvider.Ask(ctx, v, retryHint)
}

func (p *creditFailingProvider) CheckSeats(_ context.Context, seats [4]SeatAssignment, _ bool) [4]SeatAvailability {
	p.checkCalls++
	var out [4]SeatAvailability
	for i := 0; i < 4; i++ {
		out[i] = SeatAvailability{
			SeatIdx:   i,
			AgentID:   seats[i].AgentID,
			Label:     seats[i].Label,
			Provider:  seats[i].Provider,
			ModelID:   seats[i].ModelSlug,
			Source:    seats[i].Source,
			Status:    AgentStatusAvailable,
			Available: true,
		}
	}
	return out
}

func (p *creditFailingProvider) ClassifyError(err error) (string, string) {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "402") {
		return AgentStatusOutOfCredit, "Out of credits on provider."
	}
	return AgentStatusUnavailable, "Unavailable."
}

func TestEnginePreRoundChecksAndMidMatchCreditAlert(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mc := newMockChain()
	prov := &creditFailingProvider{
		stubAgentProvider: newStubAgentProvider(),
		failSeat:          2,
	}
	eng := New(bundle, mc, st, prov, 160, 2*time.Minute, nil)

	var streamed []Event
	outcome, err := eng.RunMatch(context.Background(), MatchRequest{
		MatchID:        "preround-credit-test-01",
		Mode:           ModeKnowing,
		SeatAgentIDs:   [4]string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
		ForcedImposter: 1,
	}, func(ev Event) {
		streamed = append(streamed, ev)
	})
	if err != nil {
		t.Fatalf("RunMatch failed: %v", err)
	}
	if outcome == nil {
		t.Fatalf("expected settled outcome")
	}

	// Pre-round check runs before 5 question rounds + 3 discussion rounds + 1 voting = 9 calls.
	if prov.checkCalls != 9 {
		t.Fatalf("expected 9 pre-round availability checks, got %d", prov.checkCalls)
	}

	sawOutOfCreditStatus := false
	sawOutOfCreditFallback := false
	for _, ev := range streamed {
		if ev.Type == "agent_status" {
			var p struct {
				AllAvailable bool               `json:"allAvailable"`
				Seats        []SeatAvailability `json:"seats"`
			}
			_ = json.Unmarshal(ev.Payload, &p)
			if !p.AllAvailable && len(p.Seats) == 4 && p.Seats[2].Status == AgentStatusOutOfCredit {
				sawOutOfCreditStatus = true
			}
		}
		if ev.Type == "fallback" {
			var fb struct {
				Seat   int    `json:"seat"`
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(ev.Payload, &fb)
			if fb.Seat == 2 && strings.HasPrefix(fb.Reason, "out_of_credit") {
				sawOutOfCreditFallback = true
			}
		}
	}
	if !sawOutOfCreditStatus {
		t.Fatalf("expected agent_status SSE event flagging seat 2 as out_of_credit")
	}
	if !sawOutOfCreditFallback {
		t.Fatalf("expected fallback SSE event with out_of_credit reason for seat 2")
	}
}

func containsSubstr(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && func() bool {
		for i := 0; i <= len(haystack)-len(needle); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	}()
}
