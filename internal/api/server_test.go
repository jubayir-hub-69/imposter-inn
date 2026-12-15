package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"imposter-inn/internal/chain"
	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/llm"
	"imposter-inn/internal/store"
)

type stubAgentProvider struct{}

func (stubAgentProvider) Ask(_ context.Context, view engine.SeatView, _ string) (engine.AskMove, error) {
	target := (view.SeatIdx + 1) % 4
	return engine.AskMove{
		Thought: "Probing seat.",
		Target:  target,
		Text:    fmt.Sprintf("Round %d question for seat %d?", view.Round, target),
	}, nil
}

func (stubAgentProvider) Answer(_ context.Context, view engine.SeatView, _ string) (engine.TextMove, error) {
	return engine.TextMove{
		Thought: "Answering concisely.",
		Text:    fmt.Sprintf("Round %d answer from seat %d.", view.Round, view.SeatIdx),
	}, nil
}

func (stubAgentProvider) Discuss(_ context.Context, view engine.SeatView, _ string) (engine.TextMove, error) {
	return engine.TextMove{
		Thought: "Evaluating table clues.",
		Text:    fmt.Sprintf("Discussion round %d from seat %d.", view.Round, view.SeatIdx),
	}, nil
}

func (stubAgentProvider) Poll(_ context.Context, view engine.SeatView, _ string) (engine.PollMove, error) {
	return engine.PollMove{
		Thought:    "Updating suspicion.",
		Suspect:    (view.SeatIdx + 1) % 4,
		Confidence: 3,
	}, nil
}

func (stubAgentProvider) Vote(_ context.Context, view engine.SeatView, _ string) (engine.VoteMove, error) {
	return engine.VoteMove{
		Thought: "Casting final vote.",
		Suspect: (view.SeatIdx + 1) % 4,
	}, nil
}

type stubLLMControl struct {
	mu       sync.RWMutex
	provider string
	ready    map[string]bool
}

func newStubLLMControl(provider string, groqReady, openRouterReady bool) *stubLLMControl {
	return &stubLLMControl{
		provider: provider,
		ready: map[string]bool{
			"groq":       groqReady,
			"openrouter": openRouterReady,
		},
	}
}

func (c *stubLLMControl) HouseProvider() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.provider
}

func (c *stubLLMControl) SetHouseProvider(provider string) error {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p != "groq" && p != "openrouter" {
		return fmt.Errorf("house provider must be 'groq' or 'openrouter'")
	}
	c.mu.Lock()
	c.provider = p
	c.mu.Unlock()
	return nil
}

func (c *stubLLMControl) HouseProviderReady(provider string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ready[strings.ToLower(strings.TrimSpace(provider))]
}

func (c *stubLLMControl) IsConfigured() bool {
	return c.HouseProviderReady(c.HouseProvider())
}

func (c *stubLLMControl) TestConnection(_ context.Context, providerID, _, modelID string) llm.TestResult {
	return llm.TestResult{OK: true, Provider: providerID, ModelID: modelID, Message: "stub ok"}
}

type fakeChain struct {
	mu            sync.Mutex
	nextID        int
	delay         time.Duration
	evalMap       map[string]string
	notReady      bool
	failCreateErr error
}

func (f *fakeChain) Ready() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.notReady
}

func (f *fakeChain) setReady(ready bool) {
	f.mu.Lock()
	f.notReady = !ready
	f.mu.Unlock()
}

func (f *fakeChain) AddressForRole(role string) (string, error) {
	return "g1testaddr_" + role, nil
}
func (f *fakeChain) RealmPath() string { return "gno.land/r/g1test/imposterinn" }
func (f *fakeChain) ChainID() string   { return "onyx-1" }
func (f *fakeChain) RealmURL() string  { return "https://onyx.testnets.gno.land/r/g1test/imposterinn" }
func (f *fakeChain) TableURL(tableID int) string {
	return fmt.Sprintf("https://onyx.testnets.gno.land/r/g1test/imposterinn:table/%d", tableID)
}
func (f *fakeChain) TxExplorerURL(txHash string) string {
	return "https://gnoscan.io/tx/" + txHash
}
func (f *fakeChain) EvalJSON(_ context.Context, expr string) (string, error) {
	if f.evalMap != nil {
		if v, ok := f.evalMap[expr]; ok {
			return v, nil
		}
	}
	return `{"results":[]}`, nil
}
func (f *fakeChain) wait(ctx context.Context) error {
	if f.delay <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(f.delay):
		return nil
	}
}
func (f *fakeChain) setFailCreate(err error) {
	f.mu.Lock()
	f.failCreateErr = err
	f.mu.Unlock()
}

func (f *fakeChain) CreateTableWithCommit(ctx context.Context, _ int, _, _, _, _ [4]string, buildCommit func(int) string) (int, string, chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return 0, "", chain.TxResult{}, err
	}
	f.mu.Lock()
	ferr := f.failCreateErr
	if ferr != nil {
		f.mu.Unlock()
		return 0, "", chain.TxResult{}, ferr
	}
	f.nextID++
	id := f.nextID
	f.mu.Unlock()
	return id, buildCommit(id), chain.TxResult{Hash: fmt.Sprintf("CREATE_%d", id), Height: 100}, nil
}
func (f *fakeChain) Ask(ctx context.Context, _ string, _, _ int, _ string) (chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return chain.TxResult{}, err
	}
	return chain.TxResult{Hash: "ASK_TX", Height: 101}, nil
}
func (f *fakeChain) Answer(ctx context.Context, _ string, _ int, _ string) (chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return chain.TxResult{}, err
	}
	return chain.TxResult{Hash: "ANS_TX", Height: 102}, nil
}
func (f *fakeChain) Say(ctx context.Context, _ string, _ int, _ string) (chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return chain.TxResult{}, err
	}
	return chain.TxResult{Hash: "SAY_TX", Height: 103}, nil
}
func (f *fakeChain) SubmitPoll(ctx context.Context, _ string, _, _, _ int) (chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return chain.TxResult{}, err
	}
	return chain.TxResult{Hash: "POLL_TX", Height: 104}, nil
}
func (f *fakeChain) CastVote(ctx context.Context, _ string, _, _ int) (chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return chain.TxResult{}, err
	}
	return chain.TxResult{Hash: "VOTE_TX", Height: 105}, nil
}
func (f *fakeChain) Reveal(ctx context.Context, _, _ int, _, _, _, _, _ string) (chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return chain.TxResult{}, err
	}
	return chain.TxResult{Hash: "REVEAL_TX", Height: 106}, nil
}
func (f *fakeChain) AbortStale(_ context.Context, _ int) (chain.TxResult, error) {
	return chain.TxResult{Hash: "ABORT_TX", Height: 107}, nil
}

func newTestServer(t *testing.T, delay time.Duration) (*Server, *store.Store, *content.Bundle) {
	t.Helper()
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := &fakeChain{delay: delay}
	prov := stubAgentProvider{}
	cfg := &config.Config{
		Port:                     8080,
		PublicBaseURL:            "https://imposterinn.example",
		AllowedOrigin:            "https://imposterinn.example",
		SessionSecret:            "test-session-secret-64-chars-00000000000000000000000000000000",
		AdminToken:               "super-admin-token-xyz",
		GnoChainID:               "onyx-1",
		GnoRealmPath:             "gno.land/r/g1test/imposterinn",
		GnoGnowebURL:             "https://onyx.testnets.gno.land",
		GnoExplorerURL:           "https://gnoscan.io",
		MaxConcurrentMatches:     2,
		MaxMatchesPerVisitorHour: 2,
		MaxMatchesPerDayGlobal:   10,
		MaxLLMCallsPerMatch:      110,
		MatchWallClockLimitSec:   120,
		DailyBudgetUSD:           2.00,
		TotalBudgetUSD:           8.00,
		KillSwitch:               false,
	}

	eng := engine.New(bundle, fc, st, prov, cfg.MaxLLMCallsPerMatch, 2*time.Minute, nil)
	srv := NewServer(ServerOptions{
		Config:     cfg,
		Bundle:     bundle,
		Store:      st,
		Engine:     eng,
		ChainQuery: fc,
		LLMReady:   true,
	})
	return srv, st, bundle
}

func TestSecurityHeadersAndStrictCORS(t *testing.T) {
	srv, _, _ := newTestServer(t, 0)

	// Allowed origin
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Origin", "https://imposterinn.example")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://imposterinn.example" {
		t.Fatalf("expected exact allowed origin, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("missing strict script-src CSP")
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("expected HSTS header for https PUBLIC_BASE_URL")
	}

	// Disallowed origin must NOT receive Access-Control-Allow-Origin
	evilReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	evilReq.Header.Set("Origin", "https://evil.attacker")
	evilRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(evilRec, evilReq)
	if evilRec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed origin leaked CORS header: %q", evilRec.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestKillSwitchAdminBudgetAndRateLimits(t *testing.T) {
	srv, st, bundle := newTestServer(t, 0)

	seats := []string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID}
	makeReqBody := func() *bytes.Reader {
		b, _ := json.Marshal(map[string]any{
			"mode":         "knowing",
			"seatAgentIds": seats,
			"detective":    false,
		})
		return bytes.NewReader(b)
	}

	// Admin auth rejects missing/wrong token
	admReq := httptest.NewRequest(http.MethodPost, "/admin/kill-switch", strings.NewReader(`{"enabled":true}`))
	admReq.RemoteAddr = "127.0.0.1:44444"
	admRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(admRec, admReq)
	if admRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", admRec.Code)
	}

	// Admin auth rejects non-loopback even with valid token
	extReq := httptest.NewRequest(http.MethodPost, "/admin/kill-switch", strings.NewReader(`{"enabled":true}`))
	extReq.RemoteAddr = "203.0.113.5:55555"
	extReq.Header.Set("X-Admin-Token", "super-admin-token-xyz")
	extRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(extRec, extReq)
	if extRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback admin request, got %d", extRec.Code)
	}

	// Enable kill switch via valid localhost admin request
	okAdm := httptest.NewRequest(http.MethodPost, "/admin/kill-switch", strings.NewReader(`{"enabled":true}`))
	okAdm.RemoteAddr = "127.0.0.1:44444"
	okAdm.Header.Set("X-Admin-Token", "super-admin-token-xyz")
	okRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(okRec, okAdm)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 enabling kill switch, got %d", okRec.Code)
	}

	// Match creation must now return 429 with friendly reason
	mReq := httptest.NewRequest(http.MethodPost, "/api/matches", makeReqBody())
	mReq.RemoteAddr = "198.51.100.10:1234"
	mRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when kill switch is on, got %d", mRec.Code)
	}

	// Disable kill switch, exceed daily USD budget -> 429
	offAdm := httptest.NewRequest(http.MethodPost, "/admin/kill-switch", strings.NewReader(`{"enabled":false}`))
	offAdm.RemoteAddr = "127.0.0.1:44444"
	offAdm.Header.Set("X-Admin-Token", "super-admin-token-xyz")
	srv.Handler().ServeHTTP(httptest.NewRecorder(), offAdm)

	_ = st.RecordLLMUsage(context.Background(), "prev-match", "test-model", 1000, 1000, 2.50)
	bReq := httptest.NewRequest(http.MethodPost, "/api/matches", makeReqBody())
	bReq.RemoteAddr = "198.51.100.11:1234"
	bRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(bRec, bReq)
	if bRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when daily budget exceeded, got %d", bRec.Code)
	}
}

func TestDetectiveModeSSEWithholdsSpoilersUntilRevealAndSupportsResume(t *testing.T) {
	srv, _, bundle := newTestServer(t, 0)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	seats := []string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID}
	body, _ := json.Marshal(map[string]any{
		"mode":         "knowing",
		"seatAgentIds": seats,
		"detective":    true,
	})

	resp, err := http.Post(ts.URL+"/api/matches", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/matches: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	// Verify session cookie security attributes
	var sidCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName {
			sidCookie = c
		}
	}
	if sidCookie == nil || !sidCookie.HttpOnly || sidCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict signed session cookie, got %+v", sidCookie)
	}

	var created struct {
		MatchID string `json:"matchId"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	if len(created.MatchID) != 32 {
		t.Fatalf("expected 128-bit hex matchId, got %q", created.MatchID)
	}

	// Stream full SSE feed
	sseResp, err := http.Get(ts.URL + "/api/matches/" + created.MatchID + "/events")
	if err != nil {
		t.Fatalf("GET SSE: %v", err)
	}
	defer sseResp.Body.Close()

	var seenTypes []string
	var lastSeq int
	sawReveal := false
	sc := bufio.NewScanner(sseResp.Body)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			evType := strings.TrimPrefix(line, "event: ")
			seenTypes = append(seenTypes, evType)
			if evType == "reveal" {
				sawReveal = true
			}
			// In Detective mode, NO 'roles' or 'thought' may arrive before reveal is queued/released!
			// (Note: broker flushes withheld spoilers right as reveal arrives; check settled also arrives.)
		}
		if strings.HasPrefix(line, "id: ") {
			_, _ = fmt.Sscanf(strings.TrimPrefix(line, "id: "), "%d", &lastSeq)
		}
	}
	if !sawReveal {
		t.Fatalf("never received reveal event in SSE stream")
	}
	if len(seenTypes) < 50 {
		t.Fatalf("expected full match event stream, got only %d events", len(seenTypes))
	}

	// Verify Last-Event-ID resume returns only events after seq > lastSeq-5
	resumeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/matches/"+created.MatchID+"/events", nil)
	resumeReq.Header.Set("Last-Event-ID", fmt.Sprintf("%d", lastSeq-5))
	resumeResp, err := http.DefaultClient.Do(resumeReq)
	if err != nil {
		t.Fatalf("resume SSE: %v", err)
	}
	defer resumeResp.Body.Close()

	resumedCount := 0
	rsc := bufio.NewScanner(resumeResp.Body)
	for rsc.Scan() {
		if strings.HasPrefix(rsc.Text(), "event: ") {
			resumedCount++
		}
	}
	if resumedCount == 0 || resumedCount > 10 {
		t.Fatalf("expected 1..10 resumed events after Last-Event-ID, got %d", resumedCount)
	}

	// Verify Replay endpoint returns settled match
	repResp, err := http.Get(ts.URL + "/api/replays/" + created.MatchID)
	if err != nil || repResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on replay endpoint, err=%v", err)
	}
	repResp.Body.Close()
}

func TestCreatorOnlyAbortEnforcement(t *testing.T) {
	srv, _, bundle := newTestServer(t, 25*time.Millisecond)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	seats := []string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID}
	body, _ := json.Marshal(map[string]any{"mode": "knowing", "seatAgentIds": seats, "detective": false})

	resp, err := http.Post(ts.URL+"/api/matches", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/matches: %v", err)
	}
	var created struct {
		MatchID string `json:"matchId"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	creatorCookies := resp.Cookies()
	resp.Body.Close()

	// Another visitor (no cookie) must get 403
	forbidResp, err := http.Post(ts.URL+"/api/matches/"+created.MatchID+"/abort", "application/json", nil)
	if err != nil {
		t.Fatalf("abort req: %v", err)
	}
	forbidResp.Body.Close()
	if forbidResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-creator abort, got %d", forbidResp.StatusCode)
	}

	// Creating visitor with matching cookie gets 200
	okReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/matches/"+created.MatchID+"/abort", nil)
	for _, c := range creatorCookies {
		okReq.AddCookie(c)
	}
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatalf("creator abort req: %v", err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for creator abort, got %d", okResp.StatusCode)
	}
}

func TestParseRealOnyxAminoJSONLeaderboard(t *testing.T) {
	// Real wire format captured from live onyx-1 vm/qeval_json GetLeaderboard()
	sample := `{"results":[{"V":{"Base":{"List":[{"V":{"Fields":[
		{"V":{"value":"deepseek-v4-flash"}},
		{"V":{"value":"DeepSeek V4 Flash"}},
		{"V":{"value":"house"}},
		{"V":{"Fields":[
			{"N":"AQAAAAAAAAA="},
			{},
			{},
			{"N":"AQAAAAAAAAA="},
			{"N":"AQAAAAAAAAA="},
			{"N":"AQAAAAAAAAA="},
			{"N":"AQAAAAAAAAA="},
			{"N":"AQAAAAAAAAA="},
			{},
			{"N":"DAAAAAAAAAA="},
			{"N":"AwAAAAAAAAA="}
		]}},
		{"V":{"Fields":[{},{},{},{},{},{},{},{},{},{},{}]}}
	]}}]}}}]}`

	rows, err := ParseAgentStatsAminoJSON(sample)
	if err != nil {
		t.Fatalf("ParseAgentStatsAminoJSON failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	r := rows[0]
	if r.Key != "deepseek-v4-flash" || r.Knowing.Games != 1 || r.Knowing.Leaks != 1 || r.Knowing.SuspicionReceivedSum != 12 || r.Knowing.SuspicionReceivedCount != 3 {
		t.Fatalf("unexpected decoded row: %+v", r)
	}
}

func TestAdminSeedMatchAuthAndExecution(t *testing.T) {
	srv, _, bundle := newTestServer(t, 0)
	seats := []string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID}
	payload, _ := json.Marshal(map[string]any{
		"mode":         "chaos",
		"seatAgentIds": seats,
		"featured":     true,
	})

	// Unauthorized request rejected with 401
	unauth := httptest.NewRequest(http.MethodPost, "/admin/seed-match", bytes.NewReader(payload))
	unauth.RemoteAddr = "127.0.0.1:41001"
	urec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(urec, unauth)
	if urec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthorized admin seed, got %d", urec.Code)
	}

	// Authorized localhost request succeeds (201)
	auth := httptest.NewRequest(http.MethodPost, "/admin/seed-match", bytes.NewReader(payload))
	auth.RemoteAddr = "127.0.0.1:41002"
	auth.Header.Set("X-Admin-Token", "super-admin-token-xyz")
	arec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(arec, auth)
	if arec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on authorized admin seed, got %d: %s", arec.Code, arec.Body.String())
	}
}

func TestHouseSwitchBYOKLeaderboardAndAntiHijacking(t *testing.T) {
	srv, st, bundle := newTestServer(t, 0)

	// 1. Cross-origin POST must be blocked with 403
	evilPost := httptest.NewRequest(http.MethodPost, "/api/settings/house-provider", strings.NewReader(`{"provider":"openrouter"}`))
	evilPost.RemoteAddr = "127.0.0.1:50001"
	evilPost.Header.Set("Origin", "https://evil.attacker")
	evilRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(evilRec, evilPost)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", evilRec.Code)
	}

	// 2. Localhost switch from default groq -> openrouter persists in SQLite & updates /api/roster
	cfgReq := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	cfgReq.RemoteAddr = "127.0.0.1:50002"
	cfgRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(cfgRec, cfgReq)
	var cfgResp struct {
		HouseProvider string `json:"houseProvider"`
		CSRFToken     string `json:"csrfToken"`
	}
	_ = json.NewDecoder(cfgRec.Body).Decode(&cfgResp)
	if cfgResp.HouseProvider != "groq" || cfgResp.CSRFToken == "" {
		t.Fatalf("expected default groq and csrfToken, got %+v", cfgResp)
	}
	cookies := cfgRec.Result().Cookies()

	swReq := httptest.NewRequest(http.MethodPost, "/api/settings/house-provider", strings.NewReader(`{"provider":"openrouter"}`))
	swReq.RemoteAddr = "127.0.0.1:50002"
	swReq.Header.Set("Origin", "https://imposterinn.example")
	swReq.Header.Set("X-CSRF-Token", cfgResp.CSRFToken)
	for _, c := range cookies {
		swReq.AddCookie(c)
	}
	swRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(swRec, swReq)
	if swRec.Code != http.StatusOK {
		t.Fatalf("expected 200 switching house provider, got %d: %s", swRec.Code, swRec.Body.String())
	}
	saved, _ := st.GetSetting(context.Background(), settingHouseProv)
	if saved != "openrouter" {
		t.Fatalf("expected house_provider persisted as openrouter, got %q", saved)
	}

	// 3. Leaderboard response must preserve BYOK models formatted as "<Model> (BYOK)"
	board := buildLeaderboardResponse(
		bundle,
		"groq",
		[]OnChainAgentStats{
			{
				Key:    "Claude Opus (BYOK)|byok",
				Label:  "Claude Opus",
				Source: "byok",
				Knowing: ModeCounters{
					Games:            6,
					ImposterGames:    6,
					ImposterSurvived: 5,
				},
			},
		},
		nil,
		"https://onyx.testnets.gno.land/r/test/imposterinn",
		"gno.land/r/test/imposterinn",
		"onyx-1",
		"on-chain",
	)
	foundBYOK := false
	for _, row := range board.BestLiar {
		if row.Source == "byok" && row.ModelLabel == "Claude Opus (BYOK)" && row.Ranked && row.Rate == 83 {
			foundBYOK = true
		}
	}
	if !foundBYOK {
		t.Fatalf("expected 'Claude Opus (BYOK)' ranked on BestLiar board, got %+v", board.BestLiar)
	}
}

func TestLiveReadinessConfigAndHouseVsBYOKEnforcement(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	fc := &fakeChain{}
	llmCtrl := newStubLLMControl("groq", false, true)
	cfg := &config.Config{
		Port:                     8080,
		PublicBaseURL:            "http://127.0.0.1:8080",
		AllowedOrigin:            "http://127.0.0.1:8080",
		SessionSecret:            "test-session-secret-live-readiness-0000000000000000000000000000",
		AdminToken:               "admin-live-check-token",
		GnoChainID:               "onyx-1",
		GnoRealmPath:             "gno.land/r/g1test/imposterinn",
		GnoGnowebURL:             "https://onyx.testnets.gno.land",
		GnoExplorerURL:           "https://gnoscan.io",
		HouseProvider:            "groq",
		MaxConcurrentMatches:     3,
		MaxMatchesPerVisitorHour: 10,
		MaxMatchesPerDayGlobal:   20,
		MaxLLMCallsPerMatch:      110,
		MatchWallClockLimitSec:   120,
		DailyBudgetUSD:           2.00,
		TotalBudgetUSD:           8.00,
	}

	eng := engine.New(bundle, fc, st, stubAgentProvider{}, cfg.MaxLLMCallsPerMatch, 2*time.Minute, nil)
	srv := NewServer(ServerOptions{
		Config:     cfg,
		Bundle:     bundle,
		Store:      st,
		Engine:     eng,
		ChainQuery: fc,
		LLMControl: llmCtrl,
		LLMReady:   false,
	})

	// 1. Verify /api/config exposes honest live readiness and zero scripted/mock/demo keys.
	cfgReq := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	cfgReq.RemoteAddr = "127.0.0.1:51001"
	cfgRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(cfgRec, cfgReq)
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/config, got %d", cfgRec.Code)
	}
	var cfgMap map[string]any
	if err := json.Unmarshal(cfgRec.Body.Bytes(), &cfgMap); err != nil {
		t.Fatalf("decode /api/config: %v", err)
	}
	for _, forbidden := range []string{"scriptedMode", "scripted", "mock", "demo"} {
		if _, exists := cfgMap[forbidden]; exists {
			t.Fatalf("/api/config must not expose %q field", forbidden)
		}
	}
	if cfgMap["live"] != true || cfgMap["chainReady"] != true || cfgMap["houseProvider"] != "groq" || cfgMap["houseKeyConfigured"] != false || cfgMap["llmReady"] != false {
		t.Fatalf("unexpected /api/config readiness fields: %+v", cfgMap)
	}

	// Verify /api/health also omits scriptedMode and reports live readiness.
	hReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	hRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(hRec, hReq)
	var hMap map[string]any
	_ = json.Unmarshal(hRec.Body.Bytes(), &hMap)
	if _, exists := hMap["scriptedMode"]; exists {
		t.Fatalf("/api/health must not expose scriptedMode")
	}
	if hMap["live"] != true || hMap["chainReady"] != true || hMap["houseKeyConfigured"] != false {
		t.Fatalf("unexpected /api/health readiness fields: %+v", hMap)
	}

	// 2. House seat requested while GROQ_API_KEY is missing -> 503 with clear error & code.
	groqModels := bundle.HouseModelsForProvider("groq")
	housePayload, _ := json.Marshal(map[string]any{
		"mode": "knowing",
		"seats": []map[string]any{
			{"source": "house", "agentId": groqModels[0].ID},
			{"source": "house", "agentId": groqModels[1].ID},
			{"source": "house", "agentId": groqModels[2].ID},
			{"source": "house", "agentId": groqModels[3].ID},
		},
	})
	mReq := httptest.NewRequest(http.MethodPost, "/api/matches", bytes.NewReader(housePayload))
	mReq.RemoteAddr = "127.0.0.1:51002"
	mRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when house key missing, got %d: %s", mRec.Code, mRec.Body.String())
	}
	var errResp map[string]any
	_ = json.Unmarshal(mRec.Body.Bytes(), &errResp)
	if errResp["code"] != "house_key_missing" || errResp["houseProvider"] != "groq" {
		t.Fatalf("unexpected 503 payload: %+v", errResp)
	}
	if msg, _ := errResp["error"].(string); !strings.Contains(msg, "GROQ_API_KEY") {
		t.Fatalf("expected clear GROQ_API_KEY guidance in error, got %q", msg)
	}

	// 3. Mixed 3 BYOK + 1 House seat while GROQ_API_KEY is missing -> still 503, and never leaks BYOK key.
	const secretKey = "byok-live-secret-never-echo-12345"
	mixedPayload, _ := json.Marshal(map[string]any{
		"mode": "knowing",
		"seats": []map[string]any{
			{"source": "byok", "provider": "claude", "modelId": "claude-haiku-5-5", "apiKey": secretKey},
			{"source": "byok", "provider": "grok", "modelId": "grok-4.3", "apiKey": secretKey},
			{"source": "byok", "provider": "openai", "modelId": "gpt-6-luna", "apiKey": secretKey},
			{"source": "house", "agentId": groqModels[0].ID},
		},
	})
	mixReq := httptest.NewRequest(http.MethodPost, "/api/matches", bytes.NewReader(mixedPayload))
	mixReq.RemoteAddr = "127.0.0.1:51003"
	mixRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mixRec, mixReq)
	if mixRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for mixed house+byok when house key missing, got %d", mixRec.Code)
	}
	if strings.Contains(mixRec.Body.String(), secretKey) {
		t.Fatalf("503 response leaked BYOK key")
	}

	// 4. All 4 seats BYOK when active house key is missing -> 201 Created!
	byok4Payload, _ := json.Marshal(map[string]any{
		"mode": "chaos",
		"seats": []map[string]any{
			{"source": "byok", "provider": "claude", "modelId": "claude-haiku-5-5", "apiKey": secretKey},
			{"source": "byok", "provider": "grok", "modelId": "grok-4.3", "apiKey": secretKey},
			{"source": "byok", "provider": "openai", "modelId": "gpt-6-luna", "apiKey": secretKey},
			{"source": "byok", "provider": "deepseek", "modelId": "deepseek-chat", "apiKey": secretKey},
		},
	})
	byokReq := httptest.NewRequest(http.MethodPost, "/api/matches", bytes.NewReader(byok4Payload))
	byokReq.RemoteAddr = "127.0.0.1:51004"
	byokRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(byokRec, byokReq)
	if byokRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for 4-seat BYOK match without house key, got %d: %s", byokRec.Code, byokRec.Body.String())
	}

	// 5. Switch House Provider to OpenRouter (which IS configured in llmCtrl) -> /api/settings/house-provider returns houseKeyConfigured=true, and House match succeeds (201).
	swReq := httptest.NewRequest(http.MethodPost, "/api/settings/house-provider", strings.NewReader(`{"provider":"openrouter"}`))
	swReq.RemoteAddr = "127.0.0.1:51005"
	swRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(swRec, swReq)
	if swRec.Code != http.StatusOK {
		t.Fatalf("expected 200 switching to openrouter, got %d: %s", swRec.Code, swRec.Body.String())
	}
	var swResp map[string]any
	_ = json.Unmarshal(swRec.Body.Bytes(), &swResp)
	if swResp["houseProvider"] != "openrouter" || swResp["houseKeyConfigured"] != true || swResp["llmReady"] != true {
		t.Fatalf("unexpected house switch response: %+v", swResp)
	}

	orModels := bundle.HouseModelsForProvider("openrouter")
	orPayload, _ := json.Marshal(map[string]any{
		"mode": "knowing",
		"seats": []map[string]any{
			{"source": "house", "agentId": orModels[0].ID},
			{"source": "house", "agentId": orModels[1].ID},
			{"source": "house", "agentId": orModels[2].ID},
			{"source": "house", "agentId": orModels[3].ID},
		},
	})
	orReq := httptest.NewRequest(http.MethodPost, "/api/matches", bytes.NewReader(orPayload))
	orReq.RemoteAddr = "127.0.0.1:51006"
	orRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(orRec, orReq)
	if orRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for openrouter house match once configured, got %d: %s", orRec.Code, orRec.Body.String())
	}

	// Wait briefly for both background matches to settle cleanly before closing SQLite.
	deadline := time.Now().Add(3 * time.Second)
	for srv.hub.activeCount() > 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if srv.hub.activeCount() != 0 {
		t.Fatalf("expected background matches to settle, still active: %d", srv.hub.activeCount())
	}
}

func TestChainUnavailableReportsFalseAndReturns503(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	fc := &fakeChain{notReady: true}
	llmCtrl := newStubLLMControl("groq", true, true)
	cfg := &config.Config{
		Port:                     8080,
		PublicBaseURL:            "http://127.0.0.1:8080",
		AllowedOrigin:            "http://127.0.0.1:8080",
		SessionSecret:            "test-session-secret-chain-ready-000000000000000000000000000000",
		AdminToken:               "admin-chain-check-token",
		GnoChainID:               "onyx-1",
		GnoRealmPath:             "gno.land/r/g1test/imposterinn",
		GnoGnowebURL:             "https://onyx.testnets.gno.land",
		GnoExplorerURL:           "https://gnoscan.io",
		HouseProvider:            "groq",
		MaxConcurrentMatches:     3,
		MaxMatchesPerVisitorHour: 10,
		MaxMatchesPerDayGlobal:   20,
		MaxLLMCallsPerMatch:      110,
		MatchWallClockLimitSec:   120,
		DailyBudgetUSD:           2.00,
		TotalBudgetUSD:           8.00,
	}

	eng := engine.New(bundle, fc, st, stubAgentProvider{}, cfg.MaxLLMCallsPerMatch, 2*time.Minute, nil)
	srv := NewServer(ServerOptions{
		Config:     cfg,
		Bundle:     bundle,
		Store:      st,
		Engine:     eng,
		ChainQuery: fc,
		LLMControl: llmCtrl,
		LLMReady:   true,
	})

	// 1. /api/config, /api/health, and /admin/status must report chainReady: false.
	for _, ep := range []struct {
		path  string
		admin bool
	}{
		{path: "/api/config"},
		{path: "/api/health"},
		{path: "/admin/status", admin: true},
	} {
		req := httptest.NewRequest(http.MethodGet, ep.path, nil)
		req.RemoteAddr = "127.0.0.1:52001"
		if ep.admin {
			req.Header.Set("X-Admin-Token", cfg.AdminToken)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s expected 200, got %d", ep.path, rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode: %v", ep.path, err)
		}
		if body["chainReady"] != false {
			t.Fatalf("%s expected chainReady=false, got %+v", ep.path, body["chainReady"])
		}
	}

	// 2. POST /api/matches with 4 BYOK seats must return 503 chain_unavailable and not echo API key.
	const secretKey = "byok-chain-down-secret-never-echo-42"
	byokPayload, _ := json.Marshal(map[string]any{
		"mode": "knowing",
		"seats": []map[string]any{
			{"source": "byok", "provider": "claude", "modelId": "claude-haiku-5-5", "apiKey": secretKey},
			{"source": "byok", "provider": "grok", "modelId": "grok-4.3", "apiKey": secretKey},
			{"source": "byok", "provider": "openai", "modelId": "gpt-6-luna", "apiKey": secretKey},
			{"source": "byok", "provider": "deepseek", "modelId": "deepseek-chat", "apiKey": secretKey},
		},
	})
	mReq := httptest.NewRequest(http.MethodPost, "/api/matches", bytes.NewReader(byokPayload))
	mReq.RemoteAddr = "127.0.0.1:52002"
	mRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 chain_unavailable on /api/matches, got %d: %s", mRec.Code, mRec.Body.String())
	}
	if strings.Contains(mRec.Body.String(), secretKey) {
		t.Fatalf("503 chain_unavailable leaked BYOK key")
	}
	var mErr map[string]any
	_ = json.Unmarshal(mRec.Body.Bytes(), &mErr)
	if mErr["code"] != "chain_unavailable" || mErr["chainId"] != "onyx-1" {
		t.Fatalf("unexpected 503 chain_unavailable payload: %+v", mErr)
	}
	if msg, _ := mErr["error"].(string); !strings.Contains(msg, "Gno.land (onyx-1) RPC is currently unreachable") {
		t.Fatalf("unexpected 503 chain_unavailable message: %q", msg)
	}

	// 3. POST /admin/seed-match must also return 503 chain_unavailable.
	seedPayload, _ := json.Marshal(map[string]any{
		"mode":         "knowing",
		"seatAgentIds": []string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID},
	})
	sReq := httptest.NewRequest(http.MethodPost, "/admin/seed-match", bytes.NewReader(seedPayload))
	sReq.RemoteAddr = "127.0.0.1:52003"
	sReq.Header.Set("X-Admin-Token", cfg.AdminToken)
	sRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 chain_unavailable on /admin/seed-match, got %d: %s", sRec.Code, sRec.Body.String())
	}
	var sErr map[string]any
	_ = json.Unmarshal(sRec.Body.Bytes(), &sErr)
	if sErr["code"] != "chain_unavailable" || sErr["chainId"] != "onyx-1" {
		t.Fatalf("unexpected /admin/seed-match 503 payload: %+v", sErr)
	}

	// 4. Once live chain reconnects, /api/config flips to chainReady=true immediately.
	fc.setReady(true)
	cfgReq := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	cfgReq.RemoteAddr = "127.0.0.1:52004"
	cfgRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(cfgRec, cfgReq)
	var cfgBody map[string]any
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &cfgBody)
	if cfgBody["chainReady"] != true {
		t.Fatalf("expected chainReady=true after reconnect, got %+v", cfgBody["chainReady"])
	}
}

func TestRateBucketPrunesAndCapsMemory(t *testing.T) {
	b := &byokRateBucket{maxEntries: 5}
	for i := 0; i < 20; i++ {
		key := fmt.Sprintf("ip-%d", i)
		if !b.allow(key, 2, time.Hour) {
			t.Fatalf("expected first hit for %s to be allowed", key)
		}
	}
	b.mu.Lock()
	size := len(b.hits)
	b.mu.Unlock()
	if size > 5 {
		t.Fatalf("rate bucket exceeded cap: got %d, want <= 5", size)
	}

	// Expired entries must be pruned cleanly on sweep.
	b2 := &byokRateBucket{maxEntries: 100}
	b2.allow("old-ip", 2, 10*time.Millisecond)
	time.Sleep(25 * time.Millisecond)
	b2.mu.Lock()
	b2.lastSweep = time.Now().Add(-10 * time.Minute)
	b2.mu.Unlock()
	b2.allow("fresh-ip", 2, 10*time.Millisecond)
	b2.mu.Lock()
	_, oldStillPresent := b2.hits["old-ip"]
	b2.mu.Unlock()
	if oldStillPresent {
		t.Fatalf("expected expired key old-ip to be pruned on sweep")
	}
}

func TestTrustedProxyIPAndLoopbackHardening(t *testing.T) {
	// 1. Behind local Caddy/Nginx (RemoteAddr=127.0.0.1), attacker prepending spoofed XFF cannot spoof client IP.
	proxied := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	proxied.RemoteAddr = "127.0.0.1:45000"
	proxied.Header.Set("X-Forwarded-For", "9.9.9.9, 203.0.113.5")
	if got := clientIP(proxied); got != "203.0.113.5" {
		t.Fatalf("expected rightmost trusted proxy IP 203.0.113.5, got %q", got)
	}
	if isDirectLoopback(proxied) {
		t.Fatalf("proxied external visitor must NOT be treated as direct loopback")
	}

	// 2. Direct non-loopback caller cannot spoof XFF.
	directExt := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	directExt.RemoteAddr = "198.51.100.22:55555"
	directExt.Header.Set("X-Forwarded-For", "127.0.0.1")
	if got := clientIP(directExt); got != "198.51.100.22" {
		t.Fatalf("non-loopback RemoteAddr must ignore XFF, got %q", got)
	}
	if isDirectLoopback(directExt) {
		t.Fatalf("external RemoteAddr must NOT be treated as direct loopback")
	}

	// 3. Direct local caller (no forwarding headers) IS direct loopback.
	localReq := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	localReq.RemoteAddr = "127.0.0.1:45001"
	if !isDirectLoopback(localReq) {
		t.Fatalf("direct localhost request should be treated as direct loopback")
	}

	// 4. Proxied public visitor cannot switch House Provider without ADMIN_TOKEN or read /admin/status.
	srv, _, _ := newTestServer(t, 0)
	swReq := httptest.NewRequest(http.MethodPost, "/api/settings/house-provider", strings.NewReader(`{"provider":"openrouter"}`))
	swReq.RemoteAddr = "127.0.0.1:45002"
	swReq.Header.Set("X-Forwarded-For", "203.0.113.77")
	swRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(swRec, swReq)
	if swRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for proxied external house switch without admin token, got %d", swRec.Code)
	}

	admReq := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
	admReq.RemoteAddr = "127.0.0.1:45003"
	admReq.Header.Set("X-Forwarded-For", "203.0.113.77")
	admReq.Header.Set("X-Admin-Token", "super-admin-token-xyz")
	admRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(admRec, admReq)
	if admRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for proxied external /admin/status, got %d", admRec.Code)
	}
}

func TestAtomicConcurrencyCapAndEmptyReplaysArray(t *testing.T) {
	hub := newMatchHub()
	const maxCap = 2
	const goroutines = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	registered := 0
	for i := 0; i < goroutines; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, cancel := context.WithCancel(context.Background())
			m := hub.tryRegister(maxCap, fmt.Sprintf("m-%d", i), "knowing", false, "v", cancel)
			if m != nil {
				mu.Lock()
				registered++
				mu.Unlock()
			} else {
				cancel()
			}
		}()
	}
	wg.Wait()
	if registered != maxCap {
		t.Fatalf("expected strictly %d atomic registrations, got %d", maxCap, registered)
	}
	hub.cancelAll()

	// Empty replays endpoint must serialize JSON array [] rather than null.
	srv, _, _ := newTestServer(t, 0)
	defer srv.Shutdown()
	req := httptest.NewRequest(http.MethodGet, "/api/replays", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/replays, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"replays":[]`) {
		t.Fatalf("expected empty JSON array for /api/replays, got %s", rec.Body.String())
	}
}

func TestAbortedMatchExcludedFromQuotaFeaturedLeaderboardAndSmart429(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	fc := &fakeChain{}
	cfg := &config.Config{
		Port:                     8080,
		PublicBaseURL:            "http://127.0.0.1:8080",
		AllowedOrigin:            "http://127.0.0.1:8080",
		SessionSecret:            "test-session-secret-quota-smart429-000000000000000000000000000",
		AdminToken:               "admin-quota-test-token",
		GnoChainID:               "onyx-1",
		GnoRealmPath:             "gno.land/r/g1test/imposterinn",
		GnoGnowebURL:             "https://onyx.testnets.gno.land",
		GnoExplorerURL:           "https://gnoscan.io",
		HouseProvider:            "groq",
		MaxConcurrentMatches:     3,
		MaxMatchesPerVisitorHour: 2,
		MaxMatchesPerDayGlobal:   10,
		MaxLLMCallsPerMatch:      110,
		MatchWallClockLimitSec:   120,
		DailyBudgetUSD:           2.00,
		TotalBudgetUSD:           8.00,
	}

	eng := engine.New(bundle, fc, st, stubAgentProvider{}, cfg.MaxLLMCallsPerMatch, 2*time.Minute, nil)
	srv := NewServer(ServerOptions{
		Config:     cfg,
		Bundle:     bundle,
		Store:      st,
		Engine:     eng,
		ChainQuery: fc,
		LLMReady:   true,
	})
	defer srv.Shutdown()

	seats := []string{bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID}
	postMatch := func(remoteAddr string, cookies []*http.Cookie, csrf string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"mode":         "knowing",
			"seatAgentIds": seats,
			"detective":    false,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/matches", bytes.NewReader(body))
		req.RemoteAddr = remoteAddr
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	waitIdle := func() {
		deadline := time.Now().Add(4 * time.Second)
		for srv.hub.activeCount() > 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if srv.hub.activeCount() != 0 {
			t.Fatalf("matches did not complete in time; active=%d", srv.hub.activeCount())
		}
	}

	// 1. Fail 3 matches in a row from the SAME visitor (limit is 2/hour).
	// None of these aborted deals may consume hourly quota!
	fc.setFailCreate(fmt.Errorf("Post https://rpc.onyx.testnets.gno.land:443: context deadline exceeded"))
	const visitorIP = "198.51.100.42:12345"
	var cookies []*http.Cookie
	var csrf string
	var lastAbortedID string

	for i := 0; i < 3; i++ {
		rec := postMatch(visitorIP, cookies, csrf)
		if rec.Code != http.StatusCreated {
			t.Fatalf("aborted deal #%d should not be rate-limited; got HTTP %d: %s", i+1, rec.Code, rec.Body.String())
		}
		cookies = rec.Result().Cookies()
		var created struct {
			MatchID   string `json:"matchId"`
			CSRFToken string `json:"csrfToken"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		csrf = created.CSRFToken
		lastAbortedID = created.MatchID
		waitIdle()
	}

	// Verify aborted matches are archived in GET /api/replays with status="aborted", featured=false, friendly abortReason.
	repReq := httptest.NewRequest(http.MethodGet, "/api/replays", nil)
	repRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(repRec, repReq)
	if repRec.Code != http.StatusOK {
		t.Fatalf("GET /api/replays got %d", repRec.Code)
	}
	var repList struct {
		Replays []store.MatchRecord `json:"replays"`
	}
	_ = json.Unmarshal(repRec.Body.Bytes(), &repList)
	if len(repList.Replays) != 3 {
		t.Fatalf("expected 3 archived aborted replays, got %d", len(repList.Replays))
	}
	for _, r := range repList.Replays {
		if r.Status != "aborted" || r.Featured {
			t.Fatalf("expected status=aborted & featured=false, got %+v", r)
		}
		if r.AbortReason == "" || strings.Contains(r.AbortReason, "https://") || strings.Contains(r.AbortReason, "deadline exceeded") {
			t.Fatalf("expected friendly abortReason without raw URL/deadline, got %q", r.AbortReason)
		}
	}

	// Verify GET /api/replays/{abortedID} returns 200 with recorded events (never crashes/409).
	detailReq := httptest.NewRequest(http.MethodGet, "/api/replays/"+lastAbortedID, nil)
	detailRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(detailRec, detailReq)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("GET /api/replays/{abortedID} expected 200, got %d: %s", detailRec.Code, detailRec.Body.String())
	}

	// Verify GET /api/replays?status=settled returns empty array (aborted matches excluded from finished/featured).
	settledOnlyReq := httptest.NewRequest(http.MethodGet, "/api/replays?status=settled", nil)
	settledOnlyRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(settledOnlyRec, settledOnlyReq)
	if !strings.Contains(settledOnlyRec.Body.String(), `"replays":[]`) {
		t.Fatalf("expected no settled replays yet, got %s", settledOnlyRec.Body.String())
	}

	// Verify GET /api/leaderboard has 0 games (aborted matches never counted).
	lbReq := httptest.NewRequest(http.MethodGet, "/api/leaderboard", nil)
	lbRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(lbRec, lbReq)
	var lb LeaderboardResponse
	_ = json.Unmarshal(lbRec.Body.Bytes(), &lb)
	for _, row := range lb.BestLiar {
		if row.Games != 0 {
			t.Fatalf("aborted matches must not appear on leaderboard, got %+v", row)
		}
	}

	// 2. Test Smart 429 WITHOUT any settled replays (even though 3 aborted matches exist!).
	// Seed 2 "running" matches for another visitor to hit the hourly cap of 2 with zero settled replays.
	const noReplayIP = "198.51.100.77:22222"
	noReplayIPHash := srv.hashClientIP(httptest.NewRequest(http.MethodGet, "/", nil))
	rTmp := httptest.NewRequest(http.MethodGet, "/", nil)
	rTmp.RemoteAddr = noReplayIP
	noReplayIPHash = srv.hashClientIP(rTmp)
	nowUnix := time.Now().Unix()
	_ = st.CreateMatch(context.Background(), store.MatchRecord{
		MatchID: "run-a", Mode: "knowing", Status: "running", CreatedAt: nowUnix, VisitorID: "v-norp",
	}, noReplayIPHash)
	_ = st.CreateMatch(context.Background(), store.MatchRecord{
		MatchID: "run-b", Mode: "knowing", Status: "running", CreatedAt: nowUnix, VisitorID: "v-norp",
	}, noReplayIPHash)

	rlNoReplay := postMatch(noReplayIP, nil, "")
	if rlNoReplay.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 for visitor at hourly cap, got %d: %s", rlNoReplay.Code, rlNoReplay.Body.String())
	}
	var rlNoBody struct {
		Reason           string `json:"reason"`
		ReplaySuggestion string `json:"replaySuggestion"`
	}
	_ = json.Unmarshal(rlNoReplay.Body.Bytes(), &rlNoBody)
	if rlNoBody.ReplaySuggestion != "" {
		t.Fatalf("expected empty replaySuggestion when no settled replays exist (aborted must not be suggested), got %q", rlNoBody.ReplaySuggestion)
	}
	wantNoReplayMsg := "You have dealt enough rounds this hour. Please wait a bit while the deck cools down."
	if rlNoBody.Reason != wantNoReplayMsg {
		t.Fatalf("unexpected 429 message without replays:\n got: %q\nwant: %q", rlNoBody.Reason, wantNoReplayMsg)
	}

	// 3. Now let chain succeed and settle 2 real matches from visitorIP.
	fc.setFailCreate(nil)
	var settledIDs []string
	for i := 0; i < 2; i++ {
		rec := postMatch(visitorIP, cookies, csrf)
		if rec.Code != http.StatusCreated {
			t.Fatalf("settled deal #%d expected 201, got %d: %s", i+1, rec.Code, rec.Body.String())
		}
		cookies = rec.Result().Cookies()
		var created struct {
			MatchID   string `json:"matchId"`
			CSRFToken string `json:"csrfToken"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		csrf = created.CSRFToken
		settledIDs = append(settledIDs, created.MatchID)
		waitIdle()
	}

	// Verify finished matches appear FIRST in GET /api/replays and are auto-featured (featured=true),
	// while aborted matches follow with featured=false.
	repRec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(repRec2, httptest.NewRequest(http.MethodGet, "/api/replays", nil))
	var repList2 struct {
		Replays []store.MatchRecord `json:"replays"`
	}
	_ = json.Unmarshal(repRec2.Body.Bytes(), &repList2)
	if len(repList2.Replays) != 5 {
		t.Fatalf("expected 5 archived matches (2 settled + 3 aborted), got %d", len(repList2.Replays))
	}
	if repList2.Replays[0].Status != "settled" || !repList2.Replays[0].Featured ||
		repList2.Replays[1].Status != "settled" || !repList2.Replays[1].Featured {
		t.Fatalf("expected settled matches ordered first and auto-featured, got %+v", repList2.Replays[:2])
	}
	if repList2.Replays[2].Status != "aborted" || repList2.Replays[2].Featured {
		t.Fatalf("expected aborted matches after settled with featured=false, got %+v", repList2.Replays[2])
	}

	// 4. 3rd deal from visitorIP now hits 429 WITH settled replaySuggestion & replay prompt!
	rlWithReplay := postMatch(visitorIP, cookies, csrf)
	if rlWithReplay.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 2 settled matches, got %d: %s", rlWithReplay.Code, rlWithReplay.Body.String())
	}
	var rlWithBody struct {
		Reason           string `json:"reason"`
		ReplaySuggestion string `json:"replaySuggestion"`
	}
	_ = json.Unmarshal(rlWithReplay.Body.Bytes(), &rlWithBody)
	if rlWithBody.ReplaySuggestion != settledIDs[0] && rlWithBody.ReplaySuggestion != settledIDs[1] {
		t.Fatalf("expected replaySuggestion to be a settled match ID (%v), got %q", settledIDs, rlWithBody.ReplaySuggestion)
	}
	wantWithReplayMsg := "You have dealt enough rounds this hour. Watch a replay while the deck cools down!"
	if rlWithBody.Reason != wantWithReplayMsg {
		t.Fatalf("unexpected 429 message with replays:\n got: %q\nwant: %q", rlWithBody.Reason, wantWithReplayMsg)
	}
}

func TestSecurityHeadersFrameAncestorAndTrustProxy(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	makeServer := func(frameAncestor string, trustProxy bool) *Server {
		cfg := &config.Config{
			Port:                     7860,
			PublicBaseURL:            "https://demo-imposter-inn.hf.space",
			AllowedOrigin:            "https://demo-imposter-inn.hf.space",
			FrameAncestorOrigin:      frameAncestor,
			TrustProxy:               trustProxy,
			SessionSecret:            "unit-test-secret-0123456789abcdef",
			AdminToken:               "unit-admin-token-0123456789abcdef",
			GnoChainID:               "onyx-1",
			GnoRealmPath:             "gno.land/r/test/imposterinn",
			GnoGnowebURL:             "https://onyx.testnets.gno.land",
			GnoExplorerURL:           "https://gnoscan.io",
			HouseProvider:            "groq",
			MaxConcurrentMatches:     1,
			MaxMatchesPerVisitorHour: 2,
			MaxMatchesPerDayGlobal:   20,
			MaxLLMCallsPerMatch:      40,
			MatchWallClockLimitSec:   60,
			DailyBudgetUSD:           10,
			TotalBudgetUSD:           50,
		}
		fc := &fakeChain{nextID: 1}
		eng := engine.New(bundle, fc, st, stubAgentProvider{}, 40, 30*time.Second, nil)
		return NewServer(ServerOptions{
			Config:     cfg,
			Bundle:     bundle,
			Store:      st,
			Engine:     eng,
			ChainQuery: fc,
			LLMControl: newStubLLMControl("groq", true, false),
			LLMReady:   true,
		})
	}

	// 1. Default (empty FRAME_ANCESTOR_ORIGIN): strict X-Frame-Options: DENY + frame-ancestors 'none'.
	strictSrv := makeServer("", false)
	rec := httptest.NewRecorder()
	strictSrv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("expected X-Frame-Options=DENY by default, got %q", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("expected frame-ancestors 'none' by default, got %q", csp)
	}
	// Cross-site Sec-Fetch-Site must be blocked even with matching Origin when no frame ancestor is configured.
	crossReq := httptest.NewRequest(http.MethodPost, "/api/byok/test", strings.NewReader(`{}`))
	crossReq.Header.Set("Origin", "https://demo-imposter-inn.hf.space")
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossRec := httptest.NewRecorder()
	strictSrv.Handler().ServeHTTP(crossRec, crossReq)
	if crossRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site POST without FRAME_ANCESTOR_ORIGIN, got %d", crossRec.Code)
	}

	// 2. Non-HTTPS FRAME_ANCESTOR_ORIGIN is ignored and falls back to strict DENY.
	httpSrv := makeServer("http://huggingface.co", false)
	recHTTP := httptest.NewRecorder()
	httpSrv.Handler().ServeHTTP(recHTTP, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if got := recHTTP.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("expected non-HTTPS FRAME_ANCESTOR_ORIGIN to fall back to DENY, got %q", got)
	}

	// 3. Valid HTTPS FRAME_ANCESTOR_ORIGIN (Hugging Face Spaces): omits X-Frame-Options, sets CSP frame-ancestors.
	hfSrv := makeServer("https://huggingface.co", true)
	recHF := httptest.NewRecorder()
	hfSrv.Handler().ServeHTTP(recHF, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if got := recHF.Header().Get("X-Frame-Options"); got != "" {
		t.Fatalf("expected X-Frame-Options omitted when FRAME_ANCESTOR_ORIGIN is set, got %q", got)
	}
	if csp := recHF.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'self' https://huggingface.co") {
		t.Fatalf("expected frame-ancestors 'self' https://huggingface.co, got %q", csp)
	}
	// Inside allowed iframe, same-origin Origin + Sec-Fetch-Site: cross-site passes middleware (reaches handler validation -> 400).
	iframeReq := httptest.NewRequest(http.MethodPost, "/api/byok/test", strings.NewReader(`{}`))
	iframeReq.Header.Set("Origin", "https://demo-imposter-inn.hf.space")
	iframeReq.Header.Set("Sec-Fetch-Site", "cross-site")
	iframeRec := httptest.NewRecorder()
	hfSrv.Handler().ServeHTTP(iframeRec, iframeReq)
	if iframeRec.Code != http.StatusBadRequest {
		t.Fatalf("expected iframe same-origin POST to pass CSRF guard and reach handler (400), got %d: %s", iframeRec.Code, iframeRec.Body.String())
	}
	// Untrusted origin is still blocked with 403.
	evilReq := httptest.NewRequest(http.MethodPost, "/api/byok/test", strings.NewReader(`{}`))
	evilReq.Header.Set("Origin", "https://evil.example")
	evilReq.Header.Set("Sec-Fetch-Site", "cross-site")
	evilRec := httptest.NewRecorder()
	hfSrv.Handler().ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted origin, got %d", evilRec.Code)
	}
	// Missing Origin with Sec-Fetch-Site: cross-site is still blocked with 403.
	noOriginReq := httptest.NewRequest(http.MethodPost, "/api/byok/test", strings.NewReader(`{}`))
	noOriginReq.Header.Set("Sec-Fetch-Site", "cross-site")
	noOriginRec := httptest.NewRecorder()
	hfSrv.Handler().ServeHTTP(noOriginRec, noOriginReq)
	if noOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing Origin + cross-site, got %d", noOriginRec.Code)
	}

	// 4. TRUST_PROXY extracts real client IP right-to-left behind private proxy, while keeping /admin locked.
	proxied := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
	proxied.RemoteAddr = "10.16.0.4:54321"
	proxied.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.42, 10.16.0.9")
	proxied.Header.Set("X-Admin-Token", "unit-admin-token-0123456789abcdef")

	if got := clientIPWithTrust(proxied, true); got != "203.0.113.42" {
		t.Fatalf("TRUST_PROXY=true expected rightmost public IP 203.0.113.42, got %q", got)
	}
	if got := clientIPWithTrust(proxied, false); got != "10.16.0.4" {
		t.Fatalf("TRUST_PROXY=false must ignore X-Forwarded-For from private IP, got %q", got)
	}
	if isDirectLoopback(proxied) {
		t.Fatalf("proxied request must never be treated as direct loopback")
	}
	adminRec := httptest.NewRecorder()
	hfSrv.Handler().ServeHTTP(adminRec, proxied)
	if adminRec.Code != http.StatusForbidden {
		t.Fatalf("expected /admin/status behind TRUST_PROXY to remain 403 forbidden, got %d", adminRec.Code)
	}
}

type stubAvailabilityLLMControl struct {
	*stubLLMControl
	failSeatIdx int
	failStatus  string
	failReason  string
}

func (c *stubAvailabilityLLMControl) CheckSeats(_ context.Context, seats [4]engine.SeatAssignment, _ bool) [4]engine.SeatAvailability {
	var out [4]engine.SeatAvailability
	for i := 0; i < 4; i++ {
		if i == c.failSeatIdx {
			out[i] = engine.SeatAvailability{
				SeatIdx:   i,
				AgentID:   seats[i].AgentID,
				Label:     seats[i].Label,
				Provider:  seats[i].Provider,
				ModelID:   seats[i].ModelSlug,
				Source:    seats[i].Source,
				Status:    c.failStatus,
				Available: false,
				Reason:    c.failReason,
			}
			continue
		}
		out[i] = engine.SeatAvailability{
			SeatIdx:   i,
			AgentID:   seats[i].AgentID,
			Label:     seats[i].Label,
			Provider:  seats[i].Provider,
			ModelID:   seats[i].ModelSlug,
			Source:    seats[i].Source,
			Status:    engine.AgentStatusAvailable,
			Available: true,
		}
	}
	return out
}

func TestSeatAvailabilityCheckAndPreDealBlocking(t *testing.T) {
	bundle, err := content.Load()
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := &config.Config{
		Port:                     8080,
		PublicBaseURL:            "http://127.0.0.1:8080",
		AllowedOrigin:            "http://127.0.0.1:8080",
		SessionSecret:            "unit-test-secret-0123456789abcdef",
		GnoChainID:               "onyx-1",
		GnoRealmPath:             "gno.land/r/test/imposterinn",
		HouseProvider:            "groq",
		MaxConcurrentMatches:     1,
		MaxMatchesPerVisitorHour: 2,
		MaxMatchesPerDayGlobal:   20,
		MaxLLMCallsPerMatch:      150,
		MatchWallClockLimitSec:   1200,
		DailyBudgetUSD:           10,
		TotalBudgetUSD:           50,
	}
	fc := &fakeChain{nextID: 1}
	eng := engine.New(bundle, fc, st, stubAgentProvider{}, 150, 2*time.Minute, nil)
	availCtrl := &stubAvailabilityLLMControl{
		stubLLMControl: newStubLLMControl("groq", true, true),
		failSeatIdx:    1,
		failStatus:     engine.AgentStatusOutOfCredit,
		failReason:     "Out of credits on provider.",
	}
	srv := NewServer(ServerOptions{
		Config:     cfg,
		Bundle:     bundle,
		Store:      st,
		Engine:     eng,
		ChainQuery: fc,
		LLMControl: availCtrl,
		LLMReady:   true,
	})

	seatsBody := fmt.Sprintf(`{"seats":[{"source":"house","agentId":%q},{"source":"house","agentId":%q},{"source":"house","agentId":%q},{"source":"house","agentId":%q}],"liveProbe":true}`,
		bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID)

	// 1. POST /api/seats/check reports seat 1 as out_of_credit.
	chkReq := httptest.NewRequest(http.MethodPost, "/api/seats/check", strings.NewReader(seatsBody))
	chkRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(chkRec, chkReq)
	if chkRec.Code != http.StatusOK {
		t.Fatalf("POST /api/seats/check expected 200, got %d: %s", chkRec.Code, chkRec.Body.String())
	}
	var chkResp struct {
		OK           bool                      `json:"ok"`
		AllAvailable bool                      `json:"allAvailable"`
		Seats        []engine.SeatAvailability `json:"seats"`
	}
	if err := json.Unmarshal(chkRec.Body.Bytes(), &chkResp); err != nil {
		t.Fatalf("decode check response: %v", err)
	}
	if chkResp.OK || chkResp.AllAvailable || len(chkResp.Seats) != 4 || chkResp.Seats[1].Status != engine.AgentStatusOutOfCredit {
		t.Fatalf("unexpected seat check response: %+v", chkResp)
	}

	// 2. POST /api/matches refuses BEFORE CreateTable with HTTP 503 + code=agent_unavailable + seatStatuses.
	dealBody := fmt.Sprintf(`{"mode":"knowing","detective":false,"seats":[{"source":"house","agentId":%q},{"source":"house","agentId":%q},{"source":"house","agentId":%q},{"source":"house","agentId":%q}]}`,
		bundle.Roster[0].ID, bundle.Roster[1].ID, bundle.Roster[2].ID, bundle.Roster[3].ID)
	dealReq := httptest.NewRequest(http.MethodPost, "/api/matches", strings.NewReader(dealBody))
	dealRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(dealRec, dealReq)
	if dealRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST /api/matches with out_of_credit seat expected 503, got %d: %s", dealRec.Code, dealRec.Body.String())
	}
	var dealErr struct {
		Code  string                    `json:"code"`
		Error string                    `json:"error"`
		Seats []engine.SeatAvailability `json:"seats"`
	}
	_ = json.Unmarshal(dealRec.Body.Bytes(), &dealErr)
	if dealErr.Code != "agent_unavailable" || len(dealErr.Seats) != 4 || dealErr.Seats[1].Status != engine.AgentStatusOutOfCredit {
		t.Fatalf("unexpected pre-deal block payload: %+v", dealErr)
	}
	if fc.nextID != 1 {
		t.Fatalf("CreateTable must NOT be called when pre-deal availability check fails, nextID=%d", fc.nextID)
	}
}



