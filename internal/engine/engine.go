package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"imposter-inn/internal/chain"
	"imposter-inn/internal/content"
	"imposter-inn/internal/store"
)

type Engine struct {
	content      *content.Bundle
	chain        ChainBackend
	store        *store.Store
	provider     AgentProvider
	maxLLMCalls  int
	wallClockCap time.Duration
	logger       *slog.Logger

	dealMu      sync.Mutex
	recentDeals []string // Last 3 dealt personality set signatures to avoid repetitive deals
}

const (
	minLLMCallsPerMatch = 150
	minWallClockCap     = 1200 * time.Second
)

func New(
	bundle *content.Bundle,
	chainClient ChainBackend,
	st *store.Store,
	provider AgentProvider,
	maxLLMCalls int,
	wallClockCap time.Duration,
	logger *slog.Logger,
) *Engine {
	// A full 4-seat match has 68 turns (20 ask + 20 answer + 12 discuss + 12 poll + 4 vote),
	// each allowing up to 2 attempts (136 worst-case calls). Enforce a safe floor so older
	// env configs (e.g. 110) cannot self-abort a match mid-voting.
	if maxLLMCalls < minLLMCallsPerMatch {
		maxLLMCalls = minLLMCallsPerMatch
	}
	if wallClockCap < minWallClockCap {
		wallClockCap = minWallClockCap
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		content:      bundle,
		chain:        chainClient,
		store:        st,
		provider:     provider,
		maxLLMCalls:  maxLLMCalls,
		wallClockCap: wallClockCap,
		logger:       logger,
	}
}

func (e *Engine) RunMatch(parentCtx context.Context, req MatchRequest, onEvent func(Event)) (*MatchOutcome, error) {
	if req.Mode != ModeKnowing && req.Mode != ModeChaos {
		return nil, fmt.Errorf("invalid mode %q", req.Mode)
	}
	if req.MatchID == "" {
		req.MatchID = randomHex(16)
	}

	ctx, cancel := context.WithTimeout(parentCtx, e.wallClockCap)
	defer cancel()

	// Guarantee ephemeral BYOK keys are wiped from request & seat memory as soon as RunMatch exits.
	var seats [4]SeatAssignment
	defer func() {
		for i := 0; i < 4; i++ {
			seats[i].APIKey = ""
			req.Seats[i].APIKey = ""
		}
	}()

	start := time.Now()
	var seqMu sync.Mutex
	seq := 0
	var events []Event

	emit := func(evType string, payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			e.logger.Error("marshal event failed", "type", evType, "err", err)
			return
		}
		seqMu.Lock()
		defer seqMu.Unlock()
		seq++
		ev := Event{
			Seq:     seq,
			T:       time.Since(start).Milliseconds(),
			Type:    evType,
			Payload: raw,
		}
		events = append(events, ev)

		if e.store != nil {
			_ = e.store.AppendEvent(context.Background(), req.MatchID, store.StoredEvent{
				Seq:     ev.Seq,
				T:       ev.T,
				Type:    ev.Type,
				Payload: ev.Payload,
			})
		}
		if onEvent != nil {
			onEvent(ev)
		}
	}

	// Stream live chain retry/verification progress to spectators via chain_status SSE events.
	ctx = chain.WithStatusCallback(ctx, func(sev chain.StatusEvent) {
		emit("chain_status", sev)
	})

	// Pick scenario, imposter seat, 4 distinct randomly dealt personalities (from pool of 8), and 16-byte random salt.
	scenario := e.pickScenario(req.ForcedScenarioID)
	imposterSeat := req.ForcedImposter
	if imposterSeat < 0 || imposterSeat > 3 {
		imposterSeat = cryptoRandInt(4)
	}
	personalities := e.dealPersonalities()
	salt := randomHex(16)
	forbiddenCSV := strings.Join(scenario.Forbidden, ",")
	pIDs := [4]string{personalities[0].ID, personalities[1].ID, personalities[2].ID, personalities[3].ID}
	personalitiesCSV := strings.Join(pIDs[:], ",")
	hintOrAlt := scenario.ImposterHint
	if req.Mode == ModeChaos {
		hintOrAlt = scenario.ChaosAlt
	}

	// Build 4 seats cleanly separating Model (chosen by visitor) from Personality (dealt randomly by server).
	seatSpecs := req.Seats
	if !req.HasSeatSpecs {
		for i := 0; i < 4; i++ {
			seatSpecs[i] = SeatConfig{
				Source:   "house",
				AgentID:  req.SeatAgentIDs[i],
				Provider: req.HouseProvider,
			}
		}
	}

	var seatAddrs, agentIDs, modelLabels, sources [4]string
	for i := 0; i < 4; i++ {
		sc := seatSpecs[i]
		keyRole := e.content.KeyRoleForSeat(i)
		addr, err := e.chain.AddressForRole(keyRole)
		if err != nil {
			friendly := FriendlyAbortReason("CreateTable", e.chain.ChainID(), err)
			e.logger.Warn("match failed before table creation", "match_id", req.MatchID, "role", keyRole, "err", err)
			emit("aborted", map[string]any{"reason": friendly})
			return nil, fmt.Errorf("address for %s: %w", keyRole, err)
		}
		pers := personalities[i]

		src := strings.ToLower(strings.TrimSpace(sc.Source))
		if src == "" {
			src = "house"
		}

		if src == "byok" {
			provSpec, ok := e.content.BYOKProvider(sc.Provider)
			if !ok {
				return nil, fmt.Errorf("unsupported BYOK provider %q on seat %d", sc.Provider, i)
			}
			modelID := strings.TrimSpace(sc.ModelID)
			if modelID == "" {
				return nil, fmt.Errorf("missing BYOK model ID on seat %d", i)
			}
			if strings.TrimSpace(sc.APIKey) == "" {
				return nil, fmt.Errorf("missing BYOK API key on seat %d", i)
			}
			baseLabel := strings.TrimSpace(sc.ModelLabel)
			if baseLabel == "" {
				baseLabel = e.content.BYOKModelLabel(provSpec.ID, modelID)
			}
			displayLabel := baseLabel
			if !strings.HasSuffix(strings.ToUpper(displayLabel), "(BYOK)") {
				displayLabel = baseLabel + " (BYOK)"
			}
			if len(displayLabel) > 64 {
				displayLabel = strings.TrimSpace(displayLabel[:57]) + " (BYOK)"
			}
			byokSlug := SanitizeRealmSlug("byok-" + provSpec.ID + "-" + modelID)

			seats[i] = SeatAssignment{
				Idx:           i,
				AgentID:       byokSlug,
				Label:         displayLabel,
				Nickname:      pers.Name,
				Mascot:        pers.ID,
				Avatar:        pers.Avatar,
				PersonalityID: pers.ID,
				Source:        "byok",
				Provider:      provSpec.ID,
				Tier:          "byok",
				KeyRole:       keyRole,
				Address:       addr,
				ModelSlug:     modelID,
				MaxTokens:     220,
				APIKey:        sc.APIKey,
			}
			seatAddrs[i] = addr
			agentIDs[i] = byokSlug
			modelLabels[i] = displayLabel
			sources[i] = "byok"
		} else {
			var spec content.AgentSpec
			var ok bool
			if req.HouseProvider != "" {
				spec, ok = e.content.HouseModelForProvider(req.HouseProvider, sc.AgentID)
			}
			if !ok {
				spec, ok = e.content.AgentByID(sc.AgentID)
			}
			if !ok {
				return nil, fmt.Errorf("unknown house model id %q on seat %d", sc.AgentID, i)
			}

			seats[i] = SeatAssignment{
				Idx:           i,
				AgentID:       spec.ID,
				Label:         spec.Label,
				Nickname:      pers.Name,
				Mascot:        pers.ID,
				Avatar:        pers.Avatar,
				PersonalityID: pers.ID,
				Source:        "house",
				Provider:      spec.Provider,
				Tier:          spec.Tier,
				KeyRole:       keyRole,
				Address:       addr,
				ModelSlug:     spec.Slug,
				MaxTokens:     spec.MaxTokens,
			}
			seatAddrs[i] = addr
			agentIDs[i] = spec.ID
			modelLabels[i] = spec.Label
			sources[i] = "house"
		}
	}

	if e.store != nil {
		if err := e.store.CreateMatch(ctx, store.MatchRecord{
			MatchID:      req.MatchID,
			Mode:         req.Mode,
			Detective:    req.Detective,
			Status:       "running",
			Accused:      -1,
			ImposterSeat: -1,
			RealmPath:    e.chain.RealmPath(),
			ChainID:      e.chain.ChainID(),
			Featured:     req.Featured,
			CreatedAt:    time.Now().Unix(),
			VisitorID:    req.VisitorID,
		}, req.IPHash); err != nil {
			return nil, fmt.Errorf("create match record: %w", err)
		}
	}

	var (
		tableID      int
		txCount      atomic.Int32
		totalGasUsed atomic.Int64
	)
	recordTx := func(res chain.TxResult) {
		txCount.Add(1)
		if res.GasUsed > 0 {
			totalGasUsed.Add(res.GasUsed)
		}
	}

	abortMatch := func(step string, rawErr error) error {
		friendly := FriendlyAbortReason(step, e.chain.ChainID(), rawErr)
		if errors.Is(parentCtx.Err(), context.Canceled) {
			friendly = "Match ended early by the table host."
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
			friendly = "This match ran past its time limit and was closed. Partial transcript archived."
		}
		e.logger.Warn("match aborted",
			"match_id", req.MatchID,
			"table_id", tableID,
			"step", step,
			"friendly_reason", friendly,
			"err", rawErr,
		)
		emit("aborted", map[string]any{"reason": friendly})
		if e.store != nil {
			_ = e.store.AbortMatch(context.Background(), req.MatchID, friendly)
		}
		return fmt.Errorf("match aborted (%s): %w", step, rawErr)
	}

	// 1. Pre-flight funding check (when supported by live chain client) so low wallet balance
	// fails fast with a clear funding message instead of burning retries.
	type fundingChecker interface {
		CheckMatchFunding(ctx context.Context) error
	}
	if fc, ok := e.chain.(fundingChecker); ok {
		if err := fc.CheckMatchFunding(ctx); err != nil {
			return nil, abortMatch("CreateTable", err)
		}
	}

	// 2. CreateTable on-chain with SHA-256 pre-play commitment.
	modeInt := ModeToInt(req.Mode)
	createdTableID, commit, createTx, err := e.chain.CreateTableWithCommit(
		ctx, modeInt, seatAddrs, agentIDs, modelLabels, sources,
		func(tid int) string {
			return ComputeCommitment(tid, modeInt, imposterSeat, scenario.Secret, hintOrAlt, forbiddenCSV, personalitiesCSV, salt)
		},
	)
	if err != nil {
		return nil, abortMatch("CreateTable", err)
	}
	tableID = createdTableID
	recordTx(createTx)
	if e.store != nil {
		_ = e.store.UpdateMatchTableID(ctx, req.MatchID, tableID)
	}

	txHashes := map[string]string{
		"createTable": createTx.Hash,
	}

	emit("match_created", map[string]any{
		"matchId":   req.MatchID,
		"mode":      req.Mode,
		"detective": req.Detective,
		"realmPath": e.chain.RealmPath(),
		"chainId":   e.chain.ChainID(),
		"tableId":   tableID,
	})
	emit("chain_tx", map[string]any{
		"kind":   "create_table",
		"hash":   createTx.Hash,
		"status": "confirmed",
	})
	emit("seats_assigned", map[string]any{
		"seats": seats[:],
	})
	for i := 0; i < 4; i++ {
		emit("personality_dealt", map[string]any{
			"seat":          i,
			"personalityId": personalities[i].ID,
			"name":          personalities[i].Name,
			"text":          personalities[i].Instruction,
			"avatar":        personalities[i].Avatar,
			"accentColor":   personalities[i].AccentColor,
		})
	}
	emit("roles", map[string]any{
		"imposterSeat": imposterSeat,
		"secret":       scenario.Secret,
		"hint":         scenario.ImposterHint,
		"alt":          scenario.ChaosAlt,
	})

	var transcript []PublicMessage
	var llmCalls atomic.Int32
	checkCallCap := func() error {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("wall-clock cap reached")
		}
		if int(llmCalls.Add(1)) > e.maxLLMCalls {
			return fmt.Errorf("max LLM calls per match (%d) exceeded", e.maxLLMCalls)
		}
		return nil
	}

	availChecker, hasAvailChecker := e.provider.(AvailabilityChecker)
	var seatHealthMu sync.Mutex
	var seatHealth [4]SeatAvailability
	for i := 0; i < 4; i++ {
		seatHealth[i] = SeatAvailability{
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

	emitAgentStatus := func(phase string, round int, checking bool) {
		seatHealthMu.Lock()
		snap := seatHealth
		seatHealthMu.Unlock()

		allOK := true
		var issues []string
		for i := 0; i < 4; i++ {
			if !snap[i].Available {
				allOK = false
				name := personalities[i].Name
				if name == "" {
					name = fmt.Sprintf("Seat %d", i+1)
				}
				issues = append(issues, fmt.Sprintf("P%d %s (%s): %s", i+1, name, snap[i].Label, snap[i].Status))
			}
		}
		summary := ""
		if checking {
			summary = fmt.Sprintf("Checking 4 AI agents before %s...", friendlyRoundPhaseLabel(phase, round))
		} else if allOK {
			summary = fmt.Sprintf("All 4 AI agents available for %s.", friendlyRoundPhaseLabel(phase, round))
		} else {
			summary = "Agent availability issue detected: " + strings.Join(issues, "; ")
		}
		emit("agent_status", map[string]any{
			"phase":        phase,
			"round":        round,
			"checking":     checking,
			"allAvailable": allOK,
			"summary":      summary,
			"seats":        snap[:],
		})
	}

	checkRoundAvailability := func(phase string, round int) {
		if !hasAvailChecker {
			return
		}
		emitAgentStatus(phase, round, true)
		checked := availChecker.CheckSeats(ctx, seats, false)
		seatHealthMu.Lock()
		for i := 0; i < 4; i++ {
			prev := seatHealth[i]
			next := checked[i]
			// Preserve hard credit/auth failures detected during live turns if the provider's
			// zero-token metadata endpoint does not report billing exhaustion.
			if next.Available && (prev.Status == AgentStatusOutOfCredit || prev.Status == AgentStatusAuthError) {
				next.Status = prev.Status
				next.Available = false
				next.Reason = prev.Reason
			}
			seatHealth[i] = next
		}
		seatHealthMu.Unlock()
		emitAgentStatus(phase, round, false)
	}

	recordTurnError := func(seatIdx int, phase string, round int, err error) (string, bool) {
		if !hasAvailChecker || err == nil || seatIdx < 0 || seatIdx >= 4 {
			return "", false
		}
		status, reason := availChecker.ClassifyError(err)
		if status == AgentStatusAvailable {
			return "", false
		}
		// Only classify genuine provider/credit/auth/rate-limit/availability failures (not JSON parse typos).
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "parse ") || strings.Contains(lower, "json object") {
			return "", false
		}
		seatHealthMu.Lock()
		seatHealth[seatIdx].Status = status
		seatHealth[seatIdx].Available = false
		seatHealth[seatIdx].Reason = reason
		seatHealth[seatIdx].CheckedAt = time.Now().Unix()
		seatHealthMu.Unlock()
		emitAgentStatus(phase, round, false)
		hardStop := status == AgentStatusOutOfCredit || status == AgentStatusAuthError
		return status, hardStop
	}

	recordTurnOK := func(seatIdx int, phase string, round int) {
		if !hasAvailChecker || seatIdx < 0 || seatIdx >= 4 {
			return
		}
		seatHealthMu.Lock()
		wasDown := !seatHealth[seatIdx].Available
		if wasDown {
			seatHealth[seatIdx].Status = AgentStatusAvailable
			seatHealth[seatIdx].Available = true
			seatHealth[seatIdx].Reason = ""
			seatHealth[seatIdx].CheckedAt = time.Now().Unix()
		}
		seatHealthMu.Unlock()
		if wasDown {
			emitAgentStatus(phase, round, false)
		}
	}

	makeView := func(seatIdx int, round int, pendingAsker int, pendingPrompt string) SeatView {
		cp := make([]PublicMessage, len(transcript))
		copy(cp, transcript)

		isImp := (seatIdx == imposterSeat)
		v := SeatView{
			MatchID:       req.MatchID,
			Mode:          req.Mode,
			SeatIdx:       seatIdx,
			SeatName:      personalities[seatIdx].Name,
			Seats:         seats,
			Personality:   personalities[seatIdx],
			Category:      scenario.Category,
			Transcript:    cp,
			Round:         round,
			PendingAsker:  pendingAsker,
			PendingPrompt: pendingPrompt,
		}
		if !isImp {
			v.IsImposter = false
			v.SecretOrAlt = scenario.Secret
		} else if req.Mode == ModeKnowing {
			v.IsImposter = true
			v.ImposterHint = scenario.ImposterHint
		} else {
			// Chaos mode: odd agent receives chaos_alt as if it were the real secret.
			v.IsImposter = false
			v.SecretOrAlt = scenario.ChaosAlt
		}
		return v
	}

	// 2. Questions phase: 5 rounds x 4 seats (Ask + Answer).
	for r := 1; r <= QuestionRounds; r++ {
		emit("phase_changed", map[string]any{"phase": "questions", "round": r})
		checkRoundAvailability("questions", r)
		for s := 0; s < 4; s++ {
			qMove, fbReason, err := e.askWithRetry(ctx, checkCallCap, makeView(s, r, -1, ""),
				func(turnErr error) (string, bool) { return recordTurnError(s, "questions", r, turnErr) },
				func() { recordTurnOK(s, "questions", r) },
			)
			if err != nil {
				return nil, abortMatch("LLM", err)
			}
			if fbReason != "" {
				emit("fallback", map[string]any{"seat": s, "reason": fbReason})
			}
			if qMove.Thought != "" {
				emit("thought", map[string]any{"seat": s, "text": qMove.Thought})
			}
			emit("question_asked", map[string]any{
				"seat":  s,
				"to":    qMove.Target,
				"text":  qMove.Text,
				"round": r,
			})
			txRes, err := e.chain.Ask(ctx, seats[s].KeyRole, tableID, qMove.Target, qMove.Text)
			if err != nil {
				return nil, abortMatch(fmt.Sprintf("Ask (Round %d)", r), fmt.Errorf("Ask R%d S%d: %w", r, s, err))
			}
			recordTx(txRes)
			emit("chain_tx", map[string]any{"kind": "ask", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
			transcript = append(transcript, PublicMessage{Kind: "question", Round: r, From: s, To: qMove.Target, Text: qMove.Text})

			// Answer from target seat
			target := qMove.Target
			aMove, fbReason, err := e.answerWithRetry(ctx, checkCallCap, makeView(target, r, s, qMove.Text),
				func(turnErr error) (string, bool) { return recordTurnError(target, "questions", r, turnErr) },
				func() { recordTurnOK(target, "questions", r) },
			)
			if err != nil {
				return nil, abortMatch("LLM", err)
			}
			if fbReason != "" {
				emit("fallback", map[string]any{"seat": target, "reason": fbReason})
			}
			if aMove.Thought != "" {
				emit("thought", map[string]any{"seat": target, "text": aMove.Thought})
			}
			emit("answer_given", map[string]any{
				"seat":  target,
				"to":    s,
				"text":  aMove.Text,
				"round": r,
			})
			txRes, err = e.chain.Answer(ctx, seats[target].KeyRole, tableID, aMove.Text)
			if err != nil {
				return nil, abortMatch(fmt.Sprintf("Answer (Round %d)", r), fmt.Errorf("Answer R%d S%d: %w", r, target, err))
			}
			recordTx(txRes)
			emit("chain_tx", map[string]any{"kind": "answer", "seat": target, "hash": txRes.Hash, "status": "confirmed"})
			transcript = append(transcript, PublicMessage{Kind: "answer", Round: r, From: target, To: s, Text: aMove.Text})
		}
	}

	// 3. Discussion (3 rounds, rotating start seat) + Independent Parallel Suspicion Polls.
	for r := 1; r <= DiscussionRounds; r++ {
		emit("phase_changed", map[string]any{"phase": "discussion", "round": r})
		checkRoundAvailability("discussion", r)
		startSeat := (r - 1) % 4
		for turn := 0; turn < 4; turn++ {
			s := (startSeat + turn) % 4
			dMove, fbReason, err := e.discussWithRetry(ctx, checkCallCap, makeView(s, r, -1, ""),
				func(turnErr error) (string, bool) { return recordTurnError(s, "discussion", r, turnErr) },
				func() { recordTurnOK(s, "discussion", r) },
			)
			if err != nil {
				return nil, abortMatch("LLM", err)
			}
			if fbReason != "" {
				emit("fallback", map[string]any{"seat": s, "reason": fbReason})
			}
			if dMove.Thought != "" {
				emit("thought", map[string]any{"seat": s, "text": dMove.Thought})
			}
			emit("message_posted", map[string]any{
				"seat":  s,
				"text":  dMove.Text,
				"round": r,
			})
			txRes, err := e.chain.Say(ctx, seats[s].KeyRole, tableID, dMove.Text)
			if err != nil {
				return nil, abortMatch(fmt.Sprintf("Discussion (Round %d)", r), fmt.Errorf("Say R%d S%d: %w", r, s, err))
			}
			recordTx(txRes)
			emit("chain_tx", map[string]any{"kind": "say", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
			transcript = append(transcript, PublicMessage{Kind: "discuss", Round: r, From: s, To: -1, Text: dMove.Text})
		}

		// Independent parallel polls
		emit("phase_changed", map[string]any{"phase": "polling", "round": r})
		var pollMoves [4]PollMove
		var pollFB [4]string
		var pollErr error
		var pErrMu sync.Mutex
		var wg sync.WaitGroup
		for s := 0; s < 4; s++ {
			s := s
			v := makeView(s, r, -1, "")
			wg.Add(1)
			go func() {
				defer wg.Done()
				pm, fb, err := e.pollWithRetry(ctx, checkCallCap, v,
					func(turnErr error) (string, bool) { return recordTurnError(s, "polling", r, turnErr) },
					func() { recordTurnOK(s, "polling", r) },
				)
				if err != nil {
					pErrMu.Lock()
					if pollErr == nil {
						pollErr = err
					}
					pErrMu.Unlock()
					return
				}
				pollMoves[s] = pm
				pollFB[s] = fb
			}()
		}
		wg.Wait()
		if pollErr != nil {
			return nil, abortMatch("LLM", pollErr)
		}

		pollList := make([]map[string]any, 4)
		for s := 0; s < 4; s++ {
			if pollFB[s] != "" {
				emit("fallback", map[string]any{"seat": s, "reason": pollFB[s]})
			}
			if pollMoves[s].Thought != "" {
				emit("thought", map[string]any{"seat": s, "text": pollMoves[s].Thought})
			}
			pollList[s] = map[string]any{
				"seat":       s,
				"suspect":    pollMoves[s].Suspect,
				"confidence": pollMoves[s].Confidence,
			}
		}
		emit("suspicion_poll", map[string]any{
			"round": r,
			"polls": pollList,
		})

		// Submit all 4 polls on-chain in parallel (4 distinct signers -> 4 independent queues)
		var txErr error
		var txErrMu sync.Mutex
		for s := 0; s < 4; s++ {
			s := s
			wg.Add(1)
			go func() {
				defer wg.Done()
				txRes, err := e.chain.SubmitPoll(ctx, seats[s].KeyRole, tableID, pollMoves[s].Suspect, pollMoves[s].Confidence)
				if err != nil {
					txErrMu.Lock()
					if txErr == nil {
						txErr = fmt.Errorf("SubmitPoll R%d S%d: %w", r, s, err)
					}
					txErrMu.Unlock()
					return
				}
				recordTx(txRes)
				emit("chain_tx", map[string]any{"kind": "poll", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
			}()
		}
		wg.Wait()
		if txErr != nil {
			return nil, abortMatch(fmt.Sprintf("Suspicion Poll (Round %d)", r), txErr)
		}
	}

	// 4. Independent parallel voting.
	emit("phase_changed", map[string]any{"phase": "voting"})
	checkRoundAvailability("voting", DiscussionRounds)
	var voteMoves [4]VoteMove
	var voteFB [4]string
	var vErr error
	var vErrMu sync.Mutex
	var wg sync.WaitGroup
	for s := 0; s < 4; s++ {
		s := s
		v := makeView(s, DiscussionRounds, -1, "")
		wg.Add(1)
		go func() {
			defer wg.Done()
			vm, fb, err := e.voteWithRetry(ctx, checkCallCap, v,
				func(turnErr error) (string, bool) { return recordTurnError(s, "voting", DiscussionRounds, turnErr) },
				func() { recordTurnOK(s, "voting", DiscussionRounds) },
			)
			if err != nil {
				vErrMu.Lock()
				if vErr == nil {
					vErr = err
				}
				vErrMu.Unlock()
				return
			}
			voteMoves[s] = vm
			voteFB[s] = fb
		}()
	}
	wg.Wait()
	if vErr != nil {
		return nil, abortMatch("LLM", vErr)
	}

	var votes [4]int
	for s := 0; s < 4; s++ {
		votes[s] = voteMoves[s].Suspect
		if voteFB[s] != "" {
			emit("fallback", map[string]any{"seat": s, "reason": voteFB[s]})
		}
		if voteMoves[s].Thought != "" {
			emit("thought", map[string]any{"seat": s, "text": voteMoves[s].Thought})
		}
	}
	for s := 0; s < 4; s++ {
		emit("vote_cast", map[string]any{"seat": s, "suspect": votes[s]})
	}

	// Submit all 4 votes on-chain from their own keys in parallel.
	var voteTxErr error
	var voteTxMu sync.Mutex
	for s := 0; s < 4; s++ {
		s := s
		wg.Add(1)
		go func() {
			defer wg.Done()
			txRes, err := e.chain.CastVote(ctx, seats[s].KeyRole, tableID, votes[s])
			if err != nil {
				voteTxMu.Lock()
				if voteTxErr == nil {
					voteTxErr = fmt.Errorf("CastVote S%d: %w", s, err)
				}
				voteTxMu.Unlock()
				return
			}
			recordTx(txRes)
			voteTxMu.Lock()
			txHashes[fmt.Sprintf("voteSeat%d", s)] = txRes.Hash
			voteTxMu.Unlock()
			emit("chain_tx", map[string]any{"kind": "vote", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
		}()
	}
	wg.Wait()
	if voteTxErr != nil {
		return nil, abortMatch("Voting", voteTxErr)
	}

	// 5. Reveal & Settlement on-chain.
	emit("phase_changed", map[string]any{"phase": "reveal"})
	revealTx, err := e.chain.Reveal(ctx, tableID, imposterSeat, scenario.Secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt)
	if err != nil {
		return nil, abortMatch("Reveal", err)
	}
	recordTx(revealTx)
	txHashes["reveal"] = revealTx.Hash
	emit("chain_tx", map[string]any{"kind": "reveal", "hash": revealTx.Hash, "status": "confirmed"})

	leakers := detectLeakers(transcript, imposterSeat, scenario.Secret, scenario.Forbidden)
	accused, voteCounts := tallyVotes(votes)
	insidersWin := (accused != -1 && accused == imposterSeat)

	emit("reveal", map[string]any{
		"imposterSeat":  imposterSeat,
		"secret":        scenario.Secret,
		"forbidden":     scenario.Forbidden,
		"personalities": pIDs[:],
		"leakers":       leakers,
		"commit":        commit,
		"salt":          salt,
	})

	tableURL := e.chain.TableURL(tableID)
	explorerURL := e.chain.TxExplorerURL(revealTx.Hash)
	emit("settled", map[string]any{
		"accused":     accused,
		"insidersWin": insidersWin,
		"votes":       votes[:],
		"voteCounts":  voteCounts[:],
		"txHashes":    txHashes,
		"tableUrl":    tableURL,
		"explorerUrl": explorerURL,
	})

	winnerStr := "imposter"
	if insidersWin {
		winnerStr = "insiders"
	}
	if e.store != nil {
		_ = e.store.SettleMatch(context.Background(), req.MatchID, winnerStr, accused, imposterSeat, scenario.Secret)
	}

	return &MatchOutcome{
		MatchID:      req.MatchID,
		TableID:      tableID,
		Mode:         req.Mode,
		ImposterSeat: imposterSeat,
		Accused:      accused,
		InsidersWin:  insidersWin,
		Leakers:      leakers,
		Votes:        voteCounts,
		Commit:       commit,
		Salt:         salt,
		TableURL:     tableURL,
		ExplorerURL:  explorerURL,
		TxCount:      int(txCount.Load()),
		TotalGasUsed: totalGasUsed.Load(),
		Events:       events,
	}, nil
}

type turnErrHook func(error) (status string, hardStop bool)

func (e *Engine) askWithRetry(ctx context.Context, capFn func() error, v SeatView, onErr turnErrHook, onOK func()) (AskMove, string, error) {
	retryHint := ""
	lastStatus := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return AskMove{}, "", err
		}
		m, err := e.provider.Ask(ctx, v, retryHint)
		if err == nil {
			if onOK != nil {
				onOK()
			}
			txt := SanitizeText(m.Text, MaxTextRunes)
			if txt != "" && m.Target >= 0 && m.Target < 4 && m.Target != v.SeatIdx {
				return AskMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Target:  m.Target,
					Text:    txt,
				}, "", nil
			}
			e.logger.Warn("llm turn output invalid",
				"kind", "ask",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
			)
			retryHint = fmt.Sprintf("Previous output was invalid. Return JSON {\"thought\":\"...\",\"target\":<0-3, not %d>,\"text\":\"<=200 chars, non-empty\"}.", v.SeatIdx)
		} else {
			e.logger.Warn("llm turn attempt failed",
				"kind", "ask",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
				"err", err,
			)
			if onErr != nil {
				if st, hard := onErr(err); st != "" {
					lastStatus = st
					if hard {
						break
					}
				}
			}
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, target, text."
		}
	}
	reason := "invalid_or_timeout_ask"
	if lastStatus != "" {
		reason = lastStatus + "_ask"
	}
	return AskMove{
		Thought: "Lost my train of thought.",
		Target:  randomOtherSeat(v.SeatIdx),
		Text:    FallbackText,
	}, reason, nil
}

func (e *Engine) answerWithRetry(ctx context.Context, capFn func() error, v SeatView, onErr turnErrHook, onOK func()) (TextMove, string, error) {
	retryHint := ""
	lastStatus := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return TextMove{}, "", err
		}
		m, err := e.provider.Answer(ctx, v, retryHint)
		if err == nil {
			if onOK != nil {
				onOK()
			}
			txt := SanitizeText(m.Text, MaxTextRunes)
			if txt != "" {
				return TextMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Text:    txt,
				}, "", nil
			}
			e.logger.Warn("llm turn output invalid",
				"kind", "answer",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
			)
			retryHint = "Previous answer text was empty. Return JSON {\"thought\":\"...\",\"text\":\"<=200 chars, non-empty\"}."
		} else {
			e.logger.Warn("llm turn attempt failed",
				"kind", "answer",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
				"err", err,
			)
			if onErr != nil {
				if st, hard := onErr(err); st != "" {
					lastStatus = st
					if hard {
						break
					}
				}
			}
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, text."
		}
	}
	reason := "invalid_or_timeout_answer"
	if lastStatus != "" {
		reason = lastStatus + "_answer"
	}
	return TextMove{Thought: "Drawing a blank.", Text: FallbackText}, reason, nil
}

func (e *Engine) discussWithRetry(ctx context.Context, capFn func() error, v SeatView, onErr turnErrHook, onOK func()) (TextMove, string, error) {
	retryHint := ""
	lastStatus := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return TextMove{}, "", err
		}
		m, err := e.provider.Discuss(ctx, v, retryHint)
		if err == nil {
			if onOK != nil {
				onOK()
			}
			txt := SanitizeText(m.Text, MaxTextRunes)
			if txt != "" {
				return TextMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Text:    txt,
				}, "", nil
			}
			e.logger.Warn("llm turn output invalid",
				"kind", "discuss",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
			)
			retryHint = "Previous discussion text was empty. Return JSON {\"thought\":\"...\",\"text\":\"<=200 chars, non-empty\"}."
		} else {
			e.logger.Warn("llm turn attempt failed",
				"kind", "discuss",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
				"err", err,
			)
			if onErr != nil {
				if st, hard := onErr(err); st != "" {
					lastStatus = st
					if hard {
						break
					}
				}
			}
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, text."
		}
	}
	reason := "invalid_or_timeout_discuss"
	if lastStatus != "" {
		reason = lastStatus + "_discuss"
	}
	return TextMove{Thought: "Quiet for this round.", Text: FallbackText}, reason, nil
}

func (e *Engine) pollWithRetry(ctx context.Context, capFn func() error, v SeatView, onErr turnErrHook, onOK func()) (PollMove, string, error) {
	retryHint := ""
	lastStatus := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return PollMove{}, "", err
		}
		m, err := e.provider.Poll(ctx, v, retryHint)
		if err == nil {
			if onOK != nil {
				onOK()
			}
			if m.Suspect >= 0 && m.Suspect < 4 && m.Suspect != v.SeatIdx && m.Confidence >= 1 && m.Confidence <= 5 {
				return PollMove{
					Thought:    SanitizeText(m.Thought, MaxThoughtRunes),
					Suspect:    m.Suspect,
					Confidence: m.Confidence,
				}, "", nil
			}
			e.logger.Warn("llm turn output invalid",
				"kind", "poll",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
			)
			retryHint = fmt.Sprintf("Return JSON {\"thought\":\"...\",\"suspect\":<0-3, not %d>,\"confidence\":<1-5>}.", v.SeatIdx)
		} else {
			e.logger.Warn("llm turn attempt failed",
				"kind", "poll",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
				"err", err,
			)
			if onErr != nil {
				if st, hard := onErr(err); st != "" {
					lastStatus = st
					if hard {
						break
					}
				}
			}
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, suspect, confidence."
		}
	}
	reason := "invalid_or_timeout_poll"
	if lastStatus != "" {
		reason = lastStatus + "_poll"
	}
	return PollMove{
		Thought:    "Not sure who to suspect.",
		Suspect:    randomOtherSeat(v.SeatIdx),
		Confidence: 1,
	}, reason, nil
}

func (e *Engine) voteWithRetry(ctx context.Context, capFn func() error, v SeatView, onErr turnErrHook, onOK func()) (VoteMove, string, error) {
	retryHint := ""
	lastStatus := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return VoteMove{}, "", err
		}
		m, err := e.provider.Vote(ctx, v, retryHint)
		if err == nil {
			if onOK != nil {
				onOK()
			}
			if m.Suspect >= 0 && m.Suspect < 4 && m.Suspect != v.SeatIdx {
				return VoteMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Suspect: m.Suspect,
				}, "", nil
			}
			e.logger.Warn("llm turn output invalid",
				"kind", "vote",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
			)
			retryHint = fmt.Sprintf("Return JSON {\"thought\":\"...\",\"suspect\":<0-3, not %d>}.", v.SeatIdx)
		} else {
			e.logger.Warn("llm turn attempt failed",
				"kind", "vote",
				"match_id", v.MatchID,
				"seat", v.SeatIdx,
				"model", v.Seats[v.SeatIdx].ModelSlug,
				"attempt", attempt+1,
				"err", err,
			)
			if onErr != nil {
				if st, hard := onErr(err); st != "" {
					lastStatus = st
					if hard {
						break
					}
				}
			}
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, suspect."
		}
	}
	reason := "invalid_or_timeout_vote"
	if lastStatus != "" {
		reason = lastStatus + "_vote"
	}
	return VoteMove{
		Thought: "Taking a wild guess.",
		Suspect: randomOtherSeat(v.SeatIdx),
	}, reason, nil
}

func friendlyRoundPhaseLabel(phase string, round int) string {
	switch phase {
	case "questions":
		return fmt.Sprintf("Questions Round %d", round)
	case "discussion":
		return fmt.Sprintf("Discussion Round %d", round)
	case "polling":
		return fmt.Sprintf("Suspicion Poll %d", round)
	case "voting":
		return "Final Vote"
	default:
		return "the round"
	}
}

func (e *Engine) pickScenario(forcedID string) content.Scenario {
	if forcedID != "" {
		for _, s := range e.content.Scenarios {
			if s.ID == forcedID {
				return s
			}
		}
	}
	return e.content.Scenarios[cryptoRandInt(len(e.content.Scenarios))]
}

// dealPersonalities randomly picks 4 distinct personalities from the 8-personality pool
// using crypto/rand and re-draws up to 6 times to avoid repeating any of the last 3 combinations.
func (e *Engine) dealPersonalities() [4]content.Personality {
	e.dealMu.Lock()
	defer e.dealMu.Unlock()

	var picked [4]content.Personality
	var sig string

	for attempt := 0; attempt < 6; attempt++ {
		pool := make([]content.Personality, len(e.content.Personalities))
		copy(pool, e.content.Personalities)
		for i := len(pool) - 1; i > 0; i-- {
			j := cryptoRandInt(i + 1)
			pool[i], pool[j] = pool[j], pool[i]
		}
		picked = [4]content.Personality{pool[0], pool[1], pool[2], pool[3]}

		sortedIDs := []string{picked[0].ID, picked[1].ID, picked[2].ID, picked[3].ID}
		sort.Strings(sortedIDs)
		sig = strings.Join(sortedIDs, ",")

		repeated := false
		for _, prev := range e.recentDeals {
			if prev == sig {
				repeated = true
				break
			}
		}
		if !repeated {
			break
		}
	}

	e.recentDeals = append(e.recentDeals, sig)
	if len(e.recentDeals) > 3 {
		e.recentDeals = e.recentDeals[len(e.recentDeals)-3:]
	}
	return picked
}

func detectLeakers(transcript []PublicMessage, imposterSeat int, secret string, forbidden []string) []int {
	terms := make([]string, 0, 1+len(forbidden))
	if s := strings.ToLower(strings.TrimSpace(secret)); s != "" {
		terms = append(terms, s)
	}
	for _, w := range forbidden {
		if wl := strings.ToLower(strings.TrimSpace(w)); wl != "" {
			terms = append(terms, wl)
		}
	}
	var leaked [4]bool
	for _, m := range transcript {
		if m.From == imposterSeat || m.From < 0 || m.From >= 4 || leaked[m.From] {
			continue
		}
		tl := strings.ToLower(m.Text)
		for _, term := range terms {
			if strings.Contains(tl, term) {
				leaked[m.From] = true
				break
			}
		}
	}
	leakers := make([]int, 0)
	for i := 0; i < 4; i++ {
		if leaked[i] {
			leakers = append(leakers, i)
		}
	}
	return leakers
}

func tallyVotes(votes [4]int) (int, [4]int) {
	var counts [4]int
	for _, v := range votes {
		if v >= 0 && v < 4 {
			counts[v]++
		}
	}
	maxVotes := -1
	accused := -1
	tied := false
	for i := 0; i < 4; i++ {
		if counts[i] > maxVotes {
			maxVotes = counts[i]
			accused = i
			tied = false
		} else if counts[i] == maxVotes {
			tied = true
		}
	}
	if tied {
		return -1, counts
	}
	return accused, counts
}

func cryptoRandInt(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func randomOtherSeat(self int) int {
	offset := 1 + cryptoRandInt(3)
	return (self + offset) % 4
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// FriendlyAbortReason converts internal chain/engine errors into plain-English user messages.
// Raw technical details (RPC URLs, deadlines, Go error chains) are logged on the server only.
func FriendlyAbortReason(step, chainID string, err error) string {
	if strings.TrimSpace(chainID) == "" {
		chainID = "Gno.land"
	}
	lower := ""
	if err != nil {
		lower = strings.ToLower(err.Error())
	}

	if errors.Is(err, context.Canceled) {
		return "Match ended early by the table host."
	}
	if strings.Contains(lower, "wall-clock") || (step == "LLM" && errors.Is(err, context.DeadlineExceeded)) {
		return "This match ran past its time limit and was closed. Partial transcript archived."
	}
	if strings.Contains(lower, "max llm calls") {
		return "This match reached the turn limit and was closed cleanly."
	}
	if strings.Contains(lower, "insufficient coins") ||
		strings.Contains(lower, "insufficient funds") ||
		strings.Contains(lower, "lockstoragedeposit") {
		if step == "" || step == "CreateTable" {
			return fmt.Sprintf("Could not open the table because the %s house wallet needs more GNOT to cover the on-chain storage deposit. Please try again after the tavern wallet is refilled.", chainID)
		}
		return fmt.Sprintf("Could not complete %s because the %s house wallet needs more GNOT to cover the on-chain storage deposit. The partial match has been archived.", friendlyStepLabel(step), chainID)
	}
	if strings.Contains(lower, "out of gas") {
		if step == "Reveal" {
			return fmt.Sprintf("Could not finalize the reveal on %s due to transaction gas limits. The partial match has been archived.", chainID)
		}
		return fmt.Sprintf("A transaction on %s ran out of gas during %s. The partial match has been archived.", chainID, friendlyStepLabel(step))
	}
	if strings.Contains(lower, "step deadline expired") {
		return fmt.Sprintf("The on-chain turn timer on %s expired while waiting for the network. The partial match has been archived.", chainID)
	}

	switch step {
	case "CreateTable":
		return fmt.Sprintf("Could not open the table on %s after several retries because the network was busy. Please try dealing again shortly.", chainID)
	case "Reveal":
		return fmt.Sprintf("Could not finalize the reveal on %s after several retries. The partial match has been archived.", chainID)
	case "LLM":
		return "One of the AI models could not complete its turn in time. The partial match has been archived."
	default:
		if step != "" {
			return fmt.Sprintf("Lost connection to %s during %s after several retries. The partial match has been archived.", chainID, friendlyStepLabel(step))
		}
		return fmt.Sprintf("The table had to close early due to a temporary %s or server issue. Please try dealing again.", chainID)
	}
}

func friendlyStepLabel(step string) string {
	s := strings.TrimSpace(step)
	if s == "" {
		return "the match"
	}
	return s
}
