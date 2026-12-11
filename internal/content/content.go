package content

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed roster.json
var rosterJSON []byte

//go:embed personalities.json
var personalitiesJSON []byte

//go:embed scenarios.json
var scenariosJSON []byte

//go:embed narrator.json
var narratorJSON []byte

type AgentSpec struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Slug      string `json:"slug"`
	Tier      string `json:"tier"`
	MaxTokens int    `json:"maxTokens"`
	Mascot    string `json:"mascot"`
	Nickname  string `json:"nickname"`
}

type Personality struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Instruction string `json:"instruction"`
}

type Scenario struct {
	ID           string   `json:"id"`
	Category     string   `json:"category"`
	Secret       string   `json:"secret"`
	ImposterHint string   `json:"imposter_hint"`
	ChaosAlt     string   `json:"chaos_alt"`
	Forbidden    []string `json:"forbidden"`
}

type Bundle struct {
	Roster        []AgentSpec
	Personalities []Personality
	Scenarios     []Scenario
	Narrator      map[string][]string
	byAgentID     map[string]AgentSpec
	agentIndex    map[string]int
}

func Load() (*Bundle, error) {
	b := &Bundle{
		byAgentID:  make(map[string]AgentSpec),
		agentIndex: make(map[string]int),
	}
	if err := json.Unmarshal(rosterJSON, &b.Roster); err != nil {
		return nil, fmt.Errorf("parse roster.json: %w", err)
	}
	if len(b.Roster) != 8 {
		return nil, fmt.Errorf("expected 8 agents in roster.json, got %d", len(b.Roster))
	}
	for i, a := range b.Roster {
		b.byAgentID[a.ID] = a
		b.agentIndex[a.ID] = i // 0..7 maps to agent1..agent8
	}
	if err := json.Unmarshal(personalitiesJSON, &b.Personalities); err != nil {
		return nil, fmt.Errorf("parse personalities.json: %w", err)
	}
	if len(b.Personalities) < 4 {
		return nil, fmt.Errorf("expected at least 4 personalities, got %d", len(b.Personalities))
	}
	if err := json.Unmarshal(scenariosJSON, &b.Scenarios); err != nil {
		return nil, fmt.Errorf("parse scenarios.json: %w", err)
	}
	if len(b.Scenarios) == 0 {
		return nil, fmt.Errorf("scenarios.json is empty")
	}
	if err := json.Unmarshal(narratorJSON, &b.Narrator); err != nil {
		return nil, fmt.Errorf("parse narrator.json: %w", err)
	}
	return b, nil
}

func (b *Bundle) AgentByID(id string) (AgentSpec, bool) {
	a, ok := b.byAgentID[id]
	return a, ok
}

// KeyRoleForAgent returns "agent1".."agent8" for a roster agent ID.
func (b *Bundle) KeyRoleForAgent(id string) (string, bool) {
	idx, ok := b.agentIndex[id]
	if !ok {
		return "", false
	}
	return fmt.Sprintf("agent%d", idx+1), true
}
