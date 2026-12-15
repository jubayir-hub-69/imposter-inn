package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"imposter-inn/internal/engine"
)

const (
	availCacheTTLOK         = 45 * time.Second
	availCacheTTLDeepOK     = 90 * time.Second
	openRouterCatalogTTL    = 5 * time.Minute
	seatCheckPerCallTimeout = 8 * time.Second
)

type cachedAvailability struct {
	result    engine.SeatAvailability
	expiresAt time.Time
}

type availCacheStore struct {
	mu           sync.RWMutex
	entries      map[string]cachedAvailability
	orCatalog    map[string]bool
	orCatalogExp time.Time
}

func newAvailCacheStore() *availCacheStore {
	return &availCacheStore{
		entries:   make(map[string]cachedAvailability),
		orCatalog: make(map[string]bool),
	}
}

func availCacheKey(providerID, apiKey, modelSlug string, liveProbe bool) string {
	h := sha256.New()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(providerID))))
	h.Write([]byte("|"))
	h.Write([]byte(strings.TrimSpace(apiKey)))
	h.Write([]byte("|"))
	h.Write([]byte(strings.TrimSpace(modelSlug)))
	if liveProbe {
		h.Write([]byte("|live"))
	} else {
		h.Write([]byte("|meta"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *availCacheStore) get(key string) (engine.SeatAvailability, bool) {
	if s == nil {
		return engine.SeatAvailability{}, false
	}
	s.mu.RLock()
	e, ok := s.entries[key]
	s.mu.RUnlock()
	if !ok || time.Now().After(e.expiresAt) {
		return engine.SeatAvailability{}, false
	}
	return e.result, true
}

func (s *availCacheStore) set(key string, res engine.SeatAvailability, ttl time.Duration) {
	if s == nil || ttl <= 0 {
		return
	}
	s.mu.Lock()
	if len(s.entries) > 256 {
		now := time.Now()
		for k, v := range s.entries {
			if now.After(v.expiresAt) {
				delete(s.entries, k)
			}
		}
	}
	s.entries[key] = cachedAvailability{
		result:    res,
		expiresAt: time.Now().Add(ttl),
	}
	s.mu.Unlock()
}

func (s *availCacheStore) getOpenRouterCatalog() (map[string]bool, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.orCatalog) == 0 || time.Now().After(s.orCatalogExp) {
		return nil, false
	}
	return s.orCatalog, true
}

func (s *availCacheStore) setOpenRouterCatalog(models map[string]bool) {
	if s == nil || len(models) == 0 {
		return
	}
	s.mu.Lock()
	s.orCatalog = models
	s.orCatalogExp = time.Now().Add(openRouterCatalogTTL)
	s.mu.Unlock()
}

// ClassifyError maps provider HTTP/network/billing errors into a structured UI status
// and a clean user-facing message (never exposing API keys or raw stacks).
func (c *Client) ClassifyError(err error) (string, string) {
	if err == nil {
		return engine.AgentStatusAvailable, ""
	}
	lower := strings.ToLower(err.Error())

	if strings.Contains(lower, "http 402") ||
		strings.Contains(lower, "payment required") ||
		strings.Contains(lower, "insufficient_quota") ||
		strings.Contains(lower, "insufficient balance") ||
		strings.Contains(lower, "insufficient_balance") ||
		strings.Contains(lower, "credit balance is too low") ||
		strings.Contains(lower, "exceeded your current quota") ||
		strings.Contains(lower, "out of credits") ||
		strings.Contains(lower, "more credits") ||
		strings.Contains(lower, "requires credits") ||
		strings.Contains(lower, "key limit exceeded") ||
		strings.Contains(lower, "spending limit") ||
		strings.Contains(lower, "billing hard limit") {
		return engine.AgentStatusOutOfCredit, "Out of credits or quota exhausted on this provider. Top up credits or switch this seat to a free/different model."
	}

	if strings.Contains(lower, "http 401") ||
		strings.Contains(lower, "http 403") ||
		strings.Contains(lower, "invalid api key") ||
		strings.Contains(lower, "invalid_api_key") ||
		strings.Contains(lower, "incorrect api key") ||
		strings.Contains(lower, "api key not valid") ||
		strings.Contains(lower, "api_key_invalid") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "authentication_error") ||
		strings.Contains(lower, "is not configured") ||
		strings.Contains(lower, "missing byok api key") {
		return engine.AgentStatusAuthError, "API key is missing, invalid, or rejected by the provider. Check the key or switch this seat."
	}

	if strings.Contains(lower, "http 429") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "rate_limit") ||
		strings.Contains(lower, "too many requests") ||
		strings.Contains(lower, "temporarily rate-limited") ||
		strings.Contains(lower, "free-models-per-day") ||
		strings.Contains(lower, "requests per day") ||
		strings.Contains(lower, "tokens per minute") {
		if strings.Contains(lower, "free-models-per-day") {
			return engine.AgentStatusRateLimited, "OpenRouter daily free-tier limit reached (50 requests/day on $0 accounts). Switch to Groq or use a BYOK key."
		}
		return engine.AgentStatusRateLimited, "Provider rate limit reached right now. Wait a moment or switch this seat to another model."
	}

	if strings.Contains(lower, "http 404") ||
		strings.Contains(lower, "model_not_found") ||
		strings.Contains(lower, "no endpoints found") ||
		strings.Contains(lower, "does not exist") ||
		strings.Contains(lower, "not found") ||
		strings.Contains(lower, "deprecated") {
		return engine.AgentStatusUnavailable, "This model is currently unavailable or deprecated on the provider. Pick another model for this seat."
	}

	return engine.AgentStatusUnavailable, "Provider is temporarily unreachable or timed out. Retry shortly or switch this seat."
}

// CheckSeats verifies provider authentication, credit status, and model availability for all 4 seats
// in parallel, deduplicating identical (provider, key, model) combinations and caching healthy checks
// briefly so pre-deal checks never waste provider rate limits.
//
// When liveProbe is false (pre-round checks and automatic Home checks), only zero-token metadata/credit
// endpoints (/auth/key, /models) are queried so zero completion quota or credits are spent.
// When liveProbe is true (pre-deal verification or explicit Check Agents button), paid/BYOK providers
// that do not report billing balance on /models also receive a tiny minimal probe (cached for 90s).
func (c *Client) CheckSeats(ctx context.Context, seats [4]engine.SeatAssignment, liveProbe bool) [4]engine.SeatAvailability {
	var results [4]engine.SeatAvailability
	nowUnix := time.Now().Unix()

	type checkJob struct {
		providerID string
		apiKey     string
		modelSlug  string
		source     string
		seatIdxs   []int
		useDeep    bool
	}

	jobOrder := make([]string, 0, 4)
	jobs := make(map[string]*checkJob, 4)

	for i := 0; i < 4; i++ {
		seat := seats[i]
		label := seat.Label
		if label == "" {
			label = seat.ModelSlug
		}
		if label == "" {
			label = seat.AgentID
		}
		providerID, apiKey := c.resolveSeatCredentials(seat)
		modelSlug := strings.TrimSpace(seat.ModelSlug)

		baseRes := engine.SeatAvailability{
			SeatIdx:   i,
			AgentID:   seat.AgentID,
			Label:     label,
			Provider:  providerID,
			ModelID:   modelSlug,
			Source:    seat.Source,
			CheckedAt: nowUnix,
		}

		if modelSlug == "" {
			baseRes.Status = engine.AgentStatusUnavailable
			baseRes.Available = false
			baseRes.Reason = "No model selected for this seat."
			results[i] = baseRes
			continue
		}
		if apiKey == "" {
			baseRes.Status = engine.AgentStatusAuthError
			baseRes.Available = false
			if seat.Source == "byok" {
				baseRes.Reason = "BYOK API key is missing for this seat."
			} else {
				baseRes.Reason = fmt.Sprintf("Server %s API key is not configured.", strings.ToUpper(providerID))
			}
			results[i] = baseRes
			continue
		}

		// Deep completion probe is only needed when liveProbe is requested AND the provider
		// cannot reliably report out-of-credit balance via free metadata endpoints alone.
		// Never burn OpenRouter :free daily quota on routine probes; /auth/key + /models verify it for free.
		useDeep := liveProbe && !(providerID == "openrouter" && isOpenRouterFreeSlug(modelSlug)) && providerID != "groq"
		key := availCacheKey(providerID, apiKey, modelSlug, useDeep)

		if cached, ok := c.availCache.get(key); ok {
			cp := cached
			cp.SeatIdx = i
			cp.AgentID = seat.AgentID
			cp.Label = label
			cp.Source = seat.Source
			results[i] = cp
			continue
		}

		if existing, exists := jobs[key]; exists {
			existing.seatIdxs = append(existing.seatIdxs, i)
		} else {
			jobOrder = append(jobOrder, key)
			jobs[key] = &checkJob{
				providerID: providerID,
				apiKey:     apiKey,
				modelSlug:  modelSlug,
				source:     seat.Source,
				seatIdxs:   []int{i},
				useDeep:    useDeep,
			}
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex

	for _, cacheKey := range jobOrder {
		cacheKey := cacheKey
		job := jobs[cacheKey]
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkCtx, cancel := context.WithTimeout(ctx, seatCheckPerCallTimeout)
			defer cancel()

			checked := c.probeSingleSeat(checkCtx, job.providerID, job.apiKey, job.modelSlug, job.useDeep)
			if checked.Available {
				ttl := availCacheTTLOK
				if job.useDeep {
					ttl = availCacheTTLDeepOK
				}
				c.availCache.set(cacheKey, checked, ttl)
			}

			mu.Lock()
			for _, idx := range job.seatIdxs {
				seat := seats[idx]
				label := seat.Label
				if label == "" {
					label = seat.ModelSlug
				}
				cp := checked
				cp.SeatIdx = idx
				cp.AgentID = seat.AgentID
				cp.Label = label
				cp.Source = seat.Source
				results[idx] = cp
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

func (c *Client) resolveSeatCredentials(seat engine.SeatAssignment) (providerID, apiKey string) {
	if seat.Source == "byok" {
		return strings.ToLower(strings.TrimSpace(seat.Provider)), strings.TrimSpace(seat.APIKey)
	}
	providerID = strings.ToLower(strings.TrimSpace(seat.Provider))
	if providerID == "" {
		providerID = c.HouseProvider()
	}
	if providerID == "groq" {
		return "groq", strings.TrimSpace(c.cfg.GroqAPIKey)
	}
	return "openrouter", strings.TrimSpace(c.cfg.OpenRouterAPIKey)
}

func (c *Client) probeSingleSeat(ctx context.Context, providerID, apiKey, modelSlug string, deepProbe bool) engine.SeatAvailability {
	start := time.Now()
	out := engine.SeatAvailability{
		Provider:  providerID,
		ModelID:   modelSlug,
		CheckedAt: time.Now().Unix(),
	}

	proto, baseURL, ok := c.resolveProviderEndpoint(providerID)
	if !ok {
		out.Status = engine.AgentStatusUnavailable
		out.Reason = "Unsupported provider."
		return out
	}

	// Step 1: Fast zero-token provider metadata / credit / model check.
	var metaErr error
	if providerID == "openrouter" {
		metaErr = c.checkOpenRouterMetadata(ctx, baseURL, apiKey, modelSlug)
	} else {
		metaErr = c.checkGenericProviderModels(ctx, providerID, proto, baseURL, apiKey, modelSlug)
	}
	out.LatencyMs = time.Since(start).Milliseconds()
	if metaErr != nil {
		status, reason := c.ClassifyError(metaErr)
		out.Status = status
		out.Available = false
		out.Reason = reason
		return out
	}

	// Step 2: Optional tiny live completion probe (used for BYOK paid providers before deal
	// to catch $0 credit balance on providers whose /models endpoint ignores billing status).
	if deepProbe {
		_, _, err := c.invokeProvider(
			ctx,
			providerID,
			proto,
			baseURL,
			apiKey,
			modelSlug,
			"Reply with ok.",
			`Reply with {"ok":true}`,
			16,
			0.0,
			false,
			"",
		)
		out.LatencyMs = time.Since(start).Milliseconds()
		if err != nil {
			status, reason := c.ClassifyError(err)
			out.Status = status
			out.Available = false
			out.Reason = reason
			return out
		}
	}

	out.Status = engine.AgentStatusAvailable
	out.Available = true
	return out
}

func (c *Client) checkOpenRouterMetadata(ctx context.Context, baseURL, apiKey, modelSlug string) error {
	base := strings.TrimRight(baseURL, "/")

	// 1. Check /auth/key for key validity & credit limits (free metadata endpoint; 0 RPD cost).
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/auth/key", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.redactErr(err, apiKey)
	}
	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := c.redactWith(strings.TrimSpace(string(bodyBytes)), apiKey)
		if len(snippet) > 180 {
			snippet = snippet[:180]
		}
		return fmt.Errorf("openrouter HTTP %d: %s", resp.StatusCode, snippet)
	}

	var keyResp struct {
		Data struct {
			IsFreeTier     bool     `json:"is_free_tier"`
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
			UsageDaily     float64  `json:"usage_daily"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bodyBytes, &keyResp); err == nil {
		isFreeModel := isOpenRouterFreeSlug(modelSlug)
		if !isFreeModel {
			if keyResp.Data.Limit != nil && keyResp.Data.LimitRemaining != nil && *keyResp.Data.LimitRemaining <= 0 {
				return fmt.Errorf("openrouter HTTP 402: key limit exceeded (out of credits)")
			}
			if keyResp.Data.IsFreeTier && (keyResp.Data.LimitRemaining == nil || *keyResp.Data.LimitRemaining <= 0) {
				return fmt.Errorf("openrouter HTTP 402: free-tier key requires credits for paid model %s", modelSlug)
			}
		}
	}

	// 2. Verify model slug still exists in OpenRouter catalog (5-minute memory cache; 0 RPD cost).
	catalog, ok := c.availCache.getOpenRouterCatalog()
	if !ok {
		catReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
		if err == nil {
			if catResp, err := c.httpClient.Do(catReq); err == nil {
				catBytes, _ := io.ReadAll(io.LimitReader(catResp.Body, 16<<20))
				catResp.Body.Close()
				if catResp.StatusCode >= 200 && catResp.StatusCode < 300 {
					var parsed struct {
						Data []struct {
							ID string `json:"id"`
						} `json:"data"`
					}
					if json.Unmarshal(catBytes, &parsed) == nil && len(parsed.Data) > 0 {
						m := make(map[string]bool, len(parsed.Data))
						for _, item := range parsed.Data {
							m[item.ID] = true
						}
						c.availCache.setOpenRouterCatalog(m)
						catalog = m
						ok = true
					}
				}
			}
		}
	}
	if ok && !catalog[modelSlug] {
		return fmt.Errorf("openrouter HTTP 404: model_not_found %s", modelSlug)
	}
	return nil
}

func (c *Client) checkGenericProviderModels(ctx context.Context, providerID, proto, baseURL, apiKey, modelSlug string) error {
	endpoint := strings.TrimRight(baseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	if proto == "anthropic" {
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", anthropicVersionHeader)
	} else {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.redactErr(err, apiKey)
	}
	bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := c.redactWith(strings.TrimSpace(string(bodyBytes)), apiKey)
		if len(snippet) > 180 {
			snippet = snippet[:180]
		}
		return fmt.Errorf("%s HTTP %d: %s", providerID, resp.StatusCode, snippet)
	}

	// Verify model exists when the provider returns a standard { "data": [{ "id": "..." }] } catalog.
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err == nil && len(parsed.Data) > 0 {
		want := strings.ToLower(strings.TrimSpace(modelSlug))
		found := false
		for _, item := range parsed.Data {
			got := strings.ToLower(strings.TrimSpace(item.ID))
			gotNoPrefix := strings.TrimPrefix(got, "models/")
			if got == want || gotNoPrefix == want {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s HTTP 404: model_not_found %s", providerID, modelSlug)
		}
	}
	return nil
}
