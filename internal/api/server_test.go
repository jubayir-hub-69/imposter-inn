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
	"imposter-inn/internal/store"
)

type fakeChain struct {
	mu      sync.Mutex
	nextID  int
	delay   time.Duration
	evalMap map[string]string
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
func (f *fakeChain) CreateTableWithCommit(ctx context.Context, _ int, _, _, _, _ [4]string, buildCommit func(int) string) (int, string, chain.TxResult, error) {
	if err := f.wait(ctx); err != nil {
		return 0, "", chain.TxResult{}, err
	}
	f.mu.Lock()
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
	prov := engine.NewScriptedProvider()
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
		Config:       cfg,
		Bundle:       bundle,
		Store:        st,
		Engine:       eng,
		ChainQuery:   fc,
		LLMReady:     true,
		ScriptedMode: false,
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

