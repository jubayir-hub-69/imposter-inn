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
	"sync/atomic"
	"time"

	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/store"
)

const (
	sessionCookieName = "imposter_inn_sid"
	maxJSONBodyBytes  = 16 << 10 // 16 KiB
	sseHeartbeatEvery = 15 * time.Second
	boardCacheTTL     = 20 * time.Second
)

type ServerOptions struct {
	Config       *config.Config
	Bundle       *content.Bundle
	Store        *store.Store
	Engine       *engine.Engine
	ChainQuery   ChainQueryBackend
	WebFS        fs.FS // optional built web/dist filesystem
	LLMReady     bool
	ScriptedMode bool
	Logger       *slog.Logger
}

type Server struct {
	cfg          *config.Config
	bundle       *content.Bundle
	store        *store.Store
	engine       *engine.Engine
	chainQuery   ChainQueryBackend
	webFS        fs.FS
	llmReady     bool
	scriptedMode bool
	logger       *slog.Logger
	startedAt    time.Time

	killSwitch atomic.Bool
	hub        *matchHub
	boardCache leaderboardCache
	mux        *http.ServeMux
	handler    http.Handler
}

func NewServer(opts ServerOptions) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		cfg:          opts.Config,
		bundle:       opts.Bundle,
		store:        opts.Store,
		engine:       opts.Engine,
		chainQuery:   opts.ChainQuery,
		webFS:        opts.WebFS,
		llmReady:     opts.LLMReady,
		scriptedMode: opts.ScriptedMode,
		logger:       logger,
		startedAt:    time.Now(),
		hub:          newMatchHub(),
		mux:          http.NewServeMux(),
	}
	s.killSwitch.Store(opts.Config.KillSwitch)

	s.registerRoutes()
	s.handler = s.withSecurityMiddleware(s.mux)
	return s
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/roster", s.handleRoster)
	s.mux.HandleFunc("POST /api/matches", s.handleCreateMatch)
	s.mux.HandleFunc("GET /api/matches/{id}/events", s.handleMatchEvents)
	s.mux.HandleFunc("GET /api/matches/{id}", s.handleGetMatch)
	s.mux.HandleFunc("POST /api/matches/{id}/abort", s.handleAbortMatch)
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

// withSecurityMiddleware enforces Section 12 headers and strict CORS (no wildcard).
func (s *Server) withSecurityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set(
			"Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'",
		)
		if s.isHTTPS() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}

		// Strict CORS: allow only ALLOWED_ORIGIN (no wildcard).
		origin := r.Header.Get("Origin")
		if origin != "" {
			h.Add("Vary", "Origin")
			if s.cfg.AllowedOrigin != "" && origin == s.cfg.AllowedOrigin {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type, Last-Event-ID")
			}
			if r.Method == http.MethodOptions {
				if origin == s.cfg.AllowedOrigin {
					w.WriteHeader(http.StatusNoContent)
				} else {
					w.WriteHeader(http.StatusForbidden)
				}
				return
			}
		}

		next.ServeHTTP(w, r)
	})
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

func (s *Server) readVisitorID(r *http.Request) string {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(c.Value)
	if len(v) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(v); err != nil {
		return ""
	}
	return v
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 7,
	})
}

func (s *Server) hashClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Trust X-Forwarded-For ONLY when the immediate peer is loopback (e.g. local Caddy proxy).
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if parsed := net.ParseIP(first); parsed != nil {
				host = parsed.String()
			}
		}
	}
	secret := s.cfg.SessionSecret
	if secret == "" {
		secret = "imposter-inn-ephemeral-hmac-key"
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(host))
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

// --- Public REST Handlers ---

func (s *Server) handleRoster(w http.ResponseWriter, r *http.Request) {
	board := s.getLeaderboardCached(r.Context())
	statsMap := make(map[string]LeaderboardRow, len(board.SharpestNose))
	for _, row := range board.SharpestNose {
		statsMap[row.AgentID] = row
	}

	type rosterItem struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		Slug      string `json:"slug"`
		Tier      string `json:"tier"`
		MaxTokens int    `json:"maxTokens"`
		Mascot    string `json:"mascot"`
		Nickname  string `json:"nickname"`
		Games     int    `json:"games"`
		WinRate   int    `json:"winRate"`
		Ranked    bool   `json:"ranked"`
	}

	out := make([]rosterItem, 0, len(s.bundle.Roster))
	for _, a := range s.bundle.Roster {
		st := statsMap[a.ID]
		out = append(out, rosterItem{
			ID:        a.ID,
			Label:     a.Label,
			Slug:      a.Slug,
			Tier:      a.Tier,
			MaxTokens: a.MaxTokens,
			Mascot:    a.Mascot,
			Nickname:  a.Nickname,
			Games:     st.Games,
			WinRate:   st.Rate,
			Ranked:    st.Ranked,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out})
}

type createMatchPayload struct {
	Mode         string   `json:"mode"`
	SeatAgentIDs []string `json:"seatAgentIds"`
	Detective    bool     `json:"detective"`
}

func (s *Server) suggestReplayID(ctx context.Context, mode string) string {
	if s.store == nil {
		return ""
	}
	replays, err := s.store.ListReplays(ctx, mode, 1)
	if err == nil && len(replays) > 0 {
		return replays[0].MatchID
	}
	replays, err = s.store.ListReplays(ctx, "", 1)
	if err == nil && len(replays) > 0 {
		return replays[0].MatchID
	}
	return ""
}

func (s *Server) handleCreateMatch(w http.ResponseWriter, r *http.Request) {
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
	if len(req.SeatAgentIDs) != 4 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "seatAgentIds must contain exactly 4 agents"})
		return
	}
	seen := make(map[string]bool, 4)
	var seats [4]string
	for i, id := range req.SeatAgentIDs {
		if _, ok := s.bundle.AgentByID(id); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unknown agent id: %s", id)})
			return
		}
		if seen[id] {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "duplicate agent id in seats"})
			return
		}
		seen[id] = true
		seats[i] = id
	}

	deny429 := func(reason string) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"reason":           reason,
			"replaySuggestion": s.suggestReplayID(r.Context(), req.Mode),
		})
	}

	// 1. Kill switch
	if s.killSwitch.Load() {
		deny429("Live deals are paused for a breather. Watch a featured replay while the barkeep polishes the mugs.")
		return
	}

	// 2. LLM readiness check (unless explicitly running in scripted demo mode)
	if !s.llmReady && !s.scriptedMode {
		deny429("Live AI dealer key is not active yet. Enjoy a featured on-chain replay right now!")
		return
	}

	// 3. Concurrency cap
	if s.hub.activeCount() >= s.cfg.MaxConcurrentMatches {
		deny429("All tavern tables are currently full. Watch a featured replay or try again in a minute!")
		return
	}

	// 4. Budget caps & match-rate caps
	now := time.Now()
	dayAgo := now.Add(-24 * time.Hour).Unix()
	hourAgo := now.Add(-1 * time.Hour).Unix()

	if s.store != nil {
		if !s.scriptedMode {
			dailySpend, err := s.store.SpendSince(r.Context(), dayAgo)
			if err == nil && s.cfg.DailyBudgetUSD > 0 && dailySpend >= s.cfg.DailyBudgetUSD {
				deny429("Today's tavern house budget is spent. Watch a featured on-chain replay!")
				return
			}
			totalSpend, err := s.store.TotalSpend(r.Context())
			if err == nil && s.cfg.TotalBudgetUSD > 0 && totalSpend >= s.cfg.TotalBudgetUSD {
				deny429("The hackathon house budget is complete. Explore our featured on-chain replays!")
				return
			}
		}

		globalToday, err := s.store.CountMatchesSince(r.Context(), dayAgo)
		if err == nil && s.cfg.MaxMatchesPerDayGlobal > 0 && globalToday >= s.cfg.MaxMatchesPerDayGlobal {
			deny429("The tavern reached its daily deal cap. Watch a featured replay!")
			return
		}

		existingSID := s.readVisitorID(r)
		ipHash := s.hashClientIP(r)
		visitorHourly, err := s.store.CountVisitorMatchesSince(r.Context(), existingSID, ipHash, hourAgo)
		if err == nil && s.cfg.MaxMatchesPerVisitorHour > 0 && visitorHourly >= s.cfg.MaxMatchesPerVisitorHour {
			deny429("You have dealt enough rounds this hour. Watch a replay while the deck cools down!")
			return
		}
	}

	// Rotate 128-bit anonymous session token on match creation (Section 12).
	newSID := randomHex128()
	s.setSessionCookie(w, newSID)
	ipHash := s.hashClientIP(r)

	matchID := randomHex128()
	matchCtx, cancel := context.WithCancel(context.Background())
	active := s.hub.register(matchID, req.Mode, req.Detective, newSID, cancel)

	// Launch match execution asynchronously in background goroutine.
	go func() {
		defer cancel()
		defer func() {
			// Retain active match handle briefly for late-arriving SSE clients, then clear memory (SQLite holds permanent replay).
			time.AfterFunc(2*time.Minute, func() {
				s.hub.remove(matchID)
			})
		}()

		outcome, err := s.engine.RunMatch(matchCtx, engine.MatchRequest{
			MatchID:        matchID,
			Mode:           req.Mode,
			SeatAgentIDs:   seats,
			Detective:      req.Detective,
			VisitorID:      newSID,
			IPHash:         ipHash,
			ForcedImposter: -1,
		}, func(ev engine.Event) {
			active.publish(ev)
		})

		if err != nil {
			s.logger.Warn("live match ended with error", "match_id", matchID, "err", err)
			active.finish("aborted")
			return
		}
		s.logger.Info("live match settled", "match_id", matchID, "table_id", outcome.TableID, "insiders_win", outcome.InsidersWin)
		s.boardCache.invalidate()
		active.finish("settled")
	}()

	writeJSON(w, http.StatusCreated, map[string]any{
		"matchId": matchID,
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

	writeSSEEvent := func(ev engine.Event) {
		raw, err := json.Marshal(ev)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, string(raw))
		flusher.Flush()
	}

	// Check live hub first
	if active := s.hub.get(matchID); active != nil {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		backlog, ch, done := active.subscribe(afterSeq)
		defer active.unsubscribe(ch)

		for _, ev := range backlog {
			writeSSEEvent(ev)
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
			case <-ticker.C:
				_, _ = io.WriteString(w, ": ping\n\n")
				flusher.Flush()
			case ev, open := <-ch:
				if !open {
					return
				}
				writeSSEEvent(ev)
			}
		}
	}

	// Fallback: match already finished in SQLite -> replay stored events over SSE and close.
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
		if hideSpoilers && isSpoilerEvent(ev.Type) {
			continue
		}
		writeSSEEvent(engine.Event{
			Seq:     ev.Seq,
			T:       ev.T,
			Type:    ev.Type,
			Payload: ev.Payload,
		})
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

// handleAbortMatch allows ONLY the session that created a match to stop it early (Section 12).
func (s *Server) handleAbortMatch(w http.ResponseWriter, r *http.Request) {
	matchID := r.PathValue("id")
	active := s.hub.get(matchID)
	if active == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "match not running"})
		return
	}
	sid := s.readVisitorID(r)
	if sid == "" || subtle.ConstantTimeCompare([]byte(sid), []byte(active.creatorVisitorID)) != 1 {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "only the creating session can abort this match"})
		return
	}
	active.cancel()
	writeJSON(w, http.StatusOK, map[string]any{"status": "aborting", "matchId": matchID})
}

func (s *Server) handleListReplays(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"replays": []any{}})
		return
	}
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	limit := 20
	if lStr := strings.TrimSpace(r.URL.Query().Get("limit")); lStr != "" {
		if parsed, err := strconv.Atoi(lStr); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}
	records, err := s.store.ListReplays(r.Context(), mode, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to list replays"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"replays": records})
}

func (s *Server) handleGetReplay(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.NotFound(w, r)
		return
	}
	matchID := r.PathValue("id")
	rec, err := s.store.GetMatch(r.Context(), matchID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if rec.Status != "settled" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "replay available only for settled matches"})
		return
	}
	events, err := s.store.GetEvents(r.Context(), matchID, 0)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load replay events"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"match":  rec,
		"events": events,
	})
}

func (s *Server) getLeaderboardCached(ctx context.Context) LeaderboardResponse {
	s.boardCache.mu.Lock()
	if s.boardCache.cached != nil && time.Since(s.boardCache.fetched) < boardCacheTTL {
		cp := *s.boardCache.cached
		s.boardCache.mu.Unlock()
		return cp
	}
	s.boardCache.mu.Unlock()

	realmURL := s.cfg.GnoGnowebURL
	if s.chainQuery != nil {
		realmURL = s.chainQuery.RealmURL()
	}

	var agentStats []OnChainAgentStats
	var persStats []OnChainPersonalityStats
	source := "empty"

	if s.chainQuery != nil {
		qctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()

		if rawA, err := s.chainQuery.EvalJSON(qctx, "GetLeaderboard()"); err == nil {
			if parsed, perr := ParseAgentStatsAminoJSON(rawA); perr == nil {
				agentStats = parsed
				source = "on-chain"
			}
		}
		if rawP, err := s.chainQuery.EvalJSON(qctx, "GetPersonalityLeaderboard()"); err == nil {
			if parsed, perr := ParsePersonalityStatsAminoJSON(rawP); perr == nil {
				persStats = parsed
			}
		}
	}

	res := buildLeaderboardResponse(s.bundle, agentStats, persStats, realmURL, s.cfg.GnoRealmPath, s.cfg.GnoChainID, source)
	s.boardCache.mu.Lock()
	s.boardCache.cached = &res
	s.boardCache.fetched = time.Now()
	s.boardCache.mu.Unlock()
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
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                  "ok",
		"chainId":                 s.cfg.GnoChainID,
		"realmPath":               s.cfg.GnoRealmPath,
		"llmReady":                s.llmReady,
		"scriptedMode":            s.scriptedMode,
		"killSwitch":              s.killSwitch.Load(),
		"activeMatches":           s.hub.activeCount(),
		"dailyBudgetRemainingUsd": dailyRem,
		"totalBudgetRemainingUsd": totalRem,
		"uptimeSeconds":           int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleConfig(w http.ResponseWriter, _ *http.Request) {
	realmURL := s.cfg.GnoGnowebURL
	if s.chainQuery != nil {
		realmURL = s.chainQuery.RealmURL()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"realmPath":    s.cfg.GnoRealmPath,
		"realmUrl":     realmURL,
		"chainId":      s.cfg.GnoChainID,
		"gnowebUrl":    s.cfg.GnoGnowebURL,
		"explorerUrl":  s.cfg.GnoExplorerURL,
		"llmReady":     s.llmReady,
		"scriptedMode": s.scriptedMode,
		"killSwitch":   s.killSwitch.Load(),
	})
}

// --- Admin Endpoints (localhost + constant-time ADMIN_TOKEN) ---

func (s *Server) authorizeAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopbackRemote(r.RemoteAddr) {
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
	writeJSON(w, http.StatusOK, map[string]any{
		"killSwitch":      s.killSwitch.Load(),
		"activeMatches":   s.hub.activeCount(),
		"matchesLast24h":  matches24h,
		"dailySpendUsd":   dailySpend,
		"dailyBudgetUsd":  s.cfg.DailyBudgetUSD,
		"totalSpendUsd":   totalSpend,
		"totalBudgetUsd":  s.cfg.TotalBudgetUSD,
		"llmReady":        s.llmReady,
		"scriptedMode":    s.scriptedMode,
		"chainId":         s.cfg.GnoChainID,
		"realmPath":       s.cfg.GnoRealmPath,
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

// handleAdminSeedMatch lets the local operator pre-seed matches via scripts/seed_matches.sh
// without tripping per-visitor hourly rate limits, while still enforcing kill switch,
// concurrency cap, and USD budget caps. Never exposed in public UI; localhost + ADMIN_TOKEN only.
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
	seen := make(map[string]bool, 4)
	var seats [4]string
	for i, id := range req.SeatAgentIDs {
		if _, ok := s.bundle.AgentByID(id); !ok || seen[id] {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid or duplicate agent id"})
			return
		}
		seen[id] = true
		seats[i] = id
	}

	if s.killSwitch.Load() {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "kill switch is enabled"})
		return
	}
	if !s.llmReady && !s.scriptedMode {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "LLM API key is not configured"})
		return
	}
	if s.hub.activeCount() >= s.cfg.MaxConcurrentMatches {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"reason": "max concurrent matches active"})
		return
	}
	if s.store != nil && !s.scriptedMode {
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
	active := s.hub.register(matchID, req.Mode, false, "admin-seed", cancel)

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
			active.finish("aborted")
			return
		}
		s.logger.Info("seed match settled", "match_id", matchID, "table_id", outcome.TableID, "featured", req.Featured)
		s.boardCache.invalidate()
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
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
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
