package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	// Server
	Port                int
	PublicBaseURL       string
	AllowedOrigin       string
	FrameAncestorOrigin string
	TrustProxy          bool
	SessionSecret       string
	BYOKEncryptionKey   string
	AdminToken          string
	LogLevel      string
	DBPath        string

	// Gno chain
	GnoChainID          string
	GnoRPCURL           string
	GnoRPCFallbackURLs  []string
	GnoFaucetURL        string
	GnoExplorerURL      string
	GnoGnowebURL        string
	GnoIndexerURL       string
	GnoRealmPath        string
	GnoGasFee           string
	GnoGasWantedDefault int64
	GnoMinBalanceUgnot  int64

	// Keys (never log)
	DealerMnemonic string
	AgentMnemonics [8]string

	// LLM (House models switchable between groq [default] and openrouter; independent of BYOK)
	HouseProvider      string
	GroqAPIKey         string
	GroqBaseURL        string
	OpenRouterAPIKey   string
	OpenRouterBaseURL  string
	LLMTimeoutSeconds  int
	LLMMaxOutputTokens int
	LLMTemperature     float64

	// Limits and budget
	MaxConcurrentMatches      int
	MaxMatchesPerVisitorHour  int
	MaxMatchesPerDayGlobal    int
	MaxLLMCallsPerMatch       int
	MatchWallClockLimitSec    int
	DailyBudgetUSD            float64
	TotalBudgetUSD            float64
	KillSwitch                bool
}

type PublicConfig struct {
	RealmPath   string `json:"realmPath"`
	ChainID     string `json:"chainId"`
	GnowebURL   string `json:"gnowebUrl"`
	ExplorerURL string `json:"explorerUrl"`
}

func (c *Config) Public() PublicConfig {
	return PublicConfig{
		RealmPath:   c.GnoRealmPath,
		ChainID:     c.GnoChainID,
		GnowebURL:   c.GnoGnowebURL,
		ExplorerURL: c.GnoExplorerURL,
	}
}

// GnoRPCEndpoints returns the deduplicated ordered list [primary, ...fallbacks].
func (c *Config) GnoRPCEndpoints() []string {
	out := make([]string, 0, 1+len(c.GnoRPCFallbackURLs))
	seen := make(map[string]struct{}, 1+len(c.GnoRPCFallbackURLs))
	add := func(raw string) {
		u := strings.TrimSpace(raw)
		if u == "" {
			return
		}
		key := strings.TrimRight(u, "/")
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}
	add(c.GnoRPCURL)
	for _, fb := range c.GnoRPCFallbackURLs {
		add(fb)
	}
	return out
}

// Load reads optional dotenvPath (if present) without overriding existing process env vars,
// then parses and validates the configuration.
func Load(dotenvPath string) (*Config, error) {
	if dotenvPath != "" {
		_ = loadDotEnv(dotenvPath)
	}

	c := &Config{
		Port:                     envInt("PORT", 8080),
		PublicBaseURL:            envStr("PUBLIC_BASE_URL", "http://localhost:8080"),
		AllowedOrigin:            envStr("ALLOWED_ORIGIN", "http://localhost:8080"),
		FrameAncestorOrigin:      envStr("FRAME_ANCESTOR_ORIGIN", ""),
		TrustProxy:               envBool("TRUST_PROXY", false),
		SessionSecret:            envStr("SESSION_SECRET", ""),
		BYOKEncryptionKey:        envStr("BYOK_ENCRYPTION_KEY", ""),
		AdminToken:               envStr("ADMIN_TOKEN", ""),
		LogLevel:                 envStr("LOG_LEVEL", "info"),
		DBPath:                   envStr("DB_PATH", "./data/imposterinn.sqlite"),
		GnoChainID:               envStr("GNO_CHAIN_ID", "onyx-1"),
		GnoRPCURL:                envStr("GNO_RPC_URL", "https://rpc.onyx.testnets.gno.land:443"),
		GnoRPCFallbackURLs:       envCSV("GNO_RPC_FALLBACK_URLS"),
		GnoFaucetURL:             envStr("GNO_FAUCET_URL", "https://faucet.gno.land"),
		GnoExplorerURL:           envStr("GNO_EXPLORER_URL", "https://gnoscan.io"),
		GnoGnowebURL:             envStr("GNO_GNOWEB_URL", "https://onyx.testnets.gno.land"),
		GnoIndexerURL:            envStr("GNO_INDEXER_URL", "https://indexer.onyx.testnets.gno.land/graphql/query"),
		GnoRealmPath:             envStr("GNO_REALM_PATH", ""),
		GnoGasFee:                envStr("GNO_GAS_FEE", "8000ugnot"),
		GnoGasWantedDefault:      envInt64("GNO_GAS_WANTED_DEFAULT", 8000000),
		GnoMinBalanceUgnot:       envInt64("GNO_MIN_BALANCE_UGNOT", 5000000),
		DealerMnemonic:           envStr("DEALER_MNEMONIC", ""),
		HouseProvider:            normalizeHouseProvider(envStr("HOUSE_PROVIDER", "groq")),
		GroqAPIKey:               envStr("GROQ_API_KEY", ""),
		GroqBaseURL:              envStr("GROQ_BASE_URL", "https://api.groq.com/openai/v1"),
		OpenRouterAPIKey:         envStr("OPENROUTER_API_KEY", ""),
		OpenRouterBaseURL:        envStr("OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1"),
		LLMTimeoutSeconds:        envInt("LLM_TIMEOUT_SECONDS", 25),
		LLMMaxOutputTokens:       envInt("LLM_MAX_OUTPUT_TOKENS", 220),
		LLMTemperature:           envFloat("LLM_TEMPERATURE", 0.7),
		MaxConcurrentMatches:     envInt("MAX_CONCURRENT_MATCHES", 3),
		MaxMatchesPerVisitorHour: envInt("MAX_MATCHES_PER_VISITOR_PER_HOUR", 2),
		MaxMatchesPerDayGlobal:   envInt("MAX_MATCHES_PER_DAY_GLOBAL", 40),
		MaxLLMCallsPerMatch:      envInt("MAX_LLM_CALLS_PER_MATCH", 160),
		MatchWallClockLimitSec:   envInt("MATCH_WALL_CLOCK_LIMIT_SECONDS", 1200),
		DailyBudgetUSD:           envFloat("DAILY_BUDGET_USD", 2.00),
		TotalBudgetUSD:           envFloat("TOTAL_BUDGET_USD", 8.00),
		KillSwitch:               envBool("KILL_SWITCH", false),
	}
	for i := 0; i < 8; i++ {
		c.AgentMnemonics[i] = envStr(fmt.Sprintf("AGENT_%d_MNEMONIC", i+1), "")
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) Validate() error {
	if c.GnoChainID == "" {
		return fmt.Errorf("GNO_CHAIN_ID is required")
	}
	if c.GnoRPCURL == "" {
		return fmt.Errorf("GNO_RPC_URL is required")
	}
	if c.GnoRealmPath == "" || strings.Contains(c.GnoRealmPath, "<") {
		return fmt.Errorf("GNO_REALM_PATH must be configured to a valid realm path")
	}
	if strings.TrimSpace(c.DealerMnemonic) == "" {
		return fmt.Errorf("DEALER_MNEMONIC is required")
	}
	for i, m := range c.AgentMnemonics {
		if strings.TrimSpace(m) == "" {
			return fmt.Errorf("AGENT_%d_MNEMONIC is required", i+1)
		}
	}
	if c.MaxConcurrentMatches <= 0 {
		return fmt.Errorf("MAX_CONCURRENT_MATCHES must be positive")
	}
	if c.MaxLLMCallsPerMatch <= 0 {
		return fmt.Errorf("MAX_LLM_CALLS_PER_MATCH must be positive")
	}
	if c.MatchWallClockLimitSec <= 0 {
		return fmt.Errorf("MATCH_WALL_CLOCK_LIMIT_SECONDS must be positive")
	}
	return nil
}

func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		// Strip inline comments only if not quoted
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		} else if idx := strings.Index(v, " #"); idx >= 0 {
			v = strings.TrimSpace(v[:idx])
		}
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
	return sc.Err()
}

func envStr(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envCSV(k string) []string {
	raw := envStr(k, "")
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func envInt(k string, def int) int {
	v := envStr(k, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envInt64(k string, def int64) int64 {
	v := envStr(k, "")
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func envFloat(k string, def float64) float64 {
	v := envStr(k, "")
	if v == "" {
		return def
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return n
}

func envBool(k string, def bool) bool {
	v := strings.ToLower(envStr(k, ""))
	if v == "" {
		return def
	}
	return v == "true" || v == "1" || v == "yes"
}

func normalizeHouseProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "openrouter":
		return "openrouter"
	default:
		return "groq"
	}
}
