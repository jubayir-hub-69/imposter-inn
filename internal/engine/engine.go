package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

func New(
	bundle *content.Bundle,
	chainClient ChainBackend,
	st *store.Store,
	provider AgentProvider,
	maxLLMCalls int,
	wallClockCap time.Duration,
	logger *slog.Logger,
) *Engine {
	if maxLLMCalls <= 0 {
		maxLLMCalls = 110
	}
	if wallClockCap <= 0 {
		wallClockCap = 12 * time.Minute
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
		seq++
		ev := Event{
			Seq:     seq,
			T:       time.Since(start).Milliseconds(),
			Type:    evType,
			Payload: raw,
		}
		events = append(events, ev)
		seqMu.Unlock()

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

	abortMatch := func(reason string) error {
		emit("aborted", map[string]any{"reason": reason})
		if e.store != nil {
			_ = e.store.AbortMatch(context.Background(), req.MatchID)
		}
		return fmt.Errorf("match aborted: %s", reason)
	}

	// 1. CreateTable on-chain with SHA-256 pre-play commitment.
	modeInt := ModeToInt(req.Mode)
	tableID, commit, createTx, err := e.chain.CreateTableWithCommit(
		ctx, modeInt, seatAddrs, agentIDs, modelLabels, sources,
		func(tid int) string {
			return ComputeCommitment(tid, modeInt, imposterSeat, scenario.Secret, hintOrAlt, forbiddenCSV, personalitiesCSV, salt)
		},
	)
	if err != nil {
		return nil, abortMatch("CreateTable failed: " + err.Error())
	}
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
		for s := 0; s < 4; s++ {
			qMove, fbReason, err := e.askWithRetry(ctx, checkCallCap, makeView(s, r, -1, ""))
			if err != nil {
				return nil, abortMatch(err.Error())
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
				return nil, abortMatch(fmt.Sprintf("Ask R%d S%d failed: %v", r, s, err))
			}
			emit("chain_tx", map[string]any{"kind": "ask", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
			transcript = append(transcript, PublicMessage{Kind: "question", Round: r, From: s, To: qMove.Target, Text: qMove.Text})

			// Answer from target seat
			target := qMove.Target
			aMove, fbReason, err := e.answerWithRetry(ctx, checkCallCap, makeView(target, r, s, qMove.Text))
			if err != nil {
				return nil, abortMatch(err.Error())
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
				return nil, abortMatch(fmt.Sprintf("Answer R%d S%d failed: %v", r, target, err))
			}
			emit("chain_tx", map[string]any{"kind": "answer", "seat": target, "hash": txRes.Hash, "status": "confirmed"})
			transcript = append(transcript, PublicMessage{Kind: "answer", Round: r, From: target, To: s, Text: aMove.Text})
		}
	}

	// 3. Discussion (3 rounds, rotating start seat) + Independent Parallel Suspicion Polls.
	for r := 1; r <= DiscussionRounds; r++ {
		emit("phase_changed", map[string]any{"phase": "discussion", "round": r})
		startSeat := (r - 1) % 4
		for turn := 0; turn < 4; turn++ {
			s := (startSeat + turn) % 4
			dMove, fbReason, err := e.discussWithRetry(ctx, checkCallCap, makeView(s, r, -1, ""))
			if err != nil {
				return nil, abortMatch(err.Error())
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
				return nil, abortMatch(fmt.Sprintf("Say R%d S%d failed: %v", r, s, err))
			}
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
				pm, fb, err := e.pollWithRetry(ctx, checkCallCap, v)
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
			return nil, abortMatch(pollErr.Error())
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
				emit("chain_tx", map[string]any{"kind": "poll", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
			}()
		}
		wg.Wait()
		if txErr != nil {
			return nil, abortMatch(txErr.Error())
		}
	}

	// 4. Independent parallel voting.
	emit("phase_changed", map[string]any{"phase": "voting"})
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
			vm, fb, err := e.voteWithRetry(ctx, checkCallCap, v)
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
		return nil, abortMatch(vErr.Error())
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
			voteTxMu.Lock()
			txHashes[fmt.Sprintf("voteSeat%d", s)] = txRes.Hash
			voteTxMu.Unlock()
			emit("chain_tx", map[string]any{"kind": "vote", "seat": s, "hash": txRes.Hash, "status": "confirmed"})
		}()
	}
	wg.Wait()
	if voteTxErr != nil {
		return nil, abortMatch(voteTxErr.Error())
	}

	// 5. Reveal & Settlement on-chain.
	emit("phase_changed", map[string]any{"phase": "reveal"})
	revealTx, err := e.chain.Reveal(ctx, tableID, imposterSeat, scenario.Secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt)
	if err != nil {
		return nil, abortMatch("Reveal failed: " + err.Error())
	}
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
		Events:       events,
	}, nil
}

func (e *Engine) askWithRetry(ctx context.Context, capFn func() error, v SeatView) (AskMove, string, error) {
	retryHint := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return AskMove{}, "", err
		}
		m, err := e.provider.Ask(ctx, v, retryHint)
		if err == nil {
			txt := SanitizeText(m.Text, MaxTextRunes)
			if txt != "" && m.Target >= 0 && m.Target < 4 && m.Target != v.SeatIdx {
				return AskMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Target:  m.Target,
					Text:    txt,
				}, "", nil
			}
			retryHint = fmt.Sprintf("Previous output was invalid. Return JSON {\"thought\":\"...\",\"target\":<0-3, not %d>,\"text\":\"<=200 chars, non-empty\"}.", v.SeatIdx)
		} else {
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, target, text."
		}
	}
	return AskMove{
		Thought: "Lost my train of thought.",
		Target:  randomOtherSeat(v.SeatIdx),
		Text:    FallbackText,
	}, "invalid_or_timeout_ask", nil
}

func (e *Engine) answerWithRetry(ctx context.Context, capFn func() error, v SeatView) (TextMove, string, error) {
	retryHint := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return TextMove{}, "", err
		}
		m, err := e.provider.Answer(ctx, v, retryHint)
		if err == nil {
			txt := SanitizeText(m.Text, MaxTextRunes)
			if txt != "" {
				return TextMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Text:    txt,
				}, "", nil
			}
			retryHint = "Previous answer text was empty. Return JSON {\"thought\":\"...\",\"text\":\"<=200 chars, non-empty\"}."
		} else {
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, text."
		}
	}
	return TextMove{Thought: "Drawing a blank.", Text: FallbackText}, "invalid_or_timeout_answer", nil
}

func (e *Engine) discussWithRetry(ctx context.Context, capFn func() error, v SeatView) (TextMove, string, error) {
	retryHint := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return TextMove{}, "", err
		}
		m, err := e.provider.Discuss(ctx, v, retryHint)
		if err == nil {
			txt := SanitizeText(m.Text, MaxTextRunes)
			if txt != "" {
				return TextMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Text:    txt,
				}, "", nil
			}
			retryHint = "Previous discussion text was empty. Return JSON {\"thought\":\"...\",\"text\":\"<=200 chars, non-empty\"}."
		} else {
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, text."
		}
	}
	return TextMove{Thought: "Quiet for this round.", Text: FallbackText}, "invalid_or_timeout_discuss", nil
}

func (e *Engine) pollWithRetry(ctx context.Context, capFn func() error, v SeatView) (PollMove, string, error) {
	retryHint := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return PollMove{}, "", err
		}
		m, err := e.provider.Poll(ctx, v, retryHint)
		if err == nil {
			if m.Suspect >= 0 && m.Suspect < 4 && m.Suspect != v.SeatIdx && m.Confidence >= 1 && m.Confidence <= 5 {
				return PollMove{
					Thought:    SanitizeText(m.Thought, MaxThoughtRunes),
					Suspect:    m.Suspect,
					Confidence: m.Confidence,
				}, "", nil
			}
			retryHint = fmt.Sprintf("Return JSON {\"thought\":\"...\",\"suspect\":<0-3, not %d>,\"confidence\":<1-5>}.", v.SeatIdx)
		} else {
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, suspect, confidence."
		}
	}
	return PollMove{
		Thought:    "Not sure who to suspect.",
		Suspect:    randomOtherSeat(v.SeatIdx),
		Confidence: 1,
	}, "invalid_or_timeout_poll", nil
}

func (e *Engine) voteWithRetry(ctx context.Context, capFn func() error, v SeatView) (VoteMove, string, error) {
	retryHint := ""
	for attempt := 0; attempt < 2; attempt++ {
		if err := capFn(); err != nil {
			return VoteMove{}, "", err
		}
		m, err := e.provider.Vote(ctx, v, retryHint)
		if err == nil {
			if m.Suspect >= 0 && m.Suspect < 4 && m.Suspect != v.SeatIdx {
				return VoteMove{
					Thought: SanitizeText(m.Thought, MaxThoughtRunes),
					Suspect: m.Suspect,
				}, "", nil
			}
			retryHint = fmt.Sprintf("Return JSON {\"thought\":\"...\",\"suspect\":<0-3, not %d>}.", v.SeatIdx)
		} else {
			retryHint = "Previous output failed to parse. Return strict JSON only with keys thought, suspect."
		}
	}
	return VoteMove{
		Thought: "Taking a wild guess.",
		Suspect: randomOtherSeat(v.SeatIdx),
	}, "invalid_or_timeout_vote", nil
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
