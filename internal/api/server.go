package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/llm"
	"imposter-inn/internal/store"
)

const (
	sessionCookieName    = "imposter_inn_sid"
	maxJSONBodyBytes     = 32 << 10 // 32 KiB
	sseHeartbeatEvery    = 15 * time.Second
	boardCacheTTL        = 20 * time.Second
	maxBYOKTestsPerHr    = 25
	maxRateBucketEntries = 10000
	rateBucketSweepEvery = 5 * time.Minute
	settingHouseProv     = "house_provider"
)

// LLMController abstracts house-provider switching and BYOK connection testing.
type LLMController interface {
	HouseProvider() string
	SetHouseProvider(provider string) error
	HouseProviderReady(provider string) bool
	IsConfigured() bool
	TestConnection(ctx context.Context, providerID, apiKey, modelID string) llm.TestResult
}

type ServerOptions struct {
	Config     *config.Config
	Bundle     *content.Bundle
	Store      *store.Store
	Engine     *engine.Engine
	ChainQuery ChainQueryBackend
	LLMControl LLMController
	WebFS      fs.FS // optional built web/dist filesystem
	LLMReady   bool  // fallback when LLMControl is nil
	Logger     *slog.Logger
}

type byokRateBucket struct {
	mu         sync.Mutex
	hits       map[string][]time.Time
	lastSweep  time.Time
	maxEntries int
}

func (b *byokRateBucket) allow(key string, limit int, window time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hits == nil {
		b.hits = make(map[string][]time.Time)
	}
	capEntries := b.maxEntries
	if capEntries <= 0 {
		capEntries = maxRateBucketEntries
	}

	now := time.Now()
	cutoff := now.Add(-window)

	// Periodically or on capacity pressure, prune expired keys so high traffic cannot grow memory unboundedly.
	if b.lastSweep.IsZero() {
		b.lastSweep = now
	}
	if now.Sub(b.lastSweep) >= rateBucketSweepEvery || len(b.hits) >= capEntries {
		for k, list := range b.hits {
			kept := list[:0]
			for _, ts := range list {
				if ts.After(cutoff) {
					kept = append(kept, ts)
				}
			}
			if len(kept) == 0 {
				delete(b.hits, k)
			} else {
				b.hits[k] = kept
			}
		}
		b.lastSweep = now
	}

	prev := b.hits[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		b.hits[key] = kept
		return false
	}

	// Enforce hard upper bound even if all active keys are within the current window.
	if _, exists := b.hits[key]; !exists && len(b.hits) >= capEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, list := range b.hits {
			last := list[len(list)-1]
			if oldestKey == "" || last.Before(oldestTime) {
				oldestKey = k
				oldestTime = last
			}
		}
		if oldestKey != "" {
			delete(b.hits, oldestKey)
		}
	}

	b.hits[key] = append(kept, now)
	return true
}

type Server struct {
	cfg        *config.Config
	bundle     *content.Bundle
	store      *store.Store
	engine     *engine.Engine
	chainQuery ChainQueryBackend
	llmControl LLMController
	webFS      fs.FS
	llmReady   bool
	logger     *slog.Logger
	startedAt  time.Time
	hmacKey           []byte
	byokCipher        *store.BYOKCipher
	houseProvFallback atomic.Value // used only if llmControl == nil
	killSwitch        atomic.Bool
	hub               *matchHub
	boardCache        leaderboardCache
	replayCache       onchainReplayCache
	byokTestLimiter   byokRateBucket
	seatCheckLimiter  byokRateBucket
	walletAuthLimiter byokRateBucket
	walletChallenges  walletChallengeStore
	shutdownOnce      sync.Once
	shutdownCh        chan struct{}
	mux               *http.ServeMux
	handler           http.Handler
}

func NewServer(opts ServerOptions) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	secret := strings.TrimSpace(opts.Config.SessionSecret)
	var keyBytes []byte
	if secret != "" {
		keyBytes = []byte(secret)
	} else {
		keyBytes = make([]byte, 32)
		_, _ = rand.Read(keyBytes)
	}

	encSecret := strings.TrimSpace(opts.Config.BYOKEncryptionKey)
	var encKeyBytes []byte
	if encSecret != "" {
		encKeyBytes = []byte(encSecret)
	} else {
		encKeyBytes = keyBytes
	}
	byokCipher, err := store.NewBYOKCipher(encKeyBytes)
	if err != nil {
		logger.Warn("byok at-rest cipher initialization failed", "err", err)
	}

	s := &Server{
		cfg:        opts.Config,
		bundle:     opts.Bundle,
		store:      opts.Store,
		engine:     opts.Engine,
		chainQuery: opts.ChainQuery,
		llmControl: opts.LLMControl,
		webFS:      opts.WebFS,
		llmReady:   opts.LLMReady,
		logger:     logger,
		startedAt:  time.Now(),
		hmacKey:    keyBytes,
		byokCipher: byokCipher,
		hub:        newMatchHub(),
		shutdownCh: make(chan struct{}),
		mux:        http.NewServeMux(),
	}
	hp := strings.ToLower(strings.TrimSpace(opts.Config.HouseProvider))
	if hp != "openrouter" {
		hp = "groq"
	}
	s.houseProvFallback.Store(hp)
	s.killSwitch.Store(opts.Config.KillSwitch)

	s.registerRoutes()
	s.handler = s.withSecurityMiddleware(s.mux)
	return s
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

// Shutdown cancels running matches and signals open SSE streams to close cleanly
// so http.Server.Shutdown completes promptly without hanging on long-lived streams.
func (s *Server) Shutdown() {
	s.shutdownOnce.Do(func() {
		close(s.shutdownCh)
		s.hub.cancelAll()
	})
}

func (s *Server) activeHouseProvider() string {
	if s.llmControl != nil {
		return s.llmControl.HouseProvider()
	}
	if v, ok := s.houseProvFallback.Load().(string); ok && v != "" {
		return v
	}
	return "groq"
}

func (s *Server) isHouseProviderReady(p string) bool {
	if s.llmControl != nil {
		return s.llmControl.HouseProviderReady(p)
	}
	return s.llmReady
}

func (s *Server) isActiveHouseReady() bool {
	return s.isHouseProviderReady(s.activeHouseProvider())
}

type chainReadinessChecker interface {
	Ready() bool
}

func (s *Server) isChainReady() bool {
	if s.chainQuery == nil || strings.TrimSpace(s.cfg.GnoRealmPath) == "" || strings.TrimSpace(s.cfg.GnoChainID) == "" {
		return false
	}
	if rc, ok := s.chainQuery.(chainReadinessChecker); ok {
		return rc.Ready()
	}
	return true
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/roster", s.handleRoster)
	s.mux.HandleFunc("POST /api/seats/check", s.handleCheckSeats)
	s.mux.HandleFunc("POST /api/matches", s.handleCreateMatch)
	s.mux.HandleFunc("GET /api/matches/{id}/events", s.handleMatchEvents)
	s.mux.HandleFunc("GET /api/matches/{id}", s.handleGetMatch)
	s.mux.HandleFunc("POST /api/matches/{id}/abort", s.handleAbortMatch)
	s.mux.HandleFunc("POST /api/byok/test", s.handleBYOKTest)
	s.mux.HandleFunc("GET /api/byok/configs", s.handleListBYOKConfigs)
	s.mux.HandleFunc("POST /api/byok/configs", s.handleSaveBYOKConfig)
	s.mux.HandleFunc("DELETE /api/byok/configs/{id}", s.handleDeleteBYOKConfig)
	s.mux.HandleFunc("PUT /api/byok/seats", s.handleSaveSeatPrefs)
	s.mux.HandleFunc("POST /api/auth/wallet/challenge", s.handleWalletChallenge)
	s.mux.HandleFunc("POST /api/auth/wallet/verify", s.handleWalletVerify)
	s.mux.HandleFunc("POST /api/auth/wallet/logout", s.handleWalletLogout)
	s.mux.HandleFunc("POST /api/settings/house-provider", s.handleSetHouseProvider)
	s.mux.HandleFunc("GET /api/replays", s.handleListReplays)
	s.mux.HandleFunc("GET /api/replays/{id}", s.handleGetReplay)
	s.mux.HandleFunc("GET /api/leaderboard", s.handleLeaderboard)
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/config", s.handleConfig)

	// Admin endpoints (never linked in public UI; protected by ADMIN_TOKEN + loopback check)
	s.mux.HandleFunc("GET /admin/status", s.handleAdminStatus)
	s.mux.HandleFunc("POST /admin/kill-switch", s.handleAdminKillSwitch)
	s.mux.HandleFunc("POST /admin/seed-match", s.handleAdminSeedMatch)

	// Embedded/static SPA fallback
	s.mux.HandleFunc("/", s.handleStaticSPA)
}

func (s *Server) isHTTPS() bool {
	return strings.HasPrefix(strings.ToLower(s.cfg.PublicBaseURL), "https://")
}

// withSecurityMiddleware enforces strict CSP, HSTS, frame denial, strict CORS,
// and blocks cross-site mutating requests against session hijacking / CSRF.
func (s *Server) withSecurityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		frameAncestors := "'none'"
		hasFrameAncestor := false
		if fa := normalizeOrigin(s.cfg.FrameAncestorOrigin); fa != "" && strings.HasPrefix(fa, "https://") {
			frameAncestors = "'self' " + fa
			hasFrameAncestor = true
		} else {
			h.Set("X-Frame-Options", "DENY")
		}
		h.Set(
			"Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; media-src 'self'; connect-src 'self'; object-src 'none'; frame-ancestors "+frameAncestors+"; base-uri 'self'; form-action 'self'",
		)
		if s.isHTTPS() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}

		// Strict CORS: allow only ALLOWED_ORIGIN (no wildcard).
		origin := r.Header.Get("Origin")
		if origin != "" {
			h.Add("Vary", "Origin")
			if s.isAllowedOrigin(r, origin) {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type, Last-Event-ID, X-CSRF-Token, X-Admin-Token")
			}
			if r.Method == http.MethodOptions {
				if s.isAllowedOrigin(r, origin) {
					w.WriteHeader(http.StatusNoContent)
				} else {
					w.WriteHeader(http.StatusForbidden)
				}
				return
			}
			// Reject cross-site mutating requests outright (CSRF / session hijacking protection).
			if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete {
				if !s.isAllowedOrigin(r, origin) {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-origin mutation blocked"})
					return
				}
			}
		}

		// Reject cross-site Sec-Fetch-Site headers on mutating requests.
		// When an explicit HTTPS FRAME_ANCESTOR_ORIGIN (e.g. https://huggingface.co) is configured,
		// same-origin fetch() inside the allowed iframe sends Origin == ALLOWED_ORIGIN alongside
		// Sec-Fetch-Site: cross-site due to the cross-site parent frame. Permit ONLY when Origin is
		// present and verified by isAllowedOrigin; all other cross-site calls remain blocked.
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete {
			sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if sfs == "cross-site" && !(hasFrameAncestor && origin != "" && s.isAllowedOrigin(r, origin)) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "cross-site request blocked"})
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) isAllowedOrigin(r *http.Request, origin string) bool {
	if s.cfg.AllowedOrigin != "" && origin == s.cfg.AllowedOrigin {
		return true
	}
	// Also permit exact same-host origin (e.g. 127.0.0.1 vs localhost during local testing).
	if r.Host != "" {
		if origin == "http://"+r.Host || origin == "https://"+r.Host {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func randomHex128() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Server) signSession(sid, ipHash string) string {
	mac := hmac.New(sha256.New, s.hmacKey)
	mac.Write([]byte("sid|" + sid + "|" + ipHash))
	sig := hex.EncodeToString(mac.Sum(nil))[:32]
	return sid + "." + sig
}

func (s *Server) csrfTokenFor(sid string) string {
	mac := hmac.New(sha256.New, s.hmacKey)
	mac.Write([]byte("csrf|" + sid))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

// readVisitorID verifies the HMAC-signed session cookie bound to the client IP hash,
// defending against cookie forgery and session hijacking.
func (s *Server) readVisitorID(r *http.Request) string {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	raw := strings.TrimSpace(c.Value)
	sid, sig, ok := strings.Cut(raw, ".")
	if !ok || len(sid) != 32 || len(sig) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(sid); err != nil {
		return ""
	}
	expected := s.signSession(sid, s.hashClientIP(r))
	if subtle.ConstantTimeCompare([]byte(raw), []byte(expected)) != 1 {
		return ""
	}
	return sid
}

func (s *Server) ensureSession(w http.ResponseWriter, r *http.Request) string {
	if sid := s.readVisitorID(r); sid != "" {
		return sid
	}
	newSID := randomHex128()
	s.setSessionCookie(w, r, newSID)
	return newSID
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, sid string) {
	signed := s.signSession(sid, s.hashClientIP(r))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    signed,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   86400 * 7,
	})
}

// verifyCSRF enforces the per-session anti-CSRF token when a signed session cookie is present.
func (s *Server) verifyCSRF(r *http.Request, sid string) bool {
	if sid == "" {
		return true // New visitors without an existing session cookie are protected by Origin/Sec-Fetch-Site
	}
	provided := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
	if provided == "" {
		// Allow direct CLI/test callers without browser Origin header only if no Origin & no Sec-Fetch-Mode
		if r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Mode") == "" {
			return true
		}
		return false
	}
	expected := s.csrfTokenFor(sid)
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

// clientIP extracts the effective client IP safely.
// Forwarding headers (X-Forwarded-For, X-Real-IP) are trusted ONLY when RemoteAddr is a
// loopback reverse proxy (e.g. local Caddy/Nginx) or, when trustProxy is explicitly enabled,
// a private cloud proxy IP (e.g. Hugging Face Spaces edge). X-Forwarded-For is walked
// right-to-left so callers cannot spoof rate limits by prepending forged addresses.
func clientIP(r *http.Request) string {
	return clientIPWithTrust(r, false)
}

func clientIPWithTrust(r *http.Request, trustPrivateProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.TrimSpace(host)
	ip := net.ParseIP(host)
	isTrustedProxy := ip != nil && (ip.IsLoopback() || (trustPrivateProxy && ip.IsPrivate()))
	if isTrustedProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				if parsed := net.ParseIP(candidate); parsed != nil {
					isInternal := parsed.IsLoopback() || (trustPrivateProxy && parsed.IsPrivate())
					if !isInternal || i == 0 {
						return parsed.String()
					}
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if parsed := net.ParseIP(xri); parsed != nil {
				return parsed.String()
			}
		}
	}
	if ip != nil {
		return ip.String()
	}
	return host
}

func (s *Server) hashClientIP(r *http.Request) string {
	mac := hmac.New(sha256.New, s.hmacKey)
	mac.Write([]byte("ip|" + clientIPWithTrust(r, s.cfg.TrustProxy)))
	return hex.EncodeToString(mac.Sum(nil))
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	return ip != nil && ip.IsLoopback()
}

// isDirectLoopback verifies the request originated directly from loopback and was NOT
// proxied from an external internet visitor through a local Caddy/Nginx reverse proxy.
func isDirectLoopback(r *http.Request) bool {
	if !isLoopbackRemote(r.RemoteAddr) {
		return false
	}
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("Forwarded") != "" {
		ip := net.ParseIP(clientIP(r))
		return ip != nil && ip.IsLoopback()
	}
	return true
}

// --- Public REST Handlers ---

func (s *Server) handleRoster(w http.ResponseWriter, r *http.Request) {
	board := s.getLeaderboardCached(r.Context())
	statsMap := make(map[string]LeaderboardRow, len(board.SharpestNose))
	for _, row := range board.SharpestNose {
		if row.Source == "house" {
			statsMap[strings.ToLower(row.ModelLabel)] = row
		}
	}

	type rosterItem struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		Slug      string `json:"slug"`
		Provider  string `json:"provider"`
		Tier      string `json:"tier"`
		PriceNote string `json:"priceNote,omitempty"`
		MaxTokens int    `json:"maxTokens"`
		Games     int    `json:"games"`
		WinRate   int    `json:"winRate"`
		Ranked    bool   `json:"ranked"`
	}

	hp := s.activeHouseProvider()
	models := s.bundle.HouseModelsForProvider(hp)
	out := make([]rosterItem, 0, len(models))
	for _, a := range models {
		st := statsMap[strings.ToLower(a.Label)]
		out = append(out, rosterItem{
			ID:        a.ID,
			Label:     a.Label,
			Slug:      a.Slug,
			Provider:  a.Provider,
			Tier:      a.Tier,
			PriceNote: a.PriceNote,
			MaxTokens: a.MaxTokens,
			Games:     st.Games,
			WinRate:   st.Rate,
			Ranked:    st.Ranked,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"houseProvider": hp,
		"models":        out,
		"agents":        out, // Backwards-compatible alias
	})
}

type seatRequestPayload struct {
	Source       string `json:"source"`                 // "house" | "byok"
	AgentID      string `json:"agentId"`                // House model ID when source == "house"
	BYOKConfigID string `json:"byokConfigId,omitempty"` // Saved encrypted BYOK config ID for authenticated wallet
	Provider     string `json:"provider"`               // BYOK provider id
	ModelID      string `json:"modelId"`                // BYOK model slug
	ModelLabel   string `json:"modelLabel,omitempty"`
	APIKey       string `json:"apiKey,omitempty"` // Ephemeral in-memory only; never logged/stored/returned
	CustomModel  bool   `json:"customModel,omitempty"`
}

type createMatchPayload struct {
	Mode         string               `json:"mode"`
	Seats        []seatRequestPayload `json:"seats,omitempty"`
	SeatAgentIDs []string             `json:"seatAgentIds,omitempty"`
	Detective    bool                 `json:"detective"`
}

func (s *Server) suggestReplayID(ctx context.Context, mode string) string {
	if s.store != nil {
		replays, err := s.store.ListReplaysByStatus(ctx, mode, "settled", 1)
		if err == nil && len(replays) > 0 {
			return replays[0].MatchID
		}
		replays, err = s.store.ListReplaysByStatus(ctx, "", "settled", 1)
		if err == nil && len(replays) > 0 {
			return replays[0].MatchID
		}
	}
	chainReplays := s.listOnChainReplays(ctx)
	for _, r := range chainReplays {
		if mode == "" || r.Mode == mode {
			return r.MatchID
		}
	}
	if len(chainReplays) > 0 {
		return chainReplays[0].MatchID
	}
	return ""
}

func (s *Server) handleCreateMatch(w http.ResponseWriter, r *http.Request) {
	existingSID := s.readVisitorID(r)
	if !s.verifyCSRF(r, existingSID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid session token; refresh the page and retry"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var req createMatchPayload
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON request body"})
		return
	}

	if req.Mode != engine.ModeKnowing && req.Mode != engine.ModeChaos {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode must be 'knowing' or 'chaos'"})
		return
	}

	hp := s.activeHouseProvider()
	walletAddr := s.authenticatedWallet(r)
	var seatConfigs [4]engine.SeatConfig
	var hasHouseSeat bool

	wipeSeatKeys := func() {
		for i := 0; i < 4; i++ {
			seatConfigs[i].APIKey = ""
		}
	}

	if len(req.Seats) > 0 {
		if len(req.Seats) != 4 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "seats must contain exactly 4 entries"})
			return
		}
		for i, sp := range req.Seats {
			src := strings.ToLower(strings.TrimSpace(sp.Source))
			if src == "" {
				src = "house"
			}
			if src == "byok" {
				cfgID := strings.TrimSpace(sp.BYOKConfigID)
				if cfgID != "" {
					rec, plainKey, err := s.resolvePlayerBYOKKey(r, walletAddr, cfgID)
					if err != nil {
						wipeSeatKeys()
						status := http.StatusBadRequest
						if walletAddr == "" {
							status = http.StatusUnauthorized
						}
						writeJSON(w, status, map[string]any{"error": fmt.Sprintf("seat %d: %s", i+1, err.Error())})
						return
					}
					prov, ok := s.bundle.BYOKProvider(rec.Provider)
					if !ok {
						wipeSeatKeys()
						writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d: unsupported BYOK provider", i+1)})
						return
					}
					seatConfigs[i] = engine.SeatConfig{
						Source:      "byok",
						Provider:    prov.ID,
						ModelID:     rec.ModelID,
						ModelLabel:  rec.ModelLabel,
						APIKey:      plainKey,
						CustomModel: rec.CustomModel,
					}
					continue
				}
				prov, ok := s.bundle.BYOKProvider(sp.Provider)
				if !ok {
					wipeSeatKeys()
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d: unsupported BYOK provider", i+1)})
					return
				}
				modelID := strings.TrimSpace(sp.ModelID)
				if modelID == "" || len(modelID) > 128 || strings.ContainsAny(modelID, " \t\r\n") {
					wipeSeatKeys()
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d: invalid BYOK model ID", i+1)})
					return
				}
				if strings.TrimSpace(sp.APIKey) == "" {
					wipeSeatKeys()
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d: BYOK API key is required", i+1)})
					return
				}
				seatConfigs[i] = engine.SeatConfig{
					Source:      "byok",
					Provider:    prov.ID,
					ModelID:     modelID,
					ModelLabel:  strings.TrimSpace(sp.ModelLabel),
					APIKey:      strings.TrimSpace(sp.APIKey),
					CustomModel: sp.CustomModel,
				}
			} else if src == "house" {
				hasHouseSeat = true
				aid := strings.TrimSpace(sp.AgentID)
				spec, ok := s.bundle.HouseModelForProvider(hp, aid)
				if !ok {
					spec, ok = s.bundle.AgentByID(aid)
				}
				if !ok {
					wipeSeatKeys()
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d: unknown house model id %q", i+1, aid)})
					return
				}
				seatConfigs[i] = engine.SeatConfig{
					Source:   "house",
					AgentID:  spec.ID,
					Provider: spec.Provider,
					ModelID:  spec.Slug,
				}
			} else {
				wipeSeatKeys()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d: source must be 'house' or 'byok'", i+1)})
				return
			}
		}
	} else {
		// Backwards-compatible house-only payload
		if len(req.SeatAgentIDs) != 4 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "seats or seatAgentIds must contain exactly 4 entries"})
			return
		}
		hasHouseSeat = true
		for i, id := range req.SeatAgentIDs {
			spec, ok := s.bundle.HouseModelForProvider(hp, id)
			if !ok {
				spec, ok = s.bundle.AgentByID(id)
			}
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unknown agent id: %s", id)})
				return
			}
			seatConfigs[i] = engine.SeatConfig{
				Source:   "house",
				AgentID:  spec.ID,
				Provider: spec.Provider,
				ModelID:  spec.Slug,
			}
		}
	}

	deny429 := func(reasonWithReplay, reasonWithoutReplay string) {
		wipeSeatKeys()
		suggestion := s.suggestReplayID(r.Context(), req.Mode)
		reason := reasonWithReplay
		if suggestion == "" {
			reason = reasonWithoutReplay
		}
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"reason":           reason,
			"replaySuggestion": suggestion,
		})
	}

	// 1. Kill switch
	if s.killSwitch.Load() {
		deny429(
			"Live deals are paused for a breather. Watch a featured replay while the barkeep polishes the mugs.",
			"Live deals are paused for a breather. Please check back shortly while the barkeep polishes the mugs.",
		)
		return
	}

	// 2. Live Gno chain readiness check (required for all live matches, both House and BYOK)
	if !s.isChainReady() {
		wipeSeatKeys()
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"code":    "chain_unavailable",
			"chainId": s.cfg.GnoChainID,
			"error":   fmt.Sprintf("Gno.land (%s) RPC is currently unreachable. Retrying live chain connection in the background...", s.cfg.GnoChainID),
		})
		return
	}

	// 3. House LLM readiness check (ONLY required when at least one seat uses a House model!)
	// 4-seat BYOK matches remain live even when no server house API key is configured.
	if hasHouseSeat {
		missingProv := ""
		for _, sc := range seatConfigs {
			if sc.Source != "house" {
				continue
			}
			p := strings.ToLower(strings.TrimSpace(sc.Provider))
			if p == "" {
				p = hp
			}
			if !s.isHouseProviderReady(p) {
				missingProv = p
				break
			}
		}
		if missingProv != "" {
			wipeSeatKeys()
			envVar := "GROQ_API_KEY"
			altProvider := "OpenRouter"
			altEnvVar := "OPENROUTER_API_KEY"
			if missingProv == "openrouter" {
				envVar = "OPENROUTER_API_KEY"
				altProvider = "Groq"
				altEnvVar = "GROQ_API_KEY"
			}
			msg := fmt.Sprintf(
				"House %s API key is not configured on the server. Set %s (or switch House Provider to %s in Settings and set %s), or configure BYOK keys for all 4 seats to deal a live match.",
				strings.ToUpper(missingProv), envVar, altProvider, altEnvVar,
			)
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"code":          "house_key_missing",
				"houseProvider": missingProv,
				"error":         msg,
			})
			return
		}
	}

	// 3. Concurrency cap
	if s.hub.activeCount() >= s.cfg.MaxConcurrentMatches {
		deny429(
			"All tavern tables are currently full. Watch a featured replay or try again in a minute!",
			"All tavern tables are currently full. Please try again in a minute.",
		)
		return
	}

	// 4. Budget caps & match-rate caps
	now := time.Now()
	dayAgo := now.Add(-24 * time.Hour).Unix()
	hourAgo := now.Add(-1 * time.Hour).Unix()
	ipHash := s.hashClientIP(r)

	if s.store != nil {
		if hasHouseSeat {
			dailySpend, err := s.store.SpendSince(r.Context(), dayAgo)
			if err == nil && s.cfg.DailyBudgetUSD > 0 && dailySpend >= s.cfg.DailyBudgetUSD {
				deny429(
					"Today's tavern house budget is spent. Try a BYOK match or watch a featured on-chain replay!",
					"Today's tavern house budget is spent. Try a BYOK match or check back tomorrow.",
				)
				return
			}
			totalSpend, err := s.store.TotalSpend(r.Context())
			if err == nil && s.cfg.TotalBudgetUSD > 0 && totalSpend >= s.cfg.TotalBudgetUSD {
				deny429(
					"The hackathon house budget is complete. Try BYOK seats or explore our featured on-chain replays!",
					"The hackathon house budget is complete. Try BYOK seats to keep dealing live.",
				)
				return
			}
		}

		globalToday, err := s.store.CountMatchesSince(r.Context(), dayAgo)
		if err == nil && s.cfg.MaxMatchesPerDayGlobal > 0 && globalToday >= s.cfg.MaxMatchesPerDayGlobal {
			deny429(
				"The tavern reached its daily deal cap. Watch a featured replay!",
				"The tavern reached its daily deal cap. Please check back tomorrow.",
			)
			return
		}

		visitorHourly, err := s.store.CountVisitorMatchesSince(r.Context(), existingSID, ipHash, hourAgo)
		if err == nil && s.cfg.MaxMatchesPerVisitorHour > 0 && visitorHourly >= s.cfg.MaxMatchesPerVisitorHour {
			deny429(
				"You have dealt enough rounds this hour. Watch a replay while the deck cools down!",
				"You have dealt enough rounds this hour. Please wait a bit while the deck cools down.",
			)
			return
		}
	}

	// 5. Pre-deal agent availability & credit check (when supported by live LLM client)
	// so out-of-credit, rate-limited, or unavailable seats fail fast BEFORE burning GNOT on-chain.
	if checker, ok := s.llmControl.(seatAvailabilityChecker); ok {
		assignments := s.seatConfigsToAssignments(hp, seatConfigs)
		statuses := checker.CheckSeats(r.Context(), assignments, true)
		for i := 0; i < 4; i++ {
			assignments[i].APIKey = ""
		}
		if summary, allOK := summarizeSeatAvailability(statuses); !allOK {
			wipeSeatKeys()
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"code":         "agent_unavailable",
				"error":        summary,
				"allAvailable": false,
				"seats":        statuses[:],
			})
			return
		}
	}

	// Atomically reserve a live match slot under the hub lock so concurrent requests cannot race past MaxConcurrentMatches.
	newSID := randomHex128()
	matchID := randomHex128()
	matchCtx, cancel := context.WithCancel(context.Background())
	active := s.hub.tryRegister(s.cfg.MaxConcurrentMatches, matchID, req.Mode, req.Detective, newSID, cancel)
	if active == nil {
		cancel()
		deny429(
			"All tavern tables are currently full. Watch a featured replay or try again in a minute!",
			"All tavern tables are currently full. Please try again in a minute.",
		)
		return
	}

	// Rotate signed 128-bit session token on match creation (anti-fixation / hijacking)
	// while preserving any authenticated Adena wallet session bound to existingSID.
	s.migrateWalletSession(r.Context(), existingSID, newSID)
	s.setSessionCookie(w, r, newSID)

	go func(seatsCopy [4]engine.SeatConfig) {
		defer cancel()
		defer func() {
			for i := 0; i < 4; i++ {
				seatsCopy[i].APIKey = ""
			}
			time.AfterFunc(2*time.Minute, func() {
				s.hub.remove(matchID)
			})
		}()

		outcome, err := s.engine.RunMatch(matchCtx, engine.MatchRequest{
			MatchID:        matchID,
			Mode:           req.Mode,
			HouseProvider:  hp,
			Seats:          seatsCopy,
			HasSeatSpecs:   true,
			Detective:      req.Detective,
			VisitorID:      newSID,
			IPHash:         ipHash,
			ForcedImposter: -1,
		}, func(ev engine.Event) {
			active.publish(ev)
		})

		if err != nil {
			s.logger.Warn("live match ended with error", "match_id", matchID, "err", err)
			active.ensureAbortedEvent(engine.FriendlyAbortReason("", s.cfg.GnoChainID, err))
			active.finish("aborted")
			return
		}
		s.logger.Info("live match settled",
			"match_id", matchID,
			"table_id", outcome.TableID,
			"insiders_win", outcome.InsidersWin,
			"tx_count", outcome.TxCount,
			"total_gas_used", outcome.TotalGasUsed,
		)
		s.boardCache.invalidate()
	s.replayCache.invalidate()
		active.finish("settled")
	}(seatConfigs)

	writeJSON(w, http.StatusCreated, map[string]any{
		"matchId":   matchID,
		"csrfToken": s.csrfTokenFor(newSID),
	})
}

// handleBYOKTest verifies connectivity to one of the 7 official BYOK providers and model ID
// before allowing a custom model to be saved. Keys are never logged, stored, or echoed back.
func (s *Server) handleBYOKTest(w http.ResponseWriter, r *http.Request) {
	sid := s.readVisitorID(r)
	if !s.verifyCSRF(r, sid) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "invalid session token; refresh and retry"})
		return
	}

	ipHash := s.hashClientIP(r)
	if !s.byokTestLimiter.allow(ipHash, maxBYOKTestsPerHr, time.Hour) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "Too many connection tests this hour. Please wait a bit."})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var body struct {
		ConfigID string `json:"configId"`
		Provider string `json:"provider"`
		APIKey   string `json:"apiKey"`
		ModelID  string `json:"modelId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
		return
	}
	defer func() { body.APIKey = "" }()

	providerID := strings.TrimSpace(body.Provider)
	apiKey := strings.TrimSpace(body.APIKey)
	modelID := strings.TrimSpace(body.ModelID)

	if apiKey == "" && strings.TrimSpace(body.ConfigID) != "" {
		walletAddr := s.authenticatedWallet(r)
		rec, plainKey, err := s.resolvePlayerBYOKKey(r, walletAddr, strings.TrimSpace(body.ConfigID))
		if err != nil {
			status := http.StatusBadRequest
			if walletAddr == "" {
				status = http.StatusUnauthorized
			}
			writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if providerID == "" {
			providerID = rec.Provider
		} else if !strings.EqualFold(providerID, rec.Provider) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Saved key belongs to a different provider; enter a new key for this provider."})
			return
		}
		apiKey = plainKey
		if modelID == "" {
			modelID = rec.ModelID
		}
	}

	if _, ok := s.bundle.BYOKProvider(providerID); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Unsupported provider."})
		return
	}
	if apiKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "API key is required."})
		return
	}
	if modelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Model ID is required."})
		return
	}

	if s.llmControl == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "LLM connection tester is not initialized."})
		return
	}

	res := s.llmControl.TestConnection(r.Context(), providerID, apiKey, modelID)
	apiKey = ""
	if !res.OK {
		writeJSON(w, http.StatusOK, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type seatAvailabilityChecker interface {
	CheckSeats(ctx context.Context, seats [4]engine.SeatAssignment, liveProbe bool) [4]engine.SeatAvailability
}

func (s *Server) seatConfigsToAssignments(hp string, configs [4]engine.SeatConfig) [4]engine.SeatAssignment {
	var out [4]engine.SeatAssignment
	for i := 0; i < 4; i++ {
		sc := configs[i]
		if sc.Source == "byok" {
			lbl := strings.TrimSpace(sc.ModelLabel)
			if lbl == "" {
				lbl = s.bundle.BYOKModelLabel(sc.Provider, sc.ModelID)
			}
			out[i] = engine.SeatAssignment{
				Idx:       i,
				Label:     lbl,
				Source:    "byok",
				Provider:  sc.Provider,
				ModelSlug: sc.ModelID,
				APIKey:    sc.APIKey,
			}
		} else {
			spec, ok := s.bundle.HouseModelForProvider(hp, sc.AgentID)
			if !ok {
				spec, _ = s.bundle.AgentByID(sc.AgentID)
			}
			prov := strings.TrimSpace(spec.Provider)
			if prov == "" {
				prov = hp
			}
			slug := strings.TrimSpace(spec.Slug)
			if slug == "" {
				slug = strings.TrimSpace(sc.ModelID)
			}
			lbl := spec.Label
			if lbl == "" {
				lbl = sc.AgentID
			}
			out[i] = engine.SeatAssignment{
				Idx:       i,
				AgentID:   spec.ID,
				Label:     lbl,
				Source:    "house",
				Provider:  prov,
				ModelSlug: slug,
			}
		}
	}
	return out
}

func summarizeSeatAvailability(statuses [4]engine.SeatAvailability) (string, bool) {
	var parts []string
	for i := 0; i < 4; i++ {
		st := statuses[i]
		if st.Available {
			continue
		}
		lbl := st.Label
		if lbl == "" {
			lbl = st.ModelID
		}
		if lbl == "" {
			lbl = "Unconfigured model"
		}
		reason := st.Reason
		if reason == "" {
			reason = st.Status
		}
		parts = append(parts, fmt.Sprintf("Seat %d (%s): %s", i+1, lbl, reason))
	}
	if len(parts) == 0 {
		return "All 4 agents are available and ready.", true
	}
	return strings.Join(parts, " | "), false
}

// handleCheckSeats checks provider auth, credits, and model availability for all 4 configured seats
// without ever logging, persisting, or returning API keys.
func (s *Server) handleCheckSeats(w http.ResponseWriter, r *http.Request) {
	sid := s.readVisitorID(r)
	if !s.verifyCSRF(r, sid) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "invalid session token; refresh the page and retry"})
		return
	}
	ipKey := s.hashClientIP(r)
	if !s.seatCheckLimiter.allow(ipKey, 30, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "Too many availability checks. Wait a moment and try again."})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var body struct {
		Seats     []seatRequestPayload `json:"seats"`
		LiveProbe bool                 `json:"liveProbe"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
		return
	}
	if len(body.Seats) != 4 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "seats must contain exactly 4 entries"})
		return
	}

	hp := s.activeHouseProvider()
	walletAddr := s.authenticatedWallet(r)
	var assignments [4]engine.SeatAssignment
	var preErrors [4]*engine.SeatAvailability
	defer func() {
		for i := 0; i < 4; i++ {
			assignments[i].APIKey = ""
			body.Seats[i].APIKey = ""
		}
	}()

	nowUnix := time.Now().Unix()
	for i, sp := range body.Seats {
		src := strings.ToLower(strings.TrimSpace(sp.Source))
		if src == "" {
			src = "house"
		}
		if src == "byok" {
			cfgID := strings.TrimSpace(sp.BYOKConfigID)
			if cfgID != "" {
				rec, plainKey, err := s.resolvePlayerBYOKKey(r, walletAddr, cfgID)
				if err != nil {
					preErrors[i] = &engine.SeatAvailability{
						SeatIdx:   i,
						Label:     strings.TrimSpace(sp.ModelLabel),
						Provider:  strings.TrimSpace(sp.Provider),
						ModelID:   strings.TrimSpace(sp.ModelID),
						Source:    "byok",
						Status:    engine.AgentStatusAuthError,
						Available: false,
						Reason:    err.Error(),
						CheckedAt: nowUnix,
					}
					continue
				}
				assignments[i] = engine.SeatAssignment{
					Idx:       i,
					Label:     rec.ModelLabel,
					Source:    "byok",
					Provider:  rec.Provider,
					ModelSlug: rec.ModelID,
					APIKey:    plainKey,
				}
				continue
			}
			prov, ok := s.bundle.BYOKProvider(sp.Provider)
			if !ok {
				preErrors[i] = &engine.SeatAvailability{
					SeatIdx:   i,
					Provider:  strings.TrimSpace(sp.Provider),
					Source:    "byok",
					Status:    engine.AgentStatusUnavailable,
					Available: false,
					Reason:    "Unsupported BYOK provider.",
					CheckedAt: nowUnix,
				}
				continue
			}
			lbl := strings.TrimSpace(sp.ModelLabel)
			if lbl == "" {
				lbl = s.bundle.BYOKModelLabel(prov.ID, sp.ModelID)
			}
			assignments[i] = engine.SeatAssignment{
				Idx:       i,
				Label:     lbl,
				Source:    "byok",
				Provider:  prov.ID,
				ModelSlug: strings.TrimSpace(sp.ModelID),
				APIKey:    strings.TrimSpace(sp.APIKey),
			}
		} else {
			aid := strings.TrimSpace(sp.AgentID)
			spec, ok := s.bundle.HouseModelForProvider(hp, aid)
			if !ok {
				spec, ok = s.bundle.AgentByID(aid)
			}
			if !ok {
				preErrors[i] = &engine.SeatAvailability{
					SeatIdx:   i,
					AgentID:   aid,
					Source:    "house",
					Provider:  hp,
					Status:    engine.AgentStatusUnavailable,
					Available: false,
					Reason:    "Unknown house model selection.",
					CheckedAt: nowUnix,
				}
				continue
			}
			prov := spec.Provider
			if prov == "" {
				prov = hp
			}
			assignments[i] = engine.SeatAssignment{
				Idx:       i,
				AgentID:   spec.ID,
				Label:     spec.Label,
				Source:    "house",
				Provider:  prov,
				ModelSlug: spec.Slug,
			}
		}
	}

	var statuses [4]engine.SeatAvailability
	if checker, ok := s.llmControl.(seatAvailabilityChecker); ok {
		statuses = checker.CheckSeats(r.Context(), assignments, body.LiveProbe)
	} else {
		for i := 0; i < 4; i++ {
			statuses[i] = engine.SeatAvailability{
				SeatIdx:   i,
				AgentID:   assignments[i].AgentID,
				Label:     assignments[i].Label,
				Provider:  assignments[i].Provider,
				ModelID:   assignments[i].ModelSlug,
				Source:    assignments[i].Source,
				Status:    engine.AgentStatusAvailable,
				Available: true,
				CheckedAt: nowUnix,
			}
		}
	}
	for i := 0; i < 4; i++ {
		if preErrors[i] != nil {
			statuses[i] = *preErrors[i]
		}
	}

	summary, allOK := summarizeSeatAvailability(statuses)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           allOK,
		"allAvailable": allOK,
		"summary":      summary,
		"seats":        statuses[:],
	})
}

// handleSetHouseProvider switches ONLY the server's house-model provider between "groq" and "openrouter".
// Completely independent of user BYOK configurations. Allowed on localhost or with ADMIN_TOKEN.
func (s *Server) handleSetHouseProvider(w http.ResponseWriter, r *http.Request) {
	sid := s.readVisitorID(r)
	if !s.verifyCSRF(r, sid) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid session token"})
		return
	}

	authorized := isDirectLoopback(r)
	if !authorized {
		expected := strings.TrimSpace(s.cfg.AdminToken)
		provided := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
		if expected != "" && provided != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1 {
			authorized = true
		}
	}
	if !authorized {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "House provider switching requires localhost access or a valid Admin Token."})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var body struct {
		Provider string `json:"provider"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}

	target := strings.ToLower(strings.TrimSpace(body.Provider))
	if target != "groq" && target != "openrouter" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "house provider must be 'groq' or 'openrouter'"})
		return
	}

	if s.llmControl != nil {
		if err := s.llmControl.SetHouseProvider(target); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	} else {
		s.houseProvFallback.Store(target)
	}

	if s.store != nil {
		_ = s.store.SetSetting(r.Context(), settingHouseProv, target)
	}
	s.boardCache.invalidate()
	s.replayCache.invalidate()
	s.logger.Info("house model provider switched", "house_provider", target)

	houseReady := s.isActiveHouseReady()
	writeJSON(w, http.StatusOK, map[string]any{
		"houseProvider":      target,
		"houseKeyConfigured": houseReady,
		"llmReady":           houseReady,
		"houseProvidersReady": map[string]bool{
			"groq":       s.isHouseProviderReady("groq"),
			"openrouter": s.isHouseProviderReady("openrouter"),
		},
	})
}

func (s *Server) handleMatchEvents(w http.ResponseWriter, r *http.Request) {
	matchID := r.PathValue("id")
	if matchID == "" {
		http.Error(w, "missing match id", http.StatusBadRequest)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	lastIDStr := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if lastIDStr == "" {
		lastIDStr = strings.TrimSpace(r.URL.Query().Get("lastEventId"))
	}
	afterSeq := 0
	if lastIDStr != "" {
		if parsed, err := strconv.Atoi(lastIDStr); err == nil && parsed > 0 {
			afterSeq = parsed
		}
	}

	writeSSEEvent := func(ev engine.Event) bool {
		raw, err := json.Marshal(ev)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, string(raw)); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if active := s.hub.get(matchID); active != nil {
		backlog, ch, done, subErr := active.subscribe(afterSeq)
		if subErr != nil {
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "match stream is at viewer capacity; please retry shortly"})
			return
		}
		defer active.unsubscribe(ch)

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		for _, ev := range backlog {
			if r.Context().Err() != nil || !writeSSEEvent(ev) {
				return
			}
		}
		if done || ch == nil {
			return
		}

		ticker := time.NewTicker(sseHeartbeatEvery)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-s.shutdownCh:
				return
			case <-ticker.C:
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
					return
				}
				flusher.Flush()
			case ev, open := <-ch:
				if !open {
					return
				}
				if !writeSSEEvent(ev) {
					return
				}
			}
		}
	}

	if s.store == nil {
		http.NotFound(w, r)
		return
	}
	rec, err := s.store.GetMatch(r.Context(), matchID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	events, err := s.store.GetEvents(r.Context(), matchID, afterSeq)
	if err != nil {
		http.Error(w, "failed to load events", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	hideSpoilers := rec.Detective && rec.Status == "running"
	for _, ev := range events {
		if r.Context().Err() != nil {
			return
		}
		if hideSpoilers && isSpoilerEvent(ev.Type) {
			continue
		}
		if !writeSSEEvent(engine.Event{
			Seq:     ev.Seq,
			T:       ev.T,
			Type:    ev.Type,
			Payload: ev.Payload,
		}) {
			return
		}
	}
}

func (s *Server) handleGetMatch(w http.ResponseWriter, r *http.Request) {
	matchID := r.PathValue("id")
	if active := s.hub.get(matchID); active != nil {
		status, events := active.visibleSnapshot()
		writeJSON(w, http.StatusOK, map[string]any{
			"matchId":   matchID,
			"mode":      active.mode,
			"detective": active.detective,
			"status":    status,
			"events":    events,
		})
		return
	}

	if s.store == nil {
		http.NotFound(w, r)
		return
	}
	rec, err := s.store.GetMatch(r.Context(), matchID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "database read failed"})
		return
	}
	events, err := s.store.GetEvents(r.Context(), matchID, 0)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "event read failed"})
		return
	}
	hideSpoilers := rec.Detective && rec.Status == "running"
	out := make([]store.StoredEvent, 0, len(events))
	for _, ev := range events {
		if hideSpoilers && isSpoilerEvent(ev.Type) {
			continue
		}
		out = append(out, ev)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"matchId":   rec.MatchID,
		"tableId":   rec.TableID,
		"mode":      rec.Mode,
		"detective": rec.Detective,
		"status":    rec.Status,
		"events":    out,
	})
}

// handleAbortMatch allows ONLY the signed session that created a match to stop it early.
func (s *Server) handleAbortMatch(w http.ResponseWriter, r *http.Request) {
	matchID := r.PathValue("id")
	active := s.hub.get(matchID)
	if active == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "match not running"})
		return
	}
	sid := s.readVisitorID(r)
	if sid == "" || !s.verifyCSRF(r, sid) || subtle.ConstantTimeCompare([]byte(sid), []byte(active.creatorVisitorID)) != 1 {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "only the creating session can abort this match"})
		return
	}
	active.cancel()
	writeJSON(w, http.StatusOK, map[string]any{"status": "aborting", "matchId": matchID})
}

func (s *Server) handleListReplays(w http.ResponseWriter, r *http.Request) {
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	switch statusFilter {
	case "settled", "finished", "aborted", "all", "":
	default:
		statusFilter = "all"
	}
	limit := 20
	if lStr := strings.TrimSpace(r.URL.Query().Get("limit")); lStr != "" {
		if parsed, err := strconv.Atoi(lStr); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}
	var records []store.MatchRecord
	if s.store != nil {
		var err error
		records, err = s.store.ListReplaysByStatus(r.Context(), mode, statusFilter, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list replays"})
			return
		}
	}
	if statusFilter != "aborted" {
		chainRecords := s.listOnChainReplays(r.Context())
		records = mergeOnChainReplays(records, chainRecords, mode, statusFilter, limit)
	}
	if records == nil {
		records = []store.MatchRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"replays": records})
}

func (s *Server) handleGetReplay(w http.ResponseWriter, r *http.Request) {
	matchID := r.PathValue("id")
	if s.store != nil {
		rec, err := s.store.GetMatch(r.Context(), matchID)
		if err == nil {
			if rec.Status != "settled" && rec.Status != "aborted" {
				writeJSON(w, http.StatusConflict, map[string]any{"error": "replay available once match finishes"})
				return
			}
			events, evErr := s.store.GetEvents(r.Context(), matchID, 0)
			if evErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load replay events"})
				return
			}
			if events == nil {
				events = []store.StoredEvent{}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"match":  rec,
				"events": events,
			})
			return
		}
	}
	if rec, events, ok := s.getOnChainReplay(r.Context(), matchID); ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"match":  rec,
			"events": events,
		})
		return
	}
	http.NotFound(w, r)
}

func (s *Server) getLeaderboardCached(ctx context.Context) LeaderboardResponse {
	if cp, ok := s.boardCache.getFresh(boardCacheTTL); ok {
		return cp
	}

	realmURL := s.cfg.GnoGnowebURL
	if s.chainQuery != nil {
		realmURL = s.chainQuery.RealmURL()
	}

	if !s.isChainReady() {
		return buildLeaderboardResponse(
			s.bundle,
			s.activeHouseProvider(),
			nil,
			nil,
			realmURL,
			s.cfg.GnoRealmPath,
			s.cfg.GnoChainID,
			"empty",
		)
	}

	// Singleflight refresh lock prevents thousands of concurrent visitors from stampeding the Gno RPC on TTL expiry.
	s.boardCache.fetchMu.Lock()
	defer s.boardCache.fetchMu.Unlock()

	if cp, ok := s.boardCache.getFresh(boardCacheTTL); ok {
		return cp
	}

	var modelStats []OnChainAgentStats
	var persStats []OnChainPersonalityStats
	source := "empty"

	if s.chainQuery != nil && s.isChainReady() {
		qctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()

		// Prefer GetModelLeaderboard() so House and BYOK models appear under their display label|source.
		if rawM, err := s.chainQuery.EvalJSON(qctx, "GetModelLeaderboard()"); err == nil {
			if parsed, perr := ParseAgentStatsAminoJSON(rawM); perr == nil {
				modelStats = parsed
				source = "on-chain"
			}
		} else if rawA, err2 := s.chainQuery.EvalJSON(qctx, "GetLeaderboard()"); err2 == nil {
			if parsed, perr := ParseAgentStatsAminoJSON(rawA); perr == nil {
				modelStats = parsed
				source = "on-chain"
			}
		}
		if rawP, err := s.chainQuery.EvalJSON(qctx, "GetPersonalityLeaderboard()"); err == nil {
			if parsed, perr := ParsePersonalityStatsAminoJSON(rawP); perr == nil {
				persStats = parsed
			}
		}
	}

	if source != "on-chain" {
		if stale, ok := s.boardCache.getStale(); ok {
			stale.Source = "cached"
			return stale
		}
	}

	res := buildLeaderboardResponse(
		s.bundle,
		s.activeHouseProvider(),
		modelStats,
		persStats,
		realmURL,
		s.cfg.GnoRealmPath,
		s.cfg.GnoChainID,
		source,
	)
	if s.isChainReady() {
		s.boardCache.store(res)
	}
	return res
}

func (s *Server) handleLeaderboard(w http.ResponseWriter, r *http.Request) {
	board := s.getLeaderboardCached(r.Context())
	writeJSON(w, http.StatusOK, board)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dailyRem := s.cfg.DailyBudgetUSD
	totalRem := s.cfg.TotalBudgetUSD
	if s.store != nil {
		dayAgo := time.Now().Add(-24 * time.Hour).Unix()
		if ds, err := s.store.SpendSince(r.Context(), dayAgo); err == nil {
			dailyRem = maxFloat(0, s.cfg.DailyBudgetUSD-ds)
		}
		if ts, err := s.store.TotalSpend(r.Context()); err == nil {
			totalRem = maxFloat(0, s.cfg.TotalBudgetUSD-ts)
		}
	}
	hp := s.activeHouseProvider()
	houseReady := s.isActiveHouseReady()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                  "ok",
		"live":                    true,
		"chainId":                 s.cfg.GnoChainID,
		"realmPath":               s.cfg.GnoRealmPath,
		"chainReady":              s.isChainReady(),
		"houseProvider":           hp,
		"houseKeyConfigured":      houseReady,
		"llmReady":                houseReady,
		"killSwitch":              s.killSwitch.Load(),
		"activeMatches":           s.hub.activeCount(),
		"dailyBudgetRemainingUsd": dailyRem,
		"totalBudgetRemainingUsd": totalRem,
		"uptimeSeconds":           int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	sid := s.ensureSession(w, r)

	realmURL := s.cfg.GnoGnowebURL
	if s.chainQuery != nil {
		realmURL = s.chainQuery.RealmURL()
	}

	type publicBYOKProvider struct {
		ID                  string                    `json:"id"`
		Name                string                    `json:"name"`
		KeyPlaceholder      string                    `json:"keyPlaceholder"`
		SupportsCustomModel bool                      `json:"supportsCustomModel"`
		Models              []content.BYOKModelOption `json:"models"`
	}
	byokList := make([]publicBYOKProvider, 0, len(s.bundle.BYOKProviders))
	for _, p := range s.bundle.BYOKProviders {
		byokList = append(byokList, publicBYOKProvider{
			ID:                  p.ID,
			Name:                p.Name,
			KeyPlaceholder:      p.KeyPlaceholder,
			SupportsCustomModel: p.SupportsCustomModel,
			Models:              p.Models,
		})
	}

	hp := s.activeHouseProvider()
	houseReady := s.isActiveHouseReady()
	walletAddr := ""
	if s.store != nil {
		if a, err := s.store.GetWalletSession(r.Context(), sid); err == nil {
			walletAddr = a
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"live":                   true,
		"realmPath":              s.cfg.GnoRealmPath,
		"realmUrl":               realmURL,
		"chainId":                s.cfg.GnoChainID,
		"chainReady":             s.isChainReady(),
		"gnowebUrl":              s.cfg.GnoGnowebURL,
		"explorerUrl":            s.cfg.GnoExplorerURL,
		"houseProvider":          hp,
		"houseKeyConfigured":     houseReady,
		"houseProvidersReady":    map[string]bool{"groq": s.isHouseProviderReady("groq"), "openrouter": s.isHouseProviderReady("openrouter")},
		"canSwitchHouseProvider": isDirectLoopback(r),
		"llmReady":               houseReady,
		"killSwitch":             s.killSwitch.Load(),
		"csrfToken":              s.csrfTokenFor(sid),
		"walletAuth": map[string]any{
			"provider":      "adena",
			"authenticated": walletAddr != "",
			"walletAddress": walletAddr,
		},
		"personalities": s.bundle.Personalities,
		"byokProviders": byokList,
		"narrator":      s.bundle.Narrator,
	})
}

// --- Admin Endpoints (localhost + constant-time ADMIN_TOKEN) ---

func (s *Server) authorizeAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !isDirectLoopback(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin endpoints are localhost-only"})
		return false
	}
	expected := strings.TrimSpace(s.cfg.AdminToken)
	if expected == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin token not configured"})
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
	if provided == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(auth, "Bearer ") {
			provided = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return false
	}
	return true
}

func (s *Server) handleAdminStatus(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(w, r) {
		return
	}
	var dailySpend, totalSpend float64
	var matches24h int
	if s.store != nil {
		dayAgo := time.Now().Add(-24 * time.Hour).Unix()
		dailySpend, _ = s.store.SpendSince(r.Context(), dayAgo)
		totalSpend, _ = s.store.TotalSpend(r.Context())
		matches24h, _ = s.store.CountMatchesSince(r.Context(), dayAgo)
	}
	houseReady := s.isActiveHouseReady()
	writeJSON(w, http.StatusOK, map[string]any{
		"live":               true,
		"killSwitch":         s.killSwitch.Load(),
		"activeMatches":      s.hub.activeCount(),
		"matchesLast24h":     matches24h,
		"dailySpendUsd":      dailySpend,
		"dailyBudgetUsd":     s.cfg.DailyBudgetUSD,
		"totalSpendUsd":      totalSpend,
		"totalBudgetUsd":     s.cfg.TotalBudgetUSD,
		"houseProvider":      s.activeHouseProvider(),
		"houseKeyConfigured": houseReady,
		"llmReady":           houseReady,
		"chainReady":         s.isChainReady(),
		"chainId":            s.cfg.GnoChainID,
		"realmPath":          s.cfg.GnoRealmPath,
	})
}

func (s *Server) handleAdminKillSwitch(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	s.killSwitch.Store(body.Enabled)
	s.logger.Warn("admin updated kill switch", "enabled", body.Enabled)
	writeJSON(w, http.StatusOK, map[string]any{"killSwitch": body.Enabled})
}

type adminSeedPayload struct {
	Mode         string   `json:"mode"`
	SeatAgentIDs []string `json:"seatAgentIds"`
	Featured     bool     `json:"featured"`
}

func (s *Server) handleAdminSeedMatch(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAdmin(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var req adminSeedPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	if req.Mode != engine.ModeKnowing && req.Mode != engine.ModeChaos {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "mode must be 'knowing' or 'chaos'"})
		return
	}
	if len(req.SeatAgentIDs) != 4 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "seatAgentIds must contain 4 agents"})
		return
	}
	hp := s.activeHouseProvider()
	var seats [4]string
	for i, id := range req.SeatAgentIDs {
		if _, ok := s.bundle.AgentByID(id); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid agent id"})
			return
		}
		seats[i] = id
	}

	if s.killSwitch.Load() {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "kill switch is enabled"})
		return
	}
	if !s.isChainReady() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"code":    "chain_unavailable",
			"chainId": s.cfg.GnoChainID,
			"error":   fmt.Sprintf("Gno.land (%s) RPC is currently unreachable. Retrying live chain connection in the background...", s.cfg.GnoChainID),
		})
		return
	}
	if !s.isActiveHouseReady() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"code":          "house_key_missing",
			"houseProvider": hp,
			"error":         fmt.Sprintf("House %s API key is not configured", strings.ToUpper(hp)),
		})
		return
	}
	if s.hub.activeCount() >= s.cfg.MaxConcurrentMatches {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "max concurrent matches active"})
		return
	}
	if s.store != nil {
		dayAgo := time.Now().Add(-24 * time.Hour).Unix()
		if ds, err := s.store.SpendSince(r.Context(), dayAgo); err == nil && s.cfg.DailyBudgetUSD > 0 && ds >= s.cfg.DailyBudgetUSD {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "daily USD budget reached"})
			return
		}
		if ts, err := s.store.TotalSpend(r.Context()); err == nil && s.cfg.TotalBudgetUSD > 0 && ts >= s.cfg.TotalBudgetUSD {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "total USD budget reached"})
			return
		}
	}

	matchID := randomHex128()
	matchCtx, cancel := context.WithCancel(context.Background())
	active := s.hub.tryRegister(s.cfg.MaxConcurrentMatches, matchID, req.Mode, false, "admin-seed", cancel)
	if active == nil {
		cancel()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "max concurrent matches active"})
		return
	}

	go func() {
		defer cancel()
		defer func() {
			time.AfterFunc(2*time.Minute, func() {
				s.hub.remove(matchID)
			})
		}()

		outcome, err := s.engine.RunMatch(matchCtx, engine.MatchRequest{
			MatchID:        matchID,
			Mode:           req.Mode,
			HouseProvider:  hp,
			SeatAgentIDs:   seats,
			Detective:      false,
			VisitorID:      "admin-seed",
			IPHash:         "",
			Featured:       req.Featured,
			ForcedImposter: -1,
		}, func(ev engine.Event) {
			active.publish(ev)
		})
		if err != nil {
			s.logger.Warn("seed match ended with error", "match_id", matchID, "err", err)
			active.ensureAbortedEvent(engine.FriendlyAbortReason("", s.cfg.GnoChainID, err))
			active.finish("aborted")
			return
		}
		s.logger.Info("seed match settled",
			"match_id", matchID,
			"table_id", outcome.TableID,
			"featured", req.Featured,
			"tx_count", outcome.TxCount,
			"total_gas_used", outcome.TotalGasUsed,
		)
		s.boardCache.invalidate()
	s.replayCache.invalidate()
		active.finish("settled")
	}()

	writeJSON(w, http.StatusCreated, map[string]any{"matchId": matchID})
}

// --- Static SPA Handler ---

func (s *Server) handleStaticSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/admin/") {
		http.NotFound(w, r)
		return
	}
	if s.webFS == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "Imposter Inn API server running. Build web/dist to serve the UI.")
		return
	}

	cleaned := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if cleaned == "" || cleaned == "." {
		cleaned = "index.html"
	}

	if f, err := s.webFS.Open(cleaned); err == nil {
		stat, serr := f.Stat()
		_ = f.Close()
		if serr == nil && !stat.IsDir() {
			if strings.HasPrefix(cleaned, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=86400")
			}
			http.FileServer(http.FS(s.webFS)).ServeHTTP(w, r)
			return
		}
	}

	// SPA fallback to index.html
	idx, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(idx)
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
