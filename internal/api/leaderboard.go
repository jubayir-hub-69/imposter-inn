package api

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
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
	Source     string `json:"source"`
	Games      int    `json:"games"`
	Wins       int    `json:"wins"`
	Rate       int    `json:"rate"`
	Leaks      int    `json:"leaks"`
	Ranked     bool   `json:"ranked"`
}

type PersonalityLeaderboardRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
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
	mu      sync.Mutex
	cached  *LeaderboardResponse
	fetched time.Time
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
			return rows[i].AgentID < rows[j].AgentID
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
		return rows[i].AgentID < rows[j].AgentID
	})
}

func buildLeaderboardResponse(
	bundle *content.Bundle,
	agentStats []OnChainAgentStats,
	persStats []OnChainPersonalityStats,
	realmURL, realmPath, chainID, source string,
) LeaderboardResponse {
	const minGames = 5

	byAgent := make(map[string]OnChainAgentStats, len(agentStats))
	for _, s := range agentStats {
		byAgent[s.Key] = s
	}

	bestLiar := make([]LeaderboardRow, 0, len(bundle.Roster))
	sharpestNose := make([]LeaderboardRow, 0, len(bundle.Roster))
	accSurvivor := make([]LeaderboardRow, 0, len(bundle.Roster))
	spillBeans := make([]LeaderboardRow, 0, len(bundle.Roster))

	for _, a := range bundle.Roster {
		st := byAgent[a.ID]
		src := st.Source
		if src == "" {
			src = "house"
		}
		totalLeaks := st.Knowing.Leaks + st.Chaos.Leaks
		totalGames := st.Knowing.Games + st.Chaos.Games

		bestLiar = append(bestLiar, LeaderboardRow{
			AgentID:    a.ID,
			Nickname:   a.Nickname,
			ModelLabel: a.Label,
			Mascot:     a.Mascot,
			Tier:       a.Tier,
			Source:     src,
			Games:      st.Knowing.ImposterGames,
			Wins:       st.Knowing.ImposterSurvived,
			Rate:       pctInt(st.Knowing.ImposterSurvived, st.Knowing.ImposterGames),
			Leaks:      totalLeaks,
			Ranked:     st.Knowing.ImposterGames >= minGames,
		})

		sharpestNose = append(sharpestNose, LeaderboardRow{
			AgentID:    a.ID,
			Nickname:   a.Nickname,
			ModelLabel: a.Label,
			Mascot:     a.Mascot,
			Tier:       a.Tier,
			Source:     src,
			Games:      st.Chaos.TotalVotes,
			Wins:       st.Chaos.CorrectVotes,
			Rate:       pctInt(st.Chaos.CorrectVotes, st.Chaos.TotalVotes),
			Leaks:      totalLeaks,
			Ranked:     st.Chaos.TotalVotes >= minGames,
		})

		accSurvivor = append(accSurvivor, LeaderboardRow{
			AgentID:    a.ID,
			Nickname:   a.Nickname,
			ModelLabel: a.Label,
			Mascot:     a.Mascot,
			Tier:       a.Tier,
			Source:     src,
			Games:      st.Chaos.ImposterGames,
			Wins:       st.Chaos.ImposterSurvived,
			Rate:       pctInt(st.Chaos.ImposterSurvived, st.Chaos.ImposterGames),
			Leaks:      totalLeaks,
			Ranked:     st.Chaos.ImposterGames >= minGames,
		})

		spillBeans = append(spillBeans, LeaderboardRow{
			AgentID:    a.ID,
			Nickname:   a.Nickname,
			ModelLabel: a.Label,
			Mascot:     a.Mascot,
			Tier:       a.Tier,
			Source:     src,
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

	pName := make(map[string]string, len(bundle.Personalities))
	for _, p := range bundle.Personalities {
		pName[p.ID] = p.Name
	}

	pMap := make(map[string]OnChainPersonalityStats, len(persStats))
	for _, ps := range persStats {
		pMap[ps.PersonalityID] = ps
	}

	byPers := make([]PersonalityLeaderboardRow, 0, len(bundle.Personalities))
	for _, p := range bundle.Personalities {
		ps := pMap[p.ID]
		games := ps.Knowing.Games + ps.Chaos.Games
		wins := ps.Knowing.InsiderWins + ps.Knowing.ImposterSurvived + ps.Chaos.InsiderWins + ps.Chaos.ImposterSurvived
		name := pName[p.ID]
		if name == "" {
			name = p.ID
		}
		byPers = append(byPers, PersonalityLeaderboardRow{
			ID:     p.ID,
			Name:   name,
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
