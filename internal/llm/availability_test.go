package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"imposter-inn/internal/config"
	"imposter-inn/internal/engine"
)

func TestClassifyError(t *testing.T) {
	c := NewClient(&config.Config{}, nil, nil)

	cases := []struct {
		name string
		err  error
		want string
	}{
		{"openrouter 402", errors.New("llm HTTP 402 (openrouter/x): Insufficient credits"), engine.AgentStatusOutOfCredit},
		{"openai quota", errors.New("llm HTTP 429 (openai/gpt-4o-mini): You exceeded your current quota, insufficient_quota"), engine.AgentStatusOutOfCredit},
		{"claude billing", errors.New("claude HTTP 400 (claude-haiku-4-5): Your credit balance is too low to access the Anthropic API"), engine.AgentStatusOutOfCredit},
		{"deepseek balance", errors.New("llm HTTP 402 (deepseek/deepseek-chat): Insufficient Balance"), engine.AgentStatusOutOfCredit},
		{"auth 401", errors.New("llm HTTP 401 (groq/allam-2-7b): invalid_api_key"), engine.AgentStatusAuthError},
		{"openrouter free rpd", errors.New("llm HTTP 429 (openrouter/x:free): Rate limit exceeded: free-models-per-day"), engine.AgentStatusRateLimited},
		{"model 404", errors.New("llm HTTP 404 (openrouter/old-model): No endpoints found"), engine.AgentStatusUnavailable},
		{"provider 503", errors.New("llm HTTP 503 (groq/x): overloaded"), engine.AgentStatusUnavailable},
	}

	for _, tc := range cases {
		got, reason := c.ClassifyError(tc.err)
		if got != tc.want {
			t.Errorf("%s: ClassifyError() status = %q, want %q (reason=%q)", tc.name, got, tc.want, reason)
		}
		if reason == "" {
			t.Errorf("%s: expected non-empty user-friendly reason", tc.name)
		}
	}
}

func TestCheckSeatsOpenRouterCreditsAndModels(t *testing.T) {
	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/key":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"is_free_tier":true,"limit":0,"limit_remaining":0,"usage_daily":0}}`))
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"nvidia/nemotron-3.5-super-vl:free"},{"id":"openai/gpt-4o-mini"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer orSrv.Close()

	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o-mini"}]}`))
		case "/chat/completions":
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"message":"insufficient_quota for key sk-secret-test-999"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer openaiSrv.Close()

	cfg := &config.Config{
		OpenRouterAPIKey:  "sk-or-test-free-key",
		OpenRouterBaseURL: orSrv.URL,
		LLMTimeoutSeconds: 10,
	}
	c := NewClient(cfg, nil, nil)
	c.endpointOverrides["openrouter"] = orSrv.URL
	c.endpointOverrides["openai"] = openaiSrv.URL

	seats := [4]engine.SeatAssignment{
		// Seat 0: OpenRouter :free model on $0 free key -> AVAILABLE!
		{Idx: 0, Label: "Nemotron 3.5 Super", Source: "house", Provider: "openrouter", ModelSlug: "nvidia/nemotron-3.5-super-vl:free"},
		// Seat 1: OpenRouter PAID model on $0 free key -> OUT OF CREDIT!
		{Idx: 1, Label: "GPT-4o Mini", Source: "house", Provider: "openrouter", ModelSlug: "openai/gpt-4o-mini"},
		// Seat 2: OpenRouter deprecated/removed model -> UNAVAILABLE!
		{Idx: 2, Label: "Old Temp Model", Source: "house", Provider: "openrouter", ModelSlug: "temp/expired-model:free"},
		// Seat 3: OpenAI BYOK key whose /models passes but /chat/completions returns 402 -> OUT OF CREDIT on liveProbe!
		{Idx: 3, Label: "GPT-4o Mini (BYOK)", Source: "byok", Provider: "openai", ModelSlug: "gpt-4o-mini", APIKey: "sk-secret-test-999"},
	}

	res := c.CheckSeats(context.Background(), seats, true)

	if !res[0].Available || res[0].Status != engine.AgentStatusAvailable {
		t.Fatalf("seat 0 (:free model) expected available, got %+v", res[0])
	}
	if res[1].Available || res[1].Status != engine.AgentStatusOutOfCredit {
		t.Fatalf("seat 1 (paid model on $0 key) expected out_of_credit, got %+v", res[1])
	}
	if res[2].Available || res[2].Status != engine.AgentStatusUnavailable {
		t.Fatalf("seat 2 (removed model) expected unavailable, got %+v", res[2])
	}
	if res[3].Available || res[3].Status != engine.AgentStatusOutOfCredit {
		t.Fatalf("seat 3 (BYOK 402 on live probe) expected out_of_credit, got %+v", res[3])
	}
	if strings.Contains(res[3].Reason, "sk-secret-test-999") {
		t.Fatalf("secret API key leaked into availability reason: %q", res[3].Reason)
	}
}
