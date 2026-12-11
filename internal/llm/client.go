package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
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
)

type modelPrice struct {
	promptPerToken     float64
	completionPerToken float64
}

type Client struct {
	cfg        *config.Config
	store      *store.Store
	httpClient *http.Client
	logger     *slog.Logger

	priceMu sync.RWMutex
	prices  map[string]modelPrice
}

func NewClient(cfg *config.Config, st *store.Store, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	timeout := time.Duration(cfg.LLMTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	return &Client{
		cfg:   cfg,
		store: st,
		httpClient: &http.Client{
			Timeout: timeout + 5*time.Second,
		},
		logger: logger,
		prices: make(map[string]modelPrice),
	}
}

func (c *Client) IsConfigured() bool {
	return strings.TrimSpace(c.cfg.OpenRouterAPIKey) != ""
}

// ValidateRosterSlugs fetches GET {BaseURL}/models (no key required on OpenRouter),
// populates live per-token pricing for accurate budget accounting, and returns any missing slugs.
func (c *Client) ValidateRosterSlugs(ctx context.Context, roster []content.AgentSpec) ([]string, error) {
	modelsURL := strings.TrimRight(c.cfg.OpenRouterBaseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, err
	}
	if c.IsConfigured() {
		req.Header.Set("Authorization", "Bearer "+c.cfg.OpenRouterAPIKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch models catalog: %w", c.redactErr(err))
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

	var missing []string
	for _, a := range roster {
		if !present[a.Slug] {
			missing = append(missing, a.Slug)
		}
	}
	return missing, nil
}

func (c *Client) Ask(ctx context.Context, view engine.SeatView, retryHint string) (engine.AskMove, error) {
	raw, err := c.callJSON(ctx, view, BuildAskPrompt(view, retryHint))
	if err != nil {
		return engine.AskMove{}, err
	}
	var mv engine.AskMove
	if err := json.Unmarshal([]byte(raw), &mv); err != nil {
		return engine.AskMove{}, fmt.Errorf("parse ask json: %w", err)
	}
	return mv, nil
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
	var mv engine.PollMove
	if err := json.Unmarshal([]byte(raw), &mv); err != nil {
		return engine.PollMove{}, fmt.Errorf("parse poll json: %w", err)
	}
	return mv, nil
}

func (c *Client) Vote(ctx context.Context, view engine.SeatView, retryHint string) (engine.VoteMove, error) {
	raw, err := c.callJSON(ctx, view, BuildVotePrompt(view, retryHint))
	if err != nil {
		return engine.VoteMove{}, err
	}
	var mv engine.VoteMove
	if err := json.Unmarshal([]byte(raw), &mv); err != nil {
		return engine.VoteMove{}, fmt.Errorf("parse vote json: %w", err)
	}
	return mv, nil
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
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	Reasoning      *reasoningCfg   `json:"reasoning,omitempty"`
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

func (c *Client) callJSON(ctx context.Context, view engine.SeatView, userPrompt string) (string, error) {
	if !c.IsConfigured() {
		return "", fmt.Errorf("llm api key is not configured")
	}

	seat := view.Seats[view.SeatIdx]
	maxTok := c.cfg.LLMMaxOutputTokens
	if maxTok <= 0 {
		maxTok = 220
	}
	if seat.MaxTokens > 0 && seat.MaxTokens < maxTok {
		maxTok = seat.MaxTokens
	}

	reqBody := chatRequest{
		Model: seat.ModelSlug,
		Messages: []chatMessage{
			{Role: "system", Content: BuildSystemPrompt(view)},
			{Role: "user", Content: userPrompt},
		},
		Temperature:    c.cfg.LLMTemperature,
		MaxTokens:      maxTok,
		ResponseFormat: &responseFormat{Type: "json_object"},
	}

	// OpenRouter supports explicit reasoning disablement; omit on non-OpenRouter OpenAI-compatible providers.
	if strings.Contains(strings.ToLower(c.cfg.OpenRouterBaseURL), "openrouter.ai") {
		reqBody.Reasoning = &reasoningCfg{Effort: "none", Exclude: true}
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal llm request: %w", err)
	}

	callTimeout := time.Duration(c.cfg.LLMTimeoutSeconds) * time.Second
	if callTimeout <= 0 {
		callTimeout = 25 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	endpoint := strings.TrimRight(c.cfg.OpenRouterBaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("create llm request: %w", c.redactErr(err))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.OpenRouterAPIKey)
	if c.cfg.PublicBaseURL != "" {
		req.Header.Set("HTTP-Referer", c.cfg.PublicBaseURL)
	}
	req.Header.Set("X-Title", "Imposter Inn")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("llm request failed: %w", c.redactErr(err))
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return "", fmt.Errorf("read llm response: %w", c.redactErr(err))
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := c.redactString(strings.TrimSpace(string(respBytes)))
		if len(snippet) > 180 {
			snippet = snippet[:180]
		}
		return "", fmt.Errorf("llm HTTP %d (%s): %s", resp.StatusCode, seat.ModelSlug, snippet)
	}

	var parsed chatResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode llm envelope: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", fmt.Errorf("llm provider error: %s", c.redactString(parsed.Error.Message))
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("llm returned zero choices")
	}

	if parsed.Usage != nil {
		cost := c.computeCost(seat.ModelSlug, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, parsed.Usage.Cost)
		if c.store != nil {
			if err := c.store.RecordLLMUsage(context.Background(), view.MatchID, seat.ModelSlug, parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens, cost); err != nil {
				c.logger.Warn("failed to record llm usage", "err", err)
			}
		}
	}

	contentText := strings.TrimSpace(parsed.Choices[0].Message.Content)
	extracted, err := extractJSONObject(contentText)
	if err != nil {
		return "", err
	}
	return extracted, nil
}

func (c *Client) computeCost(slug string, promptTok, compTok int, reported *float64) float64 {
	if reported != nil && *reported >= 0 {
		return *reported
	}
	c.priceMu.RLock()
	p, ok := c.prices[slug]
	c.priceMu.RUnlock()
	if ok {
		return float64(promptTok)*p.promptPerToken + float64(compTok)*p.completionPerToken
	}
	return float64(promptTok)*defaultPromptUSDPerToken + float64(compTok)*defaultCompletionUSDPerToken
}

func (c *Client) redactString(s string) string {
	key := strings.TrimSpace(c.cfg.OpenRouterAPIKey)
	if key != "" {
		s = strings.ReplaceAll(s, key, "[REDACTED]")
	}
	return s
}

func (c *Client) redactErr(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", c.redactString(err.Error()))
}

// extractJSONObject cleanly extracts the outermost {...} JSON object, tolerating accidental markdown fences.
func extractJSONObject(raw string) (string, error) {
	s := strings.TrimSpace(raw)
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
	if !json.Valid([]byte(candidate)) {
		return "", fmt.Errorf("llm response JSON object is malformed")
	}
	return candidate, nil
}
