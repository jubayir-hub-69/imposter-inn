package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"imposter-inn/internal/config"
	"imposter-inn/internal/content"
	"imposter-inn/internal/engine"
	"imposter-inn/internal/store"
)

const (
	// Conservative fallback rates (USD per token) if provider does not return usage.cost or catalog pricing.
	defaultPromptUSDPerToken     = 0.15 / 1_000_000.0
	defaultCompletionUSDPerToken = 0.40 / 1_000_000.0
	maxResponseBodyBytes         = 1 << 20 // 1 MiB
	anthropicVersionHeader       = "2023-06-01"
)

type modelPrice struct {
	promptPerToken     float64
	completionPerToken float64
}

type TestResult struct {
	OK        bool   `json:"ok"`
	Provider  string `json:"provider"`
	ModelID   string `json:"modelId"`
	LatencyMs int64  `json:"latencyMs"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
}

type Client struct {
	cfg        *config.Config
	bundle     *content.Bundle
	store      *store.Store
	httpClient *http.Client
	logger     *slog.Logger

	houseMu       sync.RWMutex
	houseProvider string // "groq" | "openrouter" (affects ONLY house seats)

	priceMu sync.RWMutex
	prices  map[string]modelPrice

	availCache *availCacheStore

	// Test-only endpoint overrides keyed by provider ID (never exposed to users/API)
	endpointOverrides map[string]string
}

func NewClient(cfg *config.Config, st *store.Store, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	timeout := time.Duration(cfg.LLMTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	hp := strings.ToLower(strings.TrimSpace(cfg.HouseProvider))
	if hp != "openrouter" {
		hp = "groq"
	}
	b, _ := content.Load()
	return &Client{
		cfg:           cfg,
		bundle:        b,
		store:         st,
		houseProvider: hp,
		httpClient: &http.Client{
			Timeout: timeout + 5*time.Second,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConns:          100,
				MaxIdleConnsPerHost:   32,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		},
		logger:            logger,
		prices:            make(map[string]modelPrice),
		availCache:        newAvailCacheStore(),
		endpointOverrides: make(map[string]string),
	}
}

func (c *Client) HouseProvider() string {
	c.houseMu.RLock()
	defer c.houseMu.RUnlock()
	return c.houseProvider
}

// SetHouseProvider switches ONLY the server's house-model backend ("groq" or "openrouter").
// It never alters BYOK seat provider configurations.
func (c *Client) SetHouseProvider(provider string) error {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p != "groq" && p != "openrouter" {
		return fmt.Errorf("house provider must be 'groq' or 'openrouter'")
	}
	c.houseMu.Lock()
	c.houseProvider = p
	c.houseMu.Unlock()
	return nil
}

func (c *Client) HouseProviderReady(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "groq":
		return strings.TrimSpace(c.cfg.GroqAPIKey) != ""
	case "openrouter":
		return strings.TrimSpace(c.cfg.OpenRouterAPIKey) != ""
	default:
		return false
	}
}

func (c *Client) IsConfigured() bool {
	return c.HouseProviderReady(c.HouseProvider())
}

// ValidateRosterSlugs fetches GET {OpenRouterBaseURL}/models (no key required on OpenRouter),
// populates live per-token pricing for accurate budget accounting, and returns any missing slugs.
func (c *Client) ValidateRosterSlugs(ctx context.Context, roster []content.AgentSpec) ([]string, error) {
	base := strings.TrimRight(c.cfg.OpenRouterBaseURL, "/")
	if base == "" {
		base = "https://openrouter.ai/api/v1"
	}
	modelsURL := base + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(c.cfg.OpenRouterAPIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.OpenRouterAPIKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models catalog: %w", c.redactErr(err, ""))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("models catalog returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Data []struct {
			ID      string `json:"id"`
			Pricing *struct {
				Prompt     string `json:"prompt"`
				Completion string `json:"completion"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode models catalog: %w", err)
	}

	present := make(map[string]bool, len(parsed.Data))
	c.priceMu.Lock()
	for _, m := range parsed.Data {
		present[m.ID] = true
		if m.Pricing != nil {
			pIn, err1 := strconv.ParseFloat(strings.TrimSpace(m.Pricing.Prompt), 64)
			pOut, err2 := strconv.ParseFloat(strings.TrimSpace(m.Pricing.Completion), 64)
			if err1 == nil && err2 == nil && pIn >= 0 && pOut >= 0 {
				c.prices[m.ID] = modelPrice{
					promptPerToken:     pIn,
					completionPerToken: pOut,
				}
			}
		}
	}
	c.priceMu.Unlock()
	c.availCache.setOpenRouterCatalog(present)

	var missing []string
	for _, a := range roster {
		if a.Provider != "" && a.Provider != "openrouter" {
			continue
		}
		if !present[a.Slug] {
			missing = append(missing, a.Slug)
		}
	}
	return missing, nil
}

// TestConnection verifies that the server can communicate with one of the 7 official BYOK providers
// using the supplied key and model ID. Never logs or stores the API key.
func (c *Client) TestConnection(ctx context.Context, providerID, apiKey, modelID string) TestResult {
	pID := strings.ToLower(strings.TrimSpace(providerID))
	key := strings.TrimSpace(apiKey)
	model := strings.TrimSpace(modelID)

	res := TestResult{
		Provider: pID,
		ModelID:  model,
	}

	proto, baseURL, ok := c.resolveProviderEndpoint(pID)
	if !ok {
		res.Error = "Unsupported provider. Choose one of the 7 supported providers."
		return res
	}
	if key == "" {
		res.Error = "API key is required."
		return res
	}
	if model == "" || len(model) > 128 || strings.ContainsAny(model, " \t\r\n") {
		res.Error = "Enter a valid model ID (no spaces, max 128 characters)."
		return res
	}

	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	start := time.Now()
	text, _, err := c.invokeProvider(
		testCtx,
		pID,
		proto,
		baseURL,
		key,
		model,
		"You are a connection verifier. Reply with a short JSON object only.",
		`Reply strictly with {"ok":true}`,
		220,
		0.0,
		false, // Never charge BYOK test calls to house budget ledger
		"",
	)
	res.LatencyMs = time.Since(start).Milliseconds()

	if err != nil {
		res.OK = false
		res.Error = c.redactWith(err.Error(), key)
		return res
	}
	if strings.TrimSpace(text) == "" {
		res.OK = false
		res.Error = "Provider returned an empty response."
		return res
	}

	res.OK = true
	res.Message = fmt.Sprintf("Connected to %s (%s) in %dms.", pID, model, res.LatencyMs)
	return res
}

func (c *Client) Ask(ctx context.Context, view engine.SeatView, retryHint string) (engine.AskMove, error) {
	raw, err := c.callJSON(ctx, view, BuildAskPrompt(view, retryHint))
	if err != nil {
		return engine.AskMove{}, err
	}
	var wire struct {
		Thought string          `json:"thought"`
		Target  json.RawMessage `json:"target"`
		Text    string          `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return engine.AskMove{}, fmt.Errorf("parse ask json: %w", err)
	}
	target, err := parseSeatIndex(wire.Target, view.Seats)
	if err != nil {
		return engine.AskMove{}, fmt.Errorf("parse ask target: %w", err)
	}
	return engine.AskMove{
		Thought: wire.Thought,
		Target:  target,
		Text:    wire.Text,
	}, nil
}

func (c *Client) Answer(ctx context.Context, view engine.SeatView, retryHint string) (engine.TextMove, error) {
	raw, err := c.callJSON(ctx, view, BuildAnswerPrompt(view, retryHint))
	if err != nil {
		return engine.TextMove{}, err
	}
	var mv engine.TextMove
	if err := json.Unmarshal([]byte(raw), &mv); err != nil {
		return engine.TextMove{}, fmt.Errorf("parse answer json: %w", err)
	}
	return mv, nil
}

func (c *Client) Discuss(ctx context.Context, view engine.SeatView, retryHint string) (engine.TextMove, error) {
	raw, err := c.callJSON(ctx, view, BuildDiscussPrompt(view, retryHint))
	if err != nil {
		return engine.TextMove{}, err
	}
	var mv engine.TextMove
	if err := json.Unmarshal([]byte(raw), &mv); err != nil {
		return engine.TextMove{}, fmt.Errorf("parse discuss json: %w", err)
	}
	return mv, nil
}

func (c *Client) Poll(ctx context.Context, view engine.SeatView, retryHint string) (engine.PollMove, error) {
	raw, err := c.callJSON(ctx, view, BuildPollPrompt(view, retryHint))
	if err != nil {
		return engine.PollMove{}, err
	}
	var wire struct {
		Thought    string          `json:"thought"`
		Suspect    json.RawMessage `json:"suspect"`
		Confidence json.RawMessage `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return engine.PollMove{}, fmt.Errorf("parse poll json: %w", err)
	}
	suspect, err := parseSeatIndex(wire.Suspect, view.Seats)
	if err != nil {
		return engine.PollMove{}, fmt.Errorf("parse poll suspect: %w", err)
	}
	confidence, err := parseFlexInt(wire.Confidence)
	if err != nil {
		return engine.PollMove{}, fmt.Errorf("parse poll confidence: %w", err)
	}
	return engine.PollMove{
		Thought:    wire.Thought,
		Suspect:    suspect,
		Confidence: confidence,
	}, nil
}

func (c *Client) Vote(ctx context.Context, view engine.SeatView, retryHint string) (engine.VoteMove, error) {
	raw, err := c.callJSON(ctx, view, BuildVotePrompt(view, retryHint))
	if err != nil {
		return engine.VoteMove{}, err
	}
	var wire struct {
		Thought string          `json:"thought"`
		Suspect json.RawMessage `json:"suspect"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return engine.VoteMove{}, fmt.Errorf("parse vote json: %w", err)
	}
	suspect, err := parseSeatIndex(wire.Suspect, view.Seats)
	if err != nil {
		return engine.VoteMove{}, fmt.Errorf("parse vote suspect: %w", err)
	}
	return engine.VoteMove{
		Thought: wire.Thought,
		Suspect: suspect,
	}, nil
}

var seatDigitRe = regexp.MustCompile(`(?i)\b(?:seat|s|p)?\s*([0-3])\b`)

func parseFlexInt(raw json.RawMessage) (int, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, fmt.Errorf("missing integer value")
	}
	var i int
	if err := json.Unmarshal(raw, &i); err == nil {
		return i, nil
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return int(f), nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if v, err := strconv.Atoi(s); err == nil {
			return v, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int(f), nil
		}
	}
	return 0, fmt.Errorf("invalid integer value %q", trimmed)
}

func parseSeatIndex(raw json.RawMessage, seats [4]engine.SeatAssignment) (int, error) {
	if v, err := parseFlexInt(raw); err == nil {
		return v, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		clean := strings.TrimSpace(s)
		lower := strings.ToLower(clean)
		for _, seat := range seats {
			nick := strings.ToLower(strings.TrimSpace(seat.Nickname))
			if nick != "" && (lower == nick || strings.Contains(lower, nick)) {
				return seat.Idx, nil
			}
		}
		if m := seatDigitRe.FindStringSubmatch(clean); len(m) == 2 {
			if v, err := strconv.Atoi(m[1]); err == nil {
				return v, nil
			}
		}
	}
	return -1, fmt.Errorf("invalid seat index %q", strings.TrimSpace(string(raw)))
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type reasoningCfg struct {
	Effort  string `json:"effort"`
	Exclude bool   `json:"exclude"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatRequest struct {
	Model               string          `json:"model"`
	Messages            []chatMessage   `json:"messages"`
	Temperature         float64         `json:"temperature"`
	MaxTokens           int             `json:"max_tokens,omitempty"`
	MaxCompletionTokens int             `json:"max_completion_tokens,omitempty"`
	ResponseFormat      *responseFormat `json:"response_format,omitempty"`
	Reasoning           *reasoningCfg   `json:"reasoning,omitempty"`
	ReasoningEffort     string          `json:"reasoning_effort,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int      `json:"prompt_tokens"`
		CompletionTokens int      `json:"completion_tokens"`
		Cost             *float64 `json:"cost,omitempty"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type anthropicRequest struct {
	Model       string        `json:"model"`
	MaxTokens   int           `json:"max_tokens"`
	Temperature float64       `json:"temperature"`
	System      string        `json:"system"`
	Messages    []chatMessage `json:"messages"`
}

type anthropicResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type usageStats struct {
	promptTokens     int
	completionTokens int
	reportedCost     *float64
}

// resolveProviderEndpoint returns the strictly allowlisted protocol and base URL for the 7 providers.
// Custom user endpoints are intentionally impossible.
func (c *Client) resolveProviderEndpoint(providerID string) (protocol string, baseURL string, ok bool) {
	p := strings.ToLower(strings.TrimSpace(providerID))
	if override, exists := c.endpointOverrides[p]; exists {
		proto := "openai"
		if p == "claude" {
			proto = "anthropic"
		}
		return proto, strings.TrimRight(override, "/"), true
	}

	switch p {
	case "openrouter":
		u := strings.TrimRight(c.cfg.OpenRouterBaseURL, "/")
		if u == "" {
			u = "https://openrouter.ai/api/v1"
		}
		return "openai", u, true
	case "groq":
		u := strings.TrimRight(c.cfg.GroqBaseURL, "/")
		if u == "" {
			u = "https://api.groq.com/openai/v1"
		}
		return "openai", u, true
	case "grok":
		return "openai", "https://api.x.ai/v1", true
	case "gemini":
		return "openai", "https://generativelanguage.googleapis.com/v1beta/openai", true
	case "openai":
		return "openai", "https://api.openai.com/v1", true
	case "claude":
		return "anthropic", "https://api.anthropic.com/v1", true
	case "deepseek":
		return "openai", "https://api.deepseek.com/v1", true
	default:
		return "", "", false
	}
}

func (c *Client) callJSON(ctx context.Context, view engine.SeatView, userPrompt string) (string, error) {
	seat := view.Seats[view.SeatIdx]
	maxTok := c.cfg.LLMMaxOutputTokens
	if maxTok <= 0 {
		maxTok = 220
	}
	if seat.MaxTokens > 0 && seat.MaxTokens < maxTok {
		maxTok = seat.MaxTokens
	}

	var providerID, apiKey string
	var billHouse bool

	if seat.Source == "byok" {
		// BYOK seat: completely independent of house provider setting and house budget ledger.
		providerID = strings.ToLower(strings.TrimSpace(seat.Provider))
		apiKey = strings.TrimSpace(seat.APIKey)
		if apiKey == "" {
			return "", fmt.Errorf("missing BYOK API key for seat %d", view.SeatIdx)
		}
		billHouse = false
	} else {
		// House seat: uses seat.Provider if explicitly set on the house model, else active HouseProvider().
		providerID = strings.ToLower(strings.TrimSpace(seat.Provider))
		if providerID == "" {
			providerID = c.HouseProvider()
		}
		if providerID == "groq" {
			apiKey = strings.TrimSpace(c.cfg.GroqAPIKey)
		} else {
			providerID = "openrouter"
			apiKey = strings.TrimSpace(c.cfg.OpenRouterAPIKey)
		}
		if apiKey == "" {
			return "", fmt.Errorf("house %s API key is not configured", providerID)
		}
		billHouse = true
	}

	proto, baseURL, ok := c.resolveProviderEndpoint(providerID)
	if !ok {
		return "", fmt.Errorf("unsupported provider %q", providerID)
	}

	contentText, _, err := c.invokeProvider(
		ctx,
		providerID,
		proto,
		baseURL,
		apiKey,
		seat.ModelSlug,
		BuildSystemPrompt(view),
		userPrompt,
		maxTok,
		c.cfg.LLMTemperature,
		billHouse,
		view.MatchID,
	)
	if err != nil {
		return "", err
	}

	extracted, err := extractJSONObject(contentText)
	if err != nil {
		return "", err
	}
	return extracted, nil
}

func (c *Client) invokeProvider(
	ctx context.Context,
	providerID, protocol, baseURL, apiKey, modelSlug, systemPrompt, userPrompt string,
	maxTok int,
	temp float64,
	billHouse bool,
	matchID string,
) (string, usageStats, error) {
	callTimeout := time.Duration(c.cfg.LLMTimeoutSeconds) * time.Second
	if callTimeout <= 0 {
		callTimeout = 25 * time.Second
	}
	// Allow headroom for 1 capped HTTP 429 Retry-After wait (<= 26s) on tight free-tier TPM models.
	totalTimeout := callTimeout + 30*time.Second
	callCtx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	var text string
	var usage usageStats
	var err error

	runOnce := func() (string, usageStats, error) {
		attemptCtx, attemptCancel := context.WithTimeout(callCtx, callTimeout)
		defer attemptCancel()
		if protocol == "anthropic" {
			return c.callAnthropic(attemptCtx, baseURL, apiKey, modelSlug, systemPrompt, userPrompt, maxTok, temp)
		}
		useMaxComp := false
		useRespFmt := !skipResponseFormatInitially(providerID, modelSlug)
		effort := "none"
		groqEffort := ""
		curMaxTok := maxTok
		if providerID == "openrouter" && isOpenRouterFreeSlug(modelSlug) && curMaxTok < 350 {
			curMaxTok = 350
		}

		// On Groq:
		// - openai/gpt-oss-* has 8000 TPM and spends tokens on internal reasoning, so set
		//   reasoning_effort="low" and ensure max_tokens >= 600.
		// - qwen/* has a tight 1000 OTPM free-tier limit (Groq counts requested max_tokens against
		//   OTPM), so keep max_tokens at normal ~220 and request reasoning_effort="none".
		// - allam-2-7b has a tight 6000 TPM / 4096 context ceiling; cap max_tokens to 160 so Groq
		//   reserves fewer TPM tokens per turn (responses are <=200 chars text + <=160 chars thought).
		if providerID == "groq" {
			if isGroqGPTOSSModel(modelSlug) {
				groqEffort = "low"
				if curMaxTok < 600 {
					curMaxTok = 600
				}
			} else if isGroqQwenModel(modelSlug) {
				groqEffort = "none"
			} else if isGroqAllamModel(modelSlug) && curMaxTok > 160 {
				curMaxTok = 160
			}
		}

		t, u, e := c.callOpenAICompat(attemptCtx, providerID, baseURL, apiKey, modelSlug, systemPrompt, userPrompt, curMaxTok, temp, useMaxComp, useRespFmt, effort, groqEffort)

		// Some OpenRouter reasoning endpoints reject reasoning.effort="none" with HTTP 400; retry with effort="low" and adequate token budget.
		if providerID == "openrouter" && isMandatoryReasoningErr(e) {
			effort = "low"
			if curMaxTok < 600 {
				curMaxTok = 600
			}
			t, u, e = c.callOpenAICompat(attemptCtx, providerID, baseURL, apiKey, modelSlug, systemPrompt, userPrompt, curMaxTok, temp, useMaxComp, useRespFmt, effort, groqEffort)
		}

		// Some Groq models reject specific reasoning_effort values; retry cleanly without reasoning_effort.
		if providerID == "groq" && groqEffort != "" && isUnsupportedReasoningEffortErr(e) {
			groqEffort = ""
			t, u, e = c.callOpenAICompat(attemptCtx, providerID, baseURL, apiKey, modelSlug, systemPrompt, userPrompt, curMaxTok, temp, useMaxComp, useRespFmt, effort, groqEffort)
		}

		// Some newer OpenAI / reasoning models require max_completion_tokens instead of max_tokens.
		if e != nil && strings.Contains(strings.ToLower(e.Error()), "max_completion_tokens") {
			useMaxComp = true
			t, u, e = c.callOpenAICompat(attemptCtx, providerID, baseURL, apiKey, modelSlug, systemPrompt, userPrompt, curMaxTok, temp, useMaxComp, useRespFmt, effort, groqEffort)
		}

		// If strict response_format=json_object causes HTTP 400 json_validate_failed/response_format
		// or empty content (common on ALLaM / Groq reasoning models), retry once without response_format
		// and rely on extractJSONObject. Never bump max_tokens on Groq non-gpt-oss models (tight OTPM/TPM).
		if useRespFmt && ((e != nil && isJSONFormatErr(e)) || (e == nil && strings.TrimSpace(t) == "")) {
			useRespFmt = false
			if (providerID != "groq" || isGroqGPTOSSModel(modelSlug)) && curMaxTok < 600 {
				curMaxTok = 600
			}
			t, u, e = c.callOpenAICompat(attemptCtx, providerID, baseURL, apiKey, modelSlug, systemPrompt, userPrompt, curMaxTok, temp, useMaxComp, useRespFmt, effort, groqEffort)
		}
		return t, u, e
	}

	// Honor short HTTP 429 Retry-After windows (at most 1 retry when retryAfter <= 24s; total wait <= 26s)
	// so tight 6,000 TPM free-tier seats (like Groq allam-2-7b) recover cleanly without triggering fallbacks.
	const (
		maxRateLimitRetries   = 1
		maxAcceptableRetryHdr = 24 * time.Second
		maxTotalRateLimitWait = 26 * time.Second
	)
	var totalWaited time.Duration
	for rlAttempt := 0; rlAttempt <= maxRateLimitRetries; rlAttempt++ {
		text, usage, err = runOnce()
		var rlErr *rateLimitError
		if err == nil || !errors.As(err, &rlErr) || rlAttempt >= maxRateLimitRetries {
			break
		}
		if rlErr.retryAfter > maxAcceptableRetryHdr {
			c.logger.Warn("llm provider rate-limited with long Retry-After; skipping wait",
				"provider", providerID,
				"model", modelSlug,
				"retry_after", rlErr.retryAfter.String(),
			)
			break
		}
		wait := rlErr.retryAfter
		if wait <= 0 {
			wait = 2 * time.Second
		} else {
			wait += 250 * time.Millisecond
		}
		remainingBudget := maxTotalRateLimitWait - totalWaited
		if remainingBudget <= 0 {
			break
		}
		if wait > remainingBudget {
			wait = remainingBudget
		}
		totalWaited += wait
		c.logger.Warn("llm provider rate-limited (HTTP 429); waiting before retry",
			"provider", providerID,
			"model", modelSlug,
			"retry_in", wait.String(),
			"attempt", rlAttempt+1,
		)
		timer := time.NewTimer(wait)
		select {
		case <-callCtx.Done():
			timer.Stop()
			err = callCtx.Err()
			rlAttempt = maxRateLimitRetries
		case <-timer.C:
		}
	}
	if err != nil {
		return "", usageStats{}, c.redactErr(err, apiKey)
	}

	if billHouse && c.store != nil && (usage.promptTokens > 0 || usage.completionTokens > 0) {
		cost := c.computeCost(providerID, modelSlug, usage.promptTokens, usage.completionTokens, usage.reportedCost)
		if recErr := c.store.RecordLLMUsage(context.Background(), matchID, modelSlug, usage.promptTokens, usage.completionTokens, cost); recErr != nil {
			c.logger.Warn("failed to record llm usage", "err", recErr)
		}
	}

	return text, usage, nil
}

type rateLimitError struct {
	msg        string
	retryAfter time.Duration
}

func (e *rateLimitError) Error() string {
	return e.msg
}

var tryAgainDurationRe = regexp.MustCompile(`(?i)try again in\s+(\d+(?:\.\d+)?)\s*(ms|s|m)\b`)

func parseRetryAfter(headerVal, body string) time.Duration {
	if hv := strings.TrimSpace(headerVal); hv != "" {
		if secs, err := strconv.ParseFloat(hv, 64); err == nil && secs > 0 {
			return time.Duration(secs * float64(time.Second))
		}
		if t, err := http.ParseTime(hv); err == nil {
			if d := time.Until(t); d > 0 {
				return d
			}
		}
	}
	if m := tryAgainDurationRe.FindStringSubmatch(body); len(m) == 3 {
		if val, err := strconv.ParseFloat(m[1], 64); err == nil && val > 0 {
			switch strings.ToLower(m[2]) {
			case "ms":
				return time.Duration(val * float64(time.Millisecond))
			case "s":
				return time.Duration(val * float64(time.Second))
			case "m":
				return time.Duration(val * float64(time.Minute))
			}
		}
	}
	return 0
}

func isGroqGPTOSSModel(slug string) bool {
	s := strings.ToLower(strings.TrimSpace(slug))
	return strings.HasPrefix(s, "openai/gpt-oss-") || strings.Contains(s, "gpt-oss")
}

func isGroqQwenModel(slug string) bool {
	s := strings.ToLower(strings.TrimSpace(slug))
	return strings.HasPrefix(s, "qwen/")
}

func isGroqAllamModel(slug string) bool {
	s := strings.ToLower(strings.TrimSpace(slug))
	return strings.Contains(s, "allam")
}

func isOpenRouterFreeSlug(slug string) bool {
	s := strings.ToLower(strings.TrimSpace(slug))
	return s == "openrouter/free" || strings.HasSuffix(s, ":free")
}

// skipResponseFormatInitially avoids burning an extra HTTP 400 retry against free-tier TPM/RPD
// limits on models that frequently reject strict response_format=json_object.
func skipResponseFormatInitially(providerID, slug string) bool {
	s := strings.ToLower(strings.TrimSpace(slug))
	if providerID == "groq" && isGroqAllamModel(s) {
		return true
	}
	if providerID != "openrouter" {
		return false
	}
	return strings.HasPrefix(s, "nvidia/nemotron-3-ultra") ||
		strings.HasPrefix(s, "nvidia/nemotron-3.5-lightning") ||
		strings.HasPrefix(s, "nvidia/nemotron-3-nano")
}

func isMandatoryReasoningErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 400") &&
		strings.Contains(msg, "reasoning") &&
		(strings.Contains(msg, "mandatory") || strings.Contains(msg, "cannot be disabled") || strings.Contains(msg, "required"))
}

func isUnsupportedReasoningEffortErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 400") && strings.Contains(msg, "reasoning_effort")
}

func isJSONFormatErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 400") &&
		(strings.Contains(msg, "json_validate_failed") ||
			strings.Contains(msg, "response_format") ||
			strings.Contains(msg, "failed to generate json") ||
			strings.Contains(msg, "json mode"))
}

func (c *Client) callOpenAICompat(
	ctx context.Context,
	providerID, baseURL, apiKey, modelSlug, systemPrompt, userPrompt string,
	maxTok int,
	temp float64,
	useMaxCompletionTokens bool,
	useResponseFormat bool,
	reasoningEffort string,
	groqReasoningEffort string,
) (string, usageStats, error) {
	reqBody := chatRequest{
		Model: modelSlug,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
		Temperature: temp,
	}
	if useResponseFormat {
		reqBody.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	if useMaxCompletionTokens {
		reqBody.MaxCompletionTokens = maxTok
	} else {
		reqBody.MaxTokens = maxTok
	}

	if providerID == "openrouter" {
		if reasoningEffort == "" {
			reasoningEffort = "none"
		}
		reqBody.Reasoning = &reasoningCfg{Effort: reasoningEffort, Exclude: true}
	} else if providerID == "groq" && groqReasoningEffort != "" {
		reqBody.ReasoningEffort = groqReasoningEffort
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", usageStats{}, fmt.Errorf("marshal llm request: %w", err)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", usageStats{}, fmt.Errorf("create llm request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	if providerID == "openrouter" {
		if c.cfg.PublicBaseURL != "" {
			req.Header.Set("HTTP-Referer", c.cfg.PublicBaseURL)
		}
		req.Header.Set("X-Title", "Imposter Inn")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", usageStats{}, fmt.Errorf("llm request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return "", usageStats{}, fmt.Errorf("read llm response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawBody := strings.TrimSpace(string(respBytes))
		snippet := c.redactWith(rawBody, apiKey)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		errMsg := fmt.Sprintf("llm HTTP %d (%s/%s): %s", resp.StatusCode, providerID, modelSlug, snippet)
		if resp.StatusCode == http.StatusTooManyRequests {
			return "", usageStats{}, &rateLimitError{
				msg:        errMsg,
				retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), rawBody),
			}
		}
		return "", usageStats{}, fmt.Errorf("%s", errMsg)
	}

	var parsed chatResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", usageStats{}, fmt.Errorf("decode llm envelope: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", usageStats{}, fmt.Errorf("llm provider error: %s", c.redactWith(parsed.Error.Message, apiKey))
	}
	if len(parsed.Choices) == 0 {
		return "", usageStats{}, fmt.Errorf("llm returned zero choices")
	}

	var u usageStats
	if parsed.Usage != nil {
		u.promptTokens = parsed.Usage.PromptTokens
		u.completionTokens = parsed.Usage.CompletionTokens
		u.reportedCost = parsed.Usage.Cost
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), u, nil
}

func (c *Client) callAnthropic(
	ctx context.Context,
	baseURL, apiKey, modelSlug, systemPrompt, userPrompt string,
	maxTok int,
	temp float64,
) (string, usageStats, error) {
	reqBody := anthropicRequest{
		Model:       modelSlug,
		MaxTokens:   maxTok,
		Temperature: temp,
		System:      systemPrompt,
		Messages: []chatMessage{
			{Role: "user", Content: userPrompt},
		},
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", usageStats{}, fmt.Errorf("marshal anthropic request: %w", err)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", usageStats{}, fmt.Errorf("create anthropic request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", anthropicVersionHeader)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", usageStats{}, fmt.Errorf("anthropic request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return "", usageStats{}, fmt.Errorf("read anthropic response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := c.redactWith(strings.TrimSpace(string(respBytes)), apiKey)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return "", usageStats{}, fmt.Errorf("claude HTTP %d (%s): %s", resp.StatusCode, modelSlug, snippet)
	}

	var parsed anthropicResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", usageStats{}, fmt.Errorf("decode anthropic envelope: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", usageStats{}, fmt.Errorf("claude provider error: %s", c.redactWith(parsed.Error.Message, apiKey))
	}

	var parts []string
	for _, block := range parsed.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			parts = append(parts, block.Text)
		}
	}
	if len(parts) == 0 {
		return "", usageStats{}, fmt.Errorf("claude returned empty content")
	}

	var u usageStats
	if parsed.Usage != nil {
		u.promptTokens = parsed.Usage.InputTokens
		u.completionTokens = parsed.Usage.OutputTokens
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), u, nil
}

func (c *Client) computeCost(providerID, slug string, promptTok, compTok int, reported *float64) float64 {
	if reported != nil && *reported >= 0 {
		return *reported
	}
	if providerID == "groq" || (providerID == "openrouter" && isOpenRouterFreeSlug(slug)) {
		// Groq and OpenRouter :free house models run at $0.
		return 0
	}
	c.priceMu.RLock()
	p, ok := c.prices[slug]
	c.priceMu.RUnlock()
	if ok {
		return float64(promptTok)*p.promptPerToken + float64(compTok)*p.completionPerToken
	}
	return float64(promptTok)*defaultPromptUSDPerToken + float64(compTok)*defaultCompletionUSDPerToken
}

func (c *Client) redactWith(s string, extraKey string) string {
	for _, k := range []string{extraKey, c.cfg.GroqAPIKey, c.cfg.OpenRouterAPIKey} {
		k = strings.TrimSpace(k)
		if k != "" {
			s = strings.ReplaceAll(s, k, "[REDACTED]")
		}
	}
	return s
}

func (c *Client) redactErr(err error, extraKey string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", c.redactWith(err.Error(), extraKey))
}

// stripThinkTags removes optional <think>...</think> reasoning prefixes emitted by thinking models.
func stripThinkTags(s string) string {
	for {
		lower := strings.ToLower(s)
		start := strings.Index(lower, "<think>")
		if start < 0 {
			return s
		}
		endRel := strings.Index(lower[start:], "</think>")
		if endRel < 0 {
			return s[:start]
		}
		s = s[:start] + s[start+endRel+len("</think>"):]
	}
}

// extractJSONObject cleanly extracts a valid JSON object, tolerating <think> blocks and markdown fences.
func extractJSONObject(raw string) (string, error) {
	s := strings.TrimSpace(stripThinkTags(raw))
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```JSON")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)

	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return "", fmt.Errorf("llm response did not contain a JSON object")
	}
	candidate := s[start : end+1]
	if json.Valid([]byte(candidate)) {
		return candidate, nil
	}
	// If leading/trailing braces outside JSON caused a mismatch, scan for the last valid JSON object.
	for i := end; i >= 0; i-- {
		if s[i] != '{' {
			continue
		}
		sub := s[i : end+1]
		if json.Valid([]byte(sub)) {
			return sub, nil
		}
	}
	return "", fmt.Errorf("llm response JSON object is malformed")
}
