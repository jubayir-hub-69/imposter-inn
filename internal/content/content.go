package content

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed personalities.json
var personalitiesJSON []byte

//go:embed scenarios.json
var scenariosJSON []byte

//go:embed narrator.json
var narratorJSON []byte

//go:embed providers.json
var providersJSON []byte

type AgentSpec struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Slug      string `json:"slug"`
	Provider  string `json:"provider"`
	Tier      string `json:"tier"`
	PriceNote string `json:"priceNote,omitempty"`
	MaxTokens int    `json:"maxTokens"`
	// Kept optional for backwards-compatible event schemas; character art now belongs to Personality.
	Mascot   string `json:"mascot,omitempty"`
	Nickname string `json:"nickname,omitempty"`
}

type HouseProviderCatalog struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Models      []AgentSpec `json:"models"`
}

type BYOKModelOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	PriceNote string `json:"priceNote,omitempty"`
}

type BYOKProviderSpec struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Protocol            string            `json:"protocol"` // "openai" | "anthropic"
	BaseURL             string            `json:"baseUrl"`
	KeyPlaceholder      string            `json:"keyPlaceholder"`
	SupportsCustomModel bool              `json:"supportsCustomModel"`
	Models              []BYOKModelOption `json:"models"`
}

type ProvidersCatalog struct {
	HouseProviders map[string]HouseProviderCatalog `json:"houseProviders"`
	BYOKProviders  []BYOKProviderSpec              `json:"byokProviders"`
}

type Personality struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Instruction string `json:"instruction"`
	Avatar      string `json:"avatar"`
	AccentColor string `json:"accentColor"`
	Tagline     string `json:"tagline"`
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
	// Roster holds default house models (Groq) for compatibility with existing CLI/test callers.
	Roster         []AgentSpec
	HouseProviders map[string]HouseProviderCatalog
	BYOKProviders  []BYOKProviderSpec
	Personalities  []Personality
	Scenarios      []Scenario
	Narrator       map[string][]string

	byAgentID     map[string]AgentSpec
	byBYOKProv    map[string]BYOKProviderSpec
	byPersonality map[string]Personality
}

func Load() (*Bundle, error) {
	b := &Bundle{
		byAgentID:     make(map[string]AgentSpec),
		byBYOKProv:    make(map[string]BYOKProviderSpec),
		byPersonality: make(map[string]Personality),
	}

	var prov ProvidersCatalog
	if err := json.Unmarshal(providersJSON, &prov); err != nil {
		return nil, fmt.Errorf("parse providers.json: %w", err)
	}
	b.HouseProviders = prov.HouseProviders
	b.BYOKProviders = prov.BYOKProviders

	groqCat, ok := b.HouseProviders["groq"]
	if !ok || len(groqCat.Models) < 4 {
		return nil, fmt.Errorf("providers.json must define at least 4 groq house models")
	}
	orCat, ok := b.HouseProviders["openrouter"]
	if !ok || len(orCat.Models) < 4 {
		return nil, fmt.Errorf("providers.json must define at least 4 openrouter house models")
	}

	// Register all house models across both switchable house providers for lookup.
	for _, cat := range b.HouseProviders {
		for _, m := range cat.Models {
			b.byAgentID[m.ID] = m
		}
	}
	b.Roster = groqCat.Models

	for _, p := range b.BYOKProviders {
		b.byBYOKProv[p.ID] = p
	}

	if err := json.Unmarshal(personalitiesJSON, &b.Personalities); err != nil {
		return nil, fmt.Errorf("parse personalities.json: %w", err)
	}
	if len(b.Personalities) != 8 {
		return nil, fmt.Errorf("expected exactly 8 personalities in pool, got %d", len(b.Personalities))
	}
	for _, p := range b.Personalities {
		b.byPersonality[p.ID] = p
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

// HouseModelsForProvider returns the preselected house models for "groq" or "openrouter".
func (b *Bundle) HouseModelsForProvider(provider string) []AgentSpec {
	p := strings.ToLower(strings.TrimSpace(provider))
	if cat, ok := b.HouseProviders[p]; ok {
		return cat.Models
	}
	return b.HouseProviders["groq"].Models
}

func (b *Bundle) AgentByID(id string) (AgentSpec, bool) {
	a, ok := b.byAgentID[id]
	return a, ok
}

func (b *Bundle) HouseModelForProvider(provider, id string) (AgentSpec, bool) {
	for _, m := range b.HouseModelsForProvider(provider) {
		if m.ID == id {
			return m, true
		}
	}
	return AgentSpec{}, false
}

func (b *Bundle) BYOKProvider(id string) (BYOKProviderSpec, bool) {
	p, ok := b.byBYOKProv[strings.ToLower(strings.TrimSpace(id))]
	return p, ok
}

func (b *Bundle) BYOKModelLabel(providerID, modelID string) string {
	p, ok := b.BYOKProvider(providerID)
	if ok {
		for _, m := range p.Models {
			if m.ID == modelID {
				return m.Label
			}
		}
	}
	// Clean fallback label for validated custom model IDs.
	trimmed := strings.TrimSpace(modelID)
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 && idx+1 < len(trimmed) {
		trimmed = trimmed[idx+1:]
	}
	if len(trimmed) > 36 {
		trimmed = trimmed[:36]
	}
	return trimmed
}

func (b *Bundle) PersonalityByID(id string) (Personality, bool) {
	p, ok := b.byPersonality[id]
	return p, ok
}

// KeyRoleForSeat maps seat index 0..3 to funded chain signer roles agent1..agent4.
// Decoupling chain signing keys from model IDs lets any mix of House and BYOK models play.
func (b *Bundle) KeyRoleForSeat(seatIdx int) string {
	if seatIdx < 0 || seatIdx > 7 {
		return "agent1"
	}
	return fmt.Sprintf("agent%d", seatIdx+1)
}
