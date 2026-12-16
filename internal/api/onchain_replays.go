package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"imposter-inn/internal/content"
	"imposter-inn/internal/store"
)

const (
	onchainReplayMatchPrefix = "onchain-table-"
	onchainReplayScanTTL     = 30 * time.Second
	maxOnChainReplayScan     = 12
)

// chainRenderBackend is an optional capability implemented by live chain.Client.
// Keeping it separate from ChainQueryBackend avoids breaking existing test doubles.
type chainRenderBackend interface {
	Render(ctx context.Context, subpath string) (string, error)
}

type hydratedReplay struct {
	match  store.MatchRecord
	events []store.StoredEvent
}

type onchainReplayCache struct {
	fetchMu    sync.Mutex
	mu         sync.RWMutex
	tables     map[int]*hydratedReplay // settled tables are immutable on chain
	lastNextID int
	lastScan   time.Time
}

func (c *onchainReplayCache) invalidate() {
	c.mu.Lock()
	c.lastScan = time.Time{}
	c.mu.Unlock()
}

func (c *onchainReplayCache) snapshotRecords() []store.MatchRecord {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.tables) == 0 {
		return nil
	}
	ids := make([]int, 0, len(c.tables))
	for id := range c.tables {
		ids = append(ids, id)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(ids)))
	out := make([]store.MatchRecord, 0, len(ids))
	for _, id := range ids {
		out = append(out, c.tables[id].match)
	}
	return out
}

func (c *onchainReplayCache) getTable(tableID int) (*hydratedReplay, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	h, ok := c.tables[tableID]
	return h, ok
}

func parseOnChainMatchID(matchID string) (int, bool) {
	if !strings.HasPrefix(matchID, onchainReplayMatchPrefix) {
		return 0, false
	}
	idStr := strings.TrimPrefix(matchID, onchainReplayMatchPrefix)
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseNextTableIDAminoJSON(raw string) (int, error) {
	var env struct {
		Results []aminoField `json:"results"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return 0, fmt.Errorf("decode NextTableID amino json: %w", err)
	}
	if len(env.Results) == 0 {
		return 0, nil
	}
	return decodeAminoInt(env.Results[0]), nil
}

func (s *Server) listOnChainReplays(ctx context.Context) []store.MatchRecord {
	if s.chainQuery == nil || !s.isChainReady() {
		return nil
	}
	rb, ok := s.chainQuery.(chainRenderBackend)
	if !ok {
		return nil
	}

	s.replayCache.mu.RLock()
	fresh := !s.replayCache.lastScan.IsZero() && time.Since(s.replayCache.lastScan) < onchainReplayScanTTL
	s.replayCache.mu.RUnlock()
	if fresh {
		return s.replayCache.snapshotRecords()
	}

	s.replayCache.fetchMu.Lock()
	defer s.replayCache.fetchMu.Unlock()

	s.replayCache.mu.RLock()
	fresh = !s.replayCache.lastScan.IsZero() && time.Since(s.replayCache.lastScan) < onchainReplayScanTTL
	s.replayCache.mu.RUnlock()
	if fresh {
		return s.replayCache.snapshotRecords()
	}

	qctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	rawNext, err := s.chainQuery.EvalJSON(qctx, "NextTableID()")
	if err != nil {
		s.logger.Debug("on-chain replay scan NextTableID failed", "err", err)
		return s.replayCache.snapshotRecords()
	}
	nextID, err := parseNextTableIDAminoJSON(rawNext)
	if err != nil || nextID <= 1 {
		s.replayCache.mu.Lock()
		s.replayCache.lastNextID = nextID
		s.replayCache.lastScan = time.Now()
		s.replayCache.mu.Unlock()
		return s.replayCache.snapshotRecords()
	}

	minID := nextID - maxOnChainReplayScan
	if minID < 1 {
		minID = 1
	}

	for tid := nextID - 1; tid >= minID; tid-- {
		if _, cached := s.replayCache.getTable(tid); cached {
			continue
		}
		md, rErr := rb.Render(qctx, fmt.Sprintf("table/%d", tid))
		if rErr != nil {
			s.logger.Debug("on-chain replay render failed", "table_id", tid, "err", rErr)
			continue
		}
		hydrated, ok := parseOnChainTableRender(
			tid,
			md,
			s.chainQuery.RealmPath(),
			s.chainQuery.ChainID(),
			s.chainQuery.RealmURL(),
			s.bundle,
		)
		if !ok {
			continue
		}
		s.replayCache.mu.Lock()
		if s.replayCache.tables == nil {
			s.replayCache.tables = make(map[int]*hydratedReplay)
		}
		s.replayCache.tables[tid] = hydrated
		s.replayCache.mu.Unlock()
	}

	s.replayCache.mu.Lock()
	s.replayCache.lastNextID = nextID
	s.replayCache.lastScan = time.Now()
	s.replayCache.mu.Unlock()

	return s.replayCache.snapshotRecords()
}

func (s *Server) getOnChainReplay(ctx context.Context, matchID string) (store.MatchRecord, []store.StoredEvent, bool) {
	tid, ok := parseOnChainMatchID(matchID)
	if !ok || s.chainQuery == nil || !s.isChainReady() {
		return store.MatchRecord{}, nil, false
	}
	if h, cached := s.replayCache.getTable(tid); cached {
		return h.match, h.events, true
	}
	rb, ok := s.chainQuery.(chainRenderBackend)
	if !ok {
		return store.MatchRecord{}, nil, false
	}
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	md, err := rb.Render(qctx, fmt.Sprintf("table/%d", tid))
	if err != nil {
		return store.MatchRecord{}, nil, false
	}
	hydrated, parsed := parseOnChainTableRender(
		tid,
		md,
		s.chainQuery.RealmPath(),
		s.chainQuery.ChainID(),
		s.chainQuery.RealmURL(),
		s.bundle,
	)
	if !parsed {
		return store.MatchRecord{}, nil, false
	}
	s.replayCache.mu.Lock()
	if s.replayCache.tables == nil {
		s.replayCache.tables = make(map[int]*hydratedReplay)
	}
	s.replayCache.tables[tid] = hydrated
	s.replayCache.mu.Unlock()
	return hydrated.match, hydrated.events, true
}

func mergeOnChainReplays(local, chain []store.MatchRecord, mode, statusFilter string, limit int) []store.MatchRecord {
	if statusFilter == "aborted" || len(chain) == 0 {
		if local == nil {
			return []store.MatchRecord{}
		}
		return local
	}
	seenTables := make(map[int]bool, len(local))
	out := make([]store.MatchRecord, 0, len(local)+len(chain))
	for _, r := range local {
		out = append(out, r)
		if r.TableID > 0 {
			seenTables[r.TableID] = true
		}
	}
	for _, r := range chain {
		if r.TableID > 0 && seenTables[r.TableID] {
			continue
		}
		if mode != "" && r.Mode != mode {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].FinishedAt != out[j].FinishedAt && out[i].FinishedAt > 0 && out[j].FinishedAt > 0 {
			return out[i].FinishedAt > out[j].FinishedAt
		}
		if out[i].TableID != out[j].TableID {
			return out[i].TableID > out[j].TableID
		}
		return out[i].CreatedAt > out[j].CreatedAt
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// --- Deterministic parser for realm/imposterinn Render("table/<id>") ---

var (
	reSeatRow     = regexp.MustCompile(`^\|\s*([0-3])\s*\|\s*\[([^\]]+)\]\([^)]*\)\s*\|\s*([^|]+?)\s*\|\s*([^|]+?)\s*\|\s*` + "`" + `([^` + "`" + `]+)` + "`" + `\s*\|$`)
	reQuestionRow = regexp.MustCompile(`^-\s+\*\*R(\d+)\s+([QA])\*\*\s+Seat\s+([0-3])\s*->\s*Seat\s+([0-3]):\s*(.*)$`)
	reDiscussRow  = regexp.MustCompile(`^-\s+\*\*R(\d+)\*\*\s+Seat\s+([0-3]):\s*(.*)$`)
	rePollCell    = regexp.MustCompile(`Seat\s+([0-3])\s*\((\d)/5\)`)
	reVoteRow     = regexp.MustCompile(`^\|\s*Seat\s+([0-3])\s*\|\s*Seat\s+([0-3])\s*\|$`)
	reSeatNum     = regexp.MustCompile(`Seat\s+([0-3])`)
)

func unescapeGnoMarkdown(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '|', '~', '<', '>', '&':
				b.WriteByte(next)
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

type parsedSeatRow struct {
	idx    int
	agent  string
	label  string
	source string
	addr   string
}

type parsedQARow struct {
	round int
	kind  string // "Q" | "A"
	from  int
	to    int
	text  string
}

type parsedDiscussRow struct {
	round int
	seat  int
	text  string
}

type parsedPollEntry struct {
	seat       int
	suspect    int
	confidence int
}

func parseOnChainTableRender(
	tableID int,
	md string,
	realmPath, chainID, realmURL string,
	bundle *content.Bundle,
) (*hydratedReplay, bool) {
	if !strings.Contains(md, "Phase: **Settled**") || !strings.Contains(md, "## Reveal and Verification") {
		return nil, false
	}
	if strings.Contains(md, "_Transcript was pruned from active state") {
		return nil, false
	}

	mode := "knowing"
	if strings.Contains(md, "Mode: **Chaos**") {
		mode = "chaos"
	}

	var (
		commit        string
		seats         [4]parsedSeatRow
		seatSeen      [4]bool
		qaRows        []parsedQARow
		discussRows   []parsedDiscussRow
		pollsByRound  = make(map[int][]parsedPollEntry)
		votes         = [4]int{-1, -1, -1, -1}
		winnerStr     string
		imposterSeat  = -1
		accused       = -1
		secret        string
		hintOrAlt     string
		forbidden     []string
		personalities []string
		leakers       []int
		salt          string
	)

	section := ""
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "## Seats"):
			section = "seats"
			continue
		case strings.HasPrefix(line, "### Questions"):
			section = "questions"
			continue
		case strings.HasPrefix(line, "### Discussion"):
			section = "discussion"
			continue
		case strings.HasPrefix(line, "## Suspicion Polls"):
			section = "polls"
			continue
		case strings.HasPrefix(line, "## Votes"):
			section = "votes"
			continue
		case strings.HasPrefix(line, "## Reveal and Verification"):
			section = "reveal"
			continue
		}

		if strings.HasPrefix(line, "Commit: `") && strings.HasSuffix(line, "`") {
			commit = strings.TrimSuffix(strings.TrimPrefix(line, "Commit: `"), "`")
			continue
		}

		switch section {
		case "seats":
			if m := reSeatRow.FindStringSubmatch(line); len(m) == 6 {
				idx, _ := strconv.Atoi(m[1])
				seats[idx] = parsedSeatRow{
					idx:    idx,
					agent:  unescapeGnoMarkdown(strings.TrimSpace(m[2])),
					label:  unescapeGnoMarkdown(strings.TrimSpace(m[3])),
					source: unescapeGnoMarkdown(strings.TrimSpace(m[4])),
					addr:   strings.TrimSpace(m[5]),
				}
				seatSeen[idx] = true
			}
		case "questions":
			if m := reQuestionRow.FindStringSubmatch(line); len(m) == 6 {
				rnd, _ := strconv.Atoi(m[1])
				from, _ := strconv.Atoi(m[3])
				to, _ := strconv.Atoi(m[4])
				qaRows = append(qaRows, parsedQARow{
					round: rnd,
					kind:  m[2],
					from:  from,
					to:    to,
					text:  unescapeGnoMarkdown(strings.TrimSpace(m[5])),
				})
			}
		case "discussion":
			if m := reDiscussRow.FindStringSubmatch(line); len(m) == 4 {
				rnd, _ := strconv.Atoi(m[1])
				seat, _ := strconv.Atoi(m[2])
				discussRows = append(discussRows, parsedDiscussRow{
					round: rnd,
					seat:  seat,
					text:  unescapeGnoMarkdown(strings.TrimSpace(m[3])),
				})
			}
		case "polls":
			if strings.HasPrefix(line, "| Round ") {
				parts := strings.Split(strings.Trim(line, "|"), "|")
				if len(parts) >= 5 {
					rndStr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(parts[0]), "Round"))
					rnd, err := strconv.Atoi(rndStr)
					if err == nil && rnd > 0 {
						for seatIdx := 0; seatIdx < 4; seatIdx++ {
							cell := strings.TrimSpace(parts[seatIdx+1])
							if pm := rePollCell.FindStringSubmatch(cell); len(pm) == 3 {
								susp, _ := strconv.Atoi(pm[1])
								conf, _ := strconv.Atoi(pm[2])
								pollsByRound[rnd] = append(pollsByRound[rnd], parsedPollEntry{
									seat:       seatIdx,
									suspect:    susp,
									confidence: conf,
								})
							}
						}
					}
				}
			}
		case "votes":
			if m := reVoteRow.FindStringSubmatch(line); len(m) == 3 {
				voter, _ := strconv.Atoi(m[1])
				target, _ := strconv.Atoi(m[2])
				votes[voter] = target
			}
		case "reveal":
			switch {
			case strings.HasPrefix(line, "- **Winner**: "):
				winnerStr = strings.TrimSpace(strings.TrimPrefix(line, "- **Winner**: "))
			case strings.HasPrefix(line, "- **Imposter Seat**: "):
				if m := reSeatNum.FindStringSubmatch(line); len(m) == 2 {
					imposterSeat, _ = strconv.Atoi(m[1])
				}
			case strings.HasPrefix(line, "- **Accused**: "):
				if m := reSeatNum.FindStringSubmatch(line); len(m) == 2 {
					accused, _ = strconv.Atoi(m[1])
				} else {
					accused = -1
				}
			case strings.HasPrefix(line, "- **Secret**: "):
				secret = unescapeGnoMarkdown(strings.TrimSpace(strings.TrimPrefix(line, "- **Secret**: ")))
			case strings.HasPrefix(line, "- **Hint / Chaos Alt**: "):
				hintOrAlt = unescapeGnoMarkdown(strings.TrimSpace(strings.TrimPrefix(line, "- **Hint / Chaos Alt**: ")))
			case strings.HasPrefix(line, "- **Forbidden Words**: "):
				raw := unescapeGnoMarkdown(strings.TrimSpace(strings.TrimPrefix(line, "- **Forbidden Words**: ")))
				if raw != "" {
					for _, w := range strings.Split(raw, ",") {
						if t := strings.TrimSpace(w); t != "" {
							forbidden = append(forbidden, t)
						}
					}
				}
			case strings.HasPrefix(line, "- **Personalities**: "):
				raw := unescapeGnoMarkdown(strings.TrimSpace(strings.TrimPrefix(line, "- **Personalities**: ")))
				if raw != "" {
					for _, p := range strings.Split(raw, ",") {
						if t := strings.TrimSpace(p); t != "" {
							personalities = append(personalities, t)
						}
					}
				}
			case strings.HasPrefix(line, "- **Leakers (Spilled the beans)**: "):
				raw := strings.TrimSpace(strings.TrimPrefix(line, "- **Leakers (Spilled the beans)**: "))
				if !strings.EqualFold(raw, "None") {
					for _, m := range reSeatNum.FindAllStringSubmatch(raw, -1) {
						if len(m) == 2 {
							idx, _ := strconv.Atoi(m[1])
							leakers = append(leakers, idx)
						}
					}
				}
			case strings.HasPrefix(line, "- **Salt**: "):
				raw := strings.TrimSpace(strings.TrimPrefix(line, "- **Salt**: "))
				salt = strings.Trim(raw, "`")
			case strings.HasPrefix(line, "- **Verified Commit (SHA-256)**: "):
				raw := strings.TrimSpace(strings.TrimPrefix(line, "- **Verified Commit (SHA-256)**: "))
				if trimmed := strings.Trim(raw, "`"); trimmed != "" {
					commit = trimmed
				}
			}
		}
	}

	if !seatSeen[0] || !seatSeen[1] || !seatSeen[2] || !seatSeen[3] || imposterSeat < 0 {
		return nil, false
	}

	insidersWin := strings.EqualFold(winnerStr, "Insiders win")
	winner := "imposter"
	if insidersWin {
		winner = "insiders"
	}

	matchID := fmt.Sprintf("%s%d", onchainReplayMatchPrefix, tableID)
	tableURL := ""
	if strings.TrimSpace(realmURL) != "" {
		tableURL = fmt.Sprintf("%s:table/%d", strings.TrimRight(realmURL, "/"), tableID)
	}

	// Build personality lookup map from embedded bundle so names, avatars, and accents match live UI.
	persByID := make(map[string]content.Personality)
	agentTier := make(map[string]string)
	agentProv := make(map[string]string)
	if bundle != nil {
		for _, p := range bundle.Personalities {
			persByID[p.ID] = p
		}
		for _, a := range bundle.Roster {
			agentTier[a.ID] = a.Tier
			agentProv[a.ID] = a.Provider
		}
		for provID, hp := range bundle.HouseProviders {
			for _, m := range hp.Models {
				agentTier[m.ID] = m.Tier
				agentProv[m.ID] = provID
			}
		}
	}

	var events []store.StoredEvent
	seq := 0
	baseT := time.Now().UnixMilli() - int64(60*1000)
	emit := func(evType string, payload any) {
		seq++
		b, _ := json.Marshal(payload)
		events = append(events, store.StoredEvent{
			Seq:     seq,
			T:       baseT + int64(seq*250),
			Type:    evType,
			Payload: b,
		})
	}

	emit("match_created", map[string]any{
		"matchId":   matchID,
		"mode":      mode,
		"detective": false,
		"realmPath": realmPath,
		"chainId":   chainID,
		"tableId":   tableID,
	})

	seatInfos := make([]map[string]any, 4)
	for i := 0; i < 4; i++ {
		pid := ""
		if i < len(personalities) {
			pid = personalities[i]
		}
		pSpec := persByID[pid]
		nick := pSpec.Name
		if nick == "" {
			nick = fmt.Sprintf("Seat %d", i+1)
		}
		tier := agentTier[seats[i].agent]
		if tier == "" {
			tier = "strong"
		}
		prov := agentProv[seats[i].agent]
		src := seats[i].source
		if src != "byok" {
			src = "house"
		}
		seatInfos[i] = map[string]any{
			"idx":           i,
			"agentId":       seats[i].agent,
			"label":         seats[i].label,
			"nickname":      nick,
			"mascot":        pid,
			"avatar":        pSpec.Avatar,
			"personalityId": pid,
			"source":        src,
			"provider":      prov,
			"tier":          tier,
		}
	}
	emit("seats_assigned", map[string]any{"seats": seatInfos})

	for i := 0; i < 4; i++ {
		pid := ""
		if i < len(personalities) {
			pid = personalities[i]
		}
		pSpec := persByID[pid]
		emit("personality_dealt", map[string]any{
			"seat":          i,
			"personalityId": pid,
			"name":          pSpec.Name,
			"text":          pSpec.Instruction,
			"avatar":        pSpec.Avatar,
			"accentColor":   pSpec.AccentColor,
		})
	}

	hint := hintOrAlt
	alt := ""
	if mode == "chaos" {
		hint = ""
		alt = hintOrAlt
	}
	emit("roles", map[string]any{
		"imposterSeat": imposterSeat,
		"secret":       secret,
		"hint":         hint,
		"alt":          alt,
	})

	// Questions rounds
	curQRound := 0
	for _, q := range qaRows {
		if q.round != curQRound {
			curQRound = q.round
			emit("phase_changed", map[string]any{"phase": "questions", "round": curQRound})
		}
		if q.kind == "Q" {
			emit("question_asked", map[string]any{
				"seat":  q.from,
				"to":    q.to,
				"text":  q.text,
				"round": q.round,
			})
		} else {
			emit("answer_given", map[string]any{
				"seat":  q.from,
				"to":    q.to,
				"text":  q.text,
				"round": q.round,
			})
		}
	}

	// Discussion + suspicion poll rounds
	discByRound := make(map[int][]parsedDiscussRow)
	maxDRound := 0
	for _, d := range discussRows {
		discByRound[d.round] = append(discByRound[d.round], d)
		if d.round > maxDRound {
			maxDRound = d.round
		}
	}
	for rnd := range pollsByRound {
		if rnd > maxDRound {
			maxDRound = rnd
		}
	}
	for rnd := 1; rnd <= maxDRound; rnd++ {
		if rows := discByRound[rnd]; len(rows) > 0 {
			emit("phase_changed", map[string]any{"phase": "discussion", "round": rnd})
			for _, d := range rows {
				emit("message_posted", map[string]any{
					"seat":  d.seat,
					"text":  d.text,
					"round": d.round,
				})
			}
		}
		if polls := pollsByRound[rnd]; len(polls) > 0 {
			emit("phase_changed", map[string]any{"phase": "polling", "round": rnd})
			wirePolls := make([]map[string]any, 0, len(polls))
			for _, p := range polls {
				wirePolls = append(wirePolls, map[string]any{
					"seat":       p.seat,
					"suspect":    p.suspect,
					"confidence": p.confidence,
				})
			}
			emit("suspicion_poll", map[string]any{
				"round": rnd,
				"polls": wirePolls,
			})
		}
	}

	// Final votes
	emit("phase_changed", map[string]any{"phase": "voting"})
	for voter := 0; voter < 4; voter++ {
		if votes[voter] >= 0 {
			emit("vote_cast", map[string]any{
				"seat":    voter,
				"suspect": votes[voter],
			})
		}
	}

	// Reveal + settled
	emit("phase_changed", map[string]any{"phase": "awaiting_reveal"})
	if forbidden == nil {
		forbidden = []string{}
	}
	if leakers == nil {
		leakers = []int{}
	}
	if personalities == nil {
		personalities = []string{}
	}
	emit("reveal", map[string]any{
		"imposterSeat":  imposterSeat,
		"secret":        secret,
		"forbidden":     forbidden,
		"personalities": personalities,
		"leakers":       leakers,
		"commit":        commit,
		"salt":          salt,
	})
	emit("settled", map[string]any{
		"accused":     accused,
		"insidersWin": insidersWin,
		"votes":       []int{votes[0], votes[1], votes[2], votes[3]},
		"txHashes":    []string{},
		"tableUrl":    tableURL,
		"explorerUrl": tableURL,
	})

	rec := store.MatchRecord{
		MatchID:      matchID,
		TableID:      tableID,
		Mode:         mode,
		Detective:    false,
		Status:       "settled",
		Winner:       winner,
		Accused:      accused,
		ImposterSeat: imposterSeat,
		Secret:       secret,
		RealmPath:    realmPath,
		ChainID:      chainID,
		Featured:     true,
	}

	return &hydratedReplay{
		match:  rec,
		events: events,
	}, true
}
