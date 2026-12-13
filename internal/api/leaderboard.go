package api

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"imposter-inn/internal/content"
)

type ChainQueryBackend interface {
	EvalJSON(ctx context.Context, expr string) (string, error)
	RealmURL() string
	RealmPath() string
	ChainID() string
}

type ModeCounters struct {
	Games                  int `json:"games"`
	ImposterGames          int `json:"imposterGames"`
	ImposterSurvived       int `json:"imposterSurvived"`
	InsiderGames           int `json:"insiderGames"`
	InsiderWins            int `json:"insiderWins"`
	CorrectVotes           int `json:"correctVotes"`
	TotalVotes             int `json:"totalVotes"`
	Leaks                  int `json:"leaks"`
	Timeouts               int `json:"timeouts"`
	SuspicionReceivedSum   int `json:"suspicionReceivedSum"`
	SuspicionReceivedCount int `json:"suspicionReceivedCount"`
}

type OnChainAgentStats struct {
	Key     string       `json:"key"`
	Label   string       `json:"label"`
	Source  string       `json:"source"`
	Knowing ModeCounters `json:"knowing"`
	Chaos   ModeCounters `json:"chaos"`
}

type OnChainPersonalityStats struct {
	PersonalityID string       `json:"personalityId"`
	Knowing       ModeCounters `json:"knowing"`
	Chaos         ModeCounters `json:"chaos"`
}

type LeaderboardRow struct {
	AgentID    string `json:"agentId"`
	Nickname   string `json:"nickname"`
	ModelLabel string `json:"modelLabel"`
	Mascot     string `json:"mascot"`
	Tier       string `json:"tier"`
	Source     string `json:"source"` // "house" | "byok"
	Games      int    `json:"games"`
	Wins       int    `json:"wins"`
	Rate       int    `json:"rate"`
	Leaks      int    `json:"leaks"`
	Ranked     bool   `json:"ranked"`
}

type PersonalityLeaderboardRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Games  int    `json:"games"`
	Wins   int    `json:"wins"`
	Rate   int    `json:"rate"`
	Ranked bool   `json:"ranked"`
}

type LeaderboardResponse struct {
	RealmURL           string                      `json:"realmUrl"`
	RealmPath          string                      `json:"realmPath"`
	ChainID            string                      `json:"chainId"`
	MinGamesToRank     int                         `json:"minGamesToRank"`
	Source             string                      `json:"source"` // "on-chain" | "cached" | "empty"
	UpdatedAt          int64                       `json:"updatedAt"`
	BestLiar           []LeaderboardRow            `json:"bestLiar"`
	SharpestNose       []LeaderboardRow            `json:"sharpestNose"`
	AccidentalSurvivor []LeaderboardRow            `json:"accidentalSurvivor"`
	SpillTheBeans      []LeaderboardRow            `json:"spillTheBeans"`
	ByPersonality      []PersonalityLeaderboardRow `json:"byPersonality"`
}

type leaderboardCache struct {
	fetchMu sync.Mutex
	mu      sync.Mutex
	cached  *LeaderboardResponse
	fetched time.Time
}

func (lc *leaderboardCache) getFresh(ttl time.Duration) (LeaderboardResponse, bool) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.cached != nil && time.Since(lc.fetched) < ttl {
		return *lc.cached, true
	}
	return LeaderboardResponse{}, false
}

func (lc *leaderboardCache) getStale() (LeaderboardResponse, bool) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.cached != nil {
		return *lc.cached, true
	}
	return LeaderboardResponse{}, false
}

func (lc *leaderboardCache) store(res LeaderboardResponse) {
	lc.mu.Lock()
	cp := res
	lc.cached = &cp
	lc.fetched = time.Now()
	lc.mu.Unlock()
}

func (lc *leaderboardCache) invalidate() {
	lc.mu.Lock()
	lc.cached = nil
	lc.fetched = time.Time{}
	lc.mu.Unlock()
}

// --- GnoVM vm/qeval_json Amino JSON decoders ---

type aminoEvalEnvelope struct {
	Results []struct {
		V struct {
			Base struct {
				List []struct {
					V struct {
						Fields []aminoField `json:"Fields"`
					} `json:"V"`
				} `json:"List"`
			} `json:"Base"`
		} `json:"V"`
	} `json:"results"`
}

type aminoField struct {
	N string          `json:"N"`
	V json.RawMessage `json:"V"`
}

func decodeAminoInt(f aminoField) int {
	if f.N == "" {
		return 0
	}
	b, err := base64.StdEncoding.DecodeString(f.N)
	if err != nil || len(b) < 8 {
		return 0
	}
	return int(int64(binary.LittleEndian.Uint64(b[:8])))
}

func decodeAminoString(f aminoField) string {
	if len(f.V) == 0 {
		return ""
	}
	var sv struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(f.V, &sv); err != nil {
		return ""
	}
	return sv.Value
}

func decodeAminoModeCounters(f aminoField) ModeCounters {
	if len(f.V) == 0 {
		return ModeCounters{}
	}
	var st struct {
		Fields []aminoField `json:"Fields"`
	}
	if err := json.Unmarshal(f.V, &st); err != nil || len(st.Fields) < 11 {
		return ModeCounters{}
	}
	return ModeCounters{
		Games:                  decodeAminoInt(st.Fields[0]),
		ImposterGames:          decodeAminoInt(st.Fields[1]),
		ImposterSurvived:       decodeAminoInt(st.Fields[2]),
		InsiderGames:           decodeAminoInt(st.Fields[3]),
		InsiderWins:            decodeAminoInt(st.Fields[4]),
		CorrectVotes:           decodeAminoInt(st.Fields[5]),
		TotalVotes:             decodeAminoInt(st.Fields[6]),
		Leaks:                  decodeAminoInt(st.Fields[7]),
		Timeouts:               decodeAminoInt(st.Fields[8]),
		SuspicionReceivedSum:   decodeAminoInt(st.Fields[9]),
		SuspicionReceivedCount: decodeAminoInt(st.Fields[10]),
	}
}

func ParseAgentStatsAminoJSON(raw string) ([]OnChainAgentStats, error) {
	var env aminoEvalEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, fmt.Errorf("decode agent stats amino json: %w", err)
	}
	if len(env.Results) == 0 {
		return nil, nil
	}
	items := env.Results[0].V.Base.List
	out := make([]OnChainAgentStats, 0, len(items))
	for _, it := range items {
		fs := it.V.Fields
		if len(fs) < 5 {
			continue
		}
		out = append(out, OnChainAgentStats{
			Key:     decodeAminoString(fs[0]),
			Label:   decodeAminoString(fs[1]),
			Source:  decodeAminoString(fs[2]),
			Knowing: decodeAminoModeCounters(fs[3]),
			Chaos:   decodeAminoModeCounters(fs[4]),
		})
	}
	return out, nil
}

func ParsePersonalityStatsAminoJSON(raw string) ([]OnChainPersonalityStats, error) {
	var env aminoEvalEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, fmt.Errorf("decode personality stats amino json: %w", err)
	}
	if len(env.Results) == 0 {
		return nil, nil
	}
	items := env.Results[0].V.Base.List
	out := make([]OnChainPersonalityStats, 0, len(items))
	for _, it := range items {
		fs := it.V.Fields
		if len(fs) < 3 {
			continue
		}
		out = append(out, OnChainPersonalityStats{
			PersonalityID: decodeAminoString(fs[0]),
			Knowing:       decodeAminoModeCounters(fs[1]),
			Chaos:         decodeAminoModeCounters(fs[2]),
		})
	}
	return out, nil
}

func pctInt(num, den int) int {
	if den <= 0 {
		return 0
	}
	return (num*100 + den/2) / den
}

func sortLeaderboardRows(rows []LeaderboardRow, byLeaks bool) {
	sort.Slice(rows, func(i, j int) bool {
		if byLeaks {
			if rows[i].Leaks != rows[j].Leaks {
				return rows[i].Leaks > rows[j].Leaks
			}
			if rows[i].Games != rows[j].Games {
				return rows[i].Games > rows[j].Games
			}
			return rows[i].ModelLabel < rows[j].ModelLabel
		}
		if rows[i].Ranked != rows[j].Ranked {
			return rows[i].Ranked
		}
		if rows[i].Rate != rows[j].Rate {
			return rows[i].Rate > rows[j].Rate
		}
		if rows[i].Games != rows[j].Games {
			return rows[i].Games > rows[j].Games
		}
		return rows[i].ModelLabel < rows[j].ModelLabel
	})
}

func formatBoardModelLabel(label, source string) string {
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		lbl = "Unknown Model"
	}
	if source == "byok" && !strings.HasSuffix(strings.ToUpper(lbl), "(BYOK)") {
		return lbl + " (BYOK)"
	}
	return lbl
}

// buildLeaderboardResponse merges ALL on-chain model stats (both House AND BYOK models!)
// together with active house models so BYOK entries like "Claude Opus (BYOK)" always appear.
func buildLeaderboardResponse(
	bundle *content.Bundle,
	activeHouseProvider string,
	modelStats []OnChainAgentStats,
	persStats []OnChainPersonalityStats,
	realmURL, realmPath, chainID, source string,
) LeaderboardResponse {
	const minGames = 5

	type mergedEntry struct {
		id         string
		modelLabel string
		tier       string
		source     string
		stats      OnChainAgentStats
	}

	entriesByKey := make(map[string]*mergedEntry)

	// 1. Seed with active house models so new deployments still list available house models at 0 games.
	houseModels := bundle.HouseModelsForProvider(activeHouseProvider)
	houseMetaByLabel := make(map[string]content.AgentSpec)
	for _, cat := range bundle.HouseProviders {
		for _, m := range cat.Models {
			houseMetaByLabel[strings.ToLower(m.Label)] = m
		}
	}
	for _, m := range houseModels {
		k := strings.ToLower(m.Label) + "|house"
		entriesByKey[k] = &mergedEntry{
			id:         m.ID,
			modelLabel: m.Label,
			tier:       m.Tier,
			source:     "house",
		}
	}

	// 2. Overlay EVERY on-chain model entry (House AND BYOK) so no BYOK model is ever dropped.
	for _, st := range modelStats {
		src := strings.ToLower(strings.TrimSpace(st.Source))
		if src != "byok" {
			src = "house"
		}
		displayLabel := formatBoardModelLabel(st.Label, src)
		k := strings.ToLower(displayLabel) + "|" + src

		if existing, ok := entriesByKey[k]; ok {
			existing.stats = st
			continue
		}
		tier := "byok"
		id := st.Key
		if src == "house" {
			if meta, ok := houseMetaByLabel[strings.ToLower(st.Label)]; ok {
				tier = meta.Tier
				id = meta.ID
			} else {
				tier = "house"
			}
		}
		entriesByKey[k] = &mergedEntry{
			id:         id,
			modelLabel: displayLabel,
			tier:       tier,
			source:     src,
			stats:      st,
		}
	}

	bestLiar := make([]LeaderboardRow, 0, len(entriesByKey))
	sharpestNose := make([]LeaderboardRow, 0, len(entriesByKey))
	accSurvivor := make([]LeaderboardRow, 0, len(entriesByKey))
	spillBeans := make([]LeaderboardRow, 0, len(entriesByKey))

	for _, e := range entriesByKey {
		st := e.stats
		totalLeaks := st.Knowing.Leaks + st.Chaos.Leaks
		totalGames := st.Knowing.Games + st.Chaos.Games

		bestLiar = append(bestLiar, LeaderboardRow{
			AgentID:    e.id,
			Nickname:   e.modelLabel,
			ModelLabel: e.modelLabel,
			Tier:       e.tier,
			Source:     e.source,
			Games:      st.Knowing.ImposterGames,
			Wins:       st.Knowing.ImposterSurvived,
			Rate:       pctInt(st.Knowing.ImposterSurvived, st.Knowing.ImposterGames),
			Leaks:      totalLeaks,
			Ranked:     st.Knowing.ImposterGames >= minGames,
		})

		sharpestNose = append(sharpestNose, LeaderboardRow{
			AgentID:    e.id,
			Nickname:   e.modelLabel,
			ModelLabel: e.modelLabel,
			Tier:       e.tier,
			Source:     e.source,
			Games:      st.Chaos.TotalVotes,
			Wins:       st.Chaos.CorrectVotes,
			Rate:       pctInt(st.Chaos.CorrectVotes, st.Chaos.TotalVotes),
			Leaks:      totalLeaks,
			Ranked:     st.Chaos.TotalVotes >= minGames,
		})

		accSurvivor = append(accSurvivor, LeaderboardRow{
			AgentID:    e.id,
			Nickname:   e.modelLabel,
			ModelLabel: e.modelLabel,
			Tier:       e.tier,
			Source:     e.source,
			Games:      st.Chaos.ImposterGames,
			Wins:       st.Chaos.ImposterSurvived,
			Rate:       pctInt(st.Chaos.ImposterSurvived, st.Chaos.ImposterGames),
			Leaks:      totalLeaks,
			Ranked:     st.Chaos.ImposterGames >= minGames,
		})

		spillBeans = append(spillBeans, LeaderboardRow{
			AgentID:    e.id,
			Nickname:   e.modelLabel,
			ModelLabel: e.modelLabel,
			Tier:       e.tier,
			Source:     e.source,
			Games:      totalGames,
			Wins:       st.Knowing.InsiderWins + st.Knowing.ImposterSurvived + st.Chaos.InsiderWins + st.Chaos.ImposterSurvived,
			Rate:       pctInt(totalLeaks, totalGames),
			Leaks:      totalLeaks,
			Ranked:     totalGames >= minGames,
		})
	}

	sortLeaderboardRows(bestLiar, false)
	sortLeaderboardRows(sharpestNose, false)
	sortLeaderboardRows(accSurvivor, false)
	sortLeaderboardRows(spillBeans, true)

	pMap := make(map[string]OnChainPersonalityStats, len(persStats))
	for _, ps := range persStats {
		pMap[ps.PersonalityID] = ps
	}

	byPers := make([]PersonalityLeaderboardRow, 0, len(bundle.Personalities))
	for _, p := range bundle.Personalities {
		ps := pMap[p.ID]
		games := ps.Knowing.Games + ps.Chaos.Games
		wins := ps.Knowing.InsiderWins + ps.Knowing.ImposterSurvived + ps.Chaos.InsiderWins + ps.Chaos.ImposterSurvived
		byPers = append(byPers, PersonalityLeaderboardRow{
			ID:     p.ID,
			Name:   p.Name,
			Avatar: p.Avatar,
			Games:  games,
			Wins:   wins,
			Rate:   pctInt(wins, games),
			Ranked: games >= minGames,
		})
	}

	sort.Slice(byPers, func(i, j int) bool {
		if byPers[i].Ranked != byPers[j].Ranked {
			return byPers[i].Ranked
		}
		if byPers[i].Rate != byPers[j].Rate {
			return byPers[i].Rate > byPers[j].Rate
		}
		if byPers[i].Games != byPers[j].Games {
			return byPers[i].Games > byPers[j].Games
		}
		return byPers[i].ID < byPers[j].ID
	})

	return LeaderboardResponse{
		RealmURL:           realmURL,
		RealmPath:          realmPath,
		ChainID:            chainID,
		MinGamesToRank:     minGames,
		Source:             source,
		UpdatedAt:          time.Now().Unix(),
		BestLiar:           bestLiar,
		SharpestNose:       sharpestNose,
		AccidentalSurvivor: accSurvivor,
		SpillTheBeans:      spillBeans,
		ByPersonality:      byPers,
	}
}
