package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"imposter-inn/internal/config"
)

func TestLiveChainProxyUnreachableTimeoutAndURLs(t *testing.T) {
	release := make(chan struct{})
	hangingRPC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		hangingRPC.CloseClientConnections()
		hangingRPC.Close()
	}()

	cfg := &config.Config{
		GnoChainID:     "onyx-1",
		GnoRPCURL:      hangingRPC.URL,
		GnoGnowebURL:   "https://onyx.testnets.gno.land",
		GnoExplorerURL: "https://gnoscan.io",
		GnoRealmPath:   "gno.land/r/g1test/imposterinn",
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	proxy := newLiveChainProxy(cfg, logger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	start := time.Now()
	proxy.StartConnect(ctx, 120*time.Millisecond, 50*time.Millisecond)
	elapsed := time.Since(start)
	if elapsed > 1*time.Second {
		t.Fatalf("StartConnect blocked too long: %s", elapsed)
	}
	if proxy.Ready() {
		t.Fatalf("expected Ready() == false when RPC is unreachable")
	}
	if got := proxy.RealmURL(); got != "https://onyx.testnets.gno.land/r/g1test/imposterinn" {
		t.Fatalf("unexpected RealmURL: %q", got)
	}
	if got := proxy.TableURL(7); got != "https://onyx.testnets.gno.land/r/g1test/imposterinn:table/7" {
		t.Fatalf("unexpected TableURL: %q", got)
	}
	if got := proxy.TxExplorerURL("abc"); !strings.Contains(got, "txhash=abc") || !strings.Contains(got, "chainId=onyx-1") {
		t.Fatalf("unexpected TxExplorerURL: %q", got)
	}
	if _, err := proxy.EvalJSON(context.Background(), "GetLeaderboard()"); err == nil {
		t.Fatalf("expected error from EvalJSON while unreachable")
	}
	if _, err := proxy.AddressForRole("dealer"); err == nil {
		t.Fatalf("expected error from AddressForRole while unreachable")
	}
}

func TestProbeRPCUsesGETStatusAndValidatesResponse(t *testing.T) {
	var (
		gotMethod string
		gotPath   string
		respCode  = http.StatusOK
		respBody  = `{"jsonrpc":"2.0","id":"","result":{"node_info":{"network":"onyx-1"}}}`
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.WriteHeader(respCode)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	cfg := &config.Config{
		GnoChainID: "onyx-1",
		GnoRPCURL:  srv.URL,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	proxy := newLiveChainProxy(cfg, logger)

	// 1. Healthy GET /status returns nil.
	if err := proxy.probeRPC(context.Background(), srv.URL); err != nil {
		t.Fatalf("expected healthy GET /status to pass, got %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != "/status" {
		t.Fatalf("expected GET /status, got %s %s", gotMethod, gotPath)
	}

	// 2. Wrong chain ID must fail.
	respBody = `{"jsonrpc":"2.0","id":"","result":{"node_info":{"network":"gnoland-1"}}}`
	if err := proxy.probeRPC(context.Background(), srv.URL); err == nil {
		t.Fatalf("expected wrong chain ID to fail probeRPC")
	}

	// 3. Empty body must fail.
	respBody = "   "
	if err := proxy.probeRPC(context.Background(), srv.URL); err == nil {
		t.Fatalf("expected empty body to fail probeRPC")
	}

	// 4. JSON-RPC error payload (e.g. -32602 Invalid params) must fail even with HTTP 200.
	respBody = `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Invalid params"}}`
	if err := proxy.probeRPC(context.Background(), srv.URL); err == nil {
		t.Fatalf("expected JSON-RPC error payload to fail probeRPC")
	}

	// 5. Non-200 HTTP status must fail.
	respCode = http.StatusBadGateway
	respBody = `bad gateway`
	if err := proxy.probeRPC(context.Background(), srv.URL); err == nil {
		t.Fatalf("expected HTTP 502 to fail probeRPC")
	}
}

func TestFindHealthyRPCPrimaryHangSkipsWrongChainAndSelectsFallback(t *testing.T) {
	release := make(chan struct{})
	hangingPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		hangingPrimary.CloseClientConnections()
		hangingPrimary.Close()
	}()

	wrongChainFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"","result":{"node_info":{"network":"gnoland-1"}}}`))
	}))
	defer wrongChainFallback.Close()

	healthyFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/status" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"","result":{"node_info":{"network":"onyx-1"}}}`))
	}))
	defer healthyFallback.Close()

	cfg := &config.Config{
		GnoChainID: "onyx-1",
		GnoRPCURL:  hangingPrimary.URL,
		GnoRPCFallbackURLs: []string{
			wrongChainFallback.URL,
			healthyFallback.URL,
			hangingPrimary.URL, // duplicate must be deduplicated cleanly
		},
	}
	eps := cfg.GnoRPCEndpoints()
	if len(eps) != 3 {
		t.Fatalf("expected 3 deduplicated endpoints, got %v", eps)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	proxy := newLiveChainProxy(cfg, logger)

	selected, err := proxy.findHealthyRPC(context.Background(), 150*time.Millisecond)
	if err != nil {
		t.Fatalf("expected findHealthyRPC to fail over to healthy onyx-1 backup, got err: %v", err)
	}
	if selected != healthyFallback.URL {
		t.Fatalf("expected healthy fallback %s, got %s", healthyFallback.URL, selected)
	}
}
