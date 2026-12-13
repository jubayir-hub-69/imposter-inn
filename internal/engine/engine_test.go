package engine

import (
	"context"
	"fmt"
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
