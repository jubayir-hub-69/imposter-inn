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
