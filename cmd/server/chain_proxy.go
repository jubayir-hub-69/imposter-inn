package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"imposter-inn/internal/api"
	"imposter-inn/internal/chain"
	"imposter-inn/internal/config"
	"imposter-inn/internal/engine"
)

var (
	_ engine.ChainBackend   = (*liveChainProxy)(nil)
	_ api.ChainQueryBackend = (*liveChainProxy)(nil)
)

// liveChainProxy wraps the live *chain.Client so the HTTP server can start
// immediately when the Gno.land RPC is temporarily unreachable and promote to
// full on-chain execution as soon as background live reconnection succeeds.
type liveChainProxy struct {
	cfg        *config.Config
	logger     *slog.Logger
	httpClient *http.Client

	mu     sync.RWMutex
	client *chain.Client
}

func newLiveChainProxy(cfg *config.Config, logger *slog.Logger) *liveChainProxy {
	return &liveChainProxy{
		cfg:        cfg,
		logger:     logger,
		httpClient: &http.Client{},
	}
}

func (p *liveChainProxy) get() *chain.Client {
	p.mu.RLock()
	c := p.client
	p.mu.RUnlock()
	return c
}

func (p *liveChainProxy) set(c *chain.Client) {
	p.mu.Lock()
	p.client = c
	p.mu.Unlock()
}

func (p *liveChainProxy) Ready() bool {
	return p.get() != nil
}

func (p *liveChainProxy) unavailableErr() error {
	return fmt.Errorf("gno chain (%s) RPC is currently unreachable; retrying live connection in the background", p.cfg.GnoChainID)
}

// probeRPC verifies live RPC reachability with strict context timeout so an unresponsive
// public endpoint never hangs startup or shutdown inside the underlying RPC client.
func (p *liveChainProxy) probeRPC(ctx context.Context) error {
	const statusReqBody = `{"jsonrpc":"2.0","id":1,"method":"status","params":[]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.GnoRPCURL, bytes.NewBufferString(statusReqBody))
	if err != nil {
		return fmt.Errorf("build rpc probe request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("rpc status probe failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("rpc status probe returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// StartConnect attempts an initial live chain connection, waiting at most startupWait
// before returning so the HTTP server stays available. If the RPC is unreachable, it
// continues retrying every retryInterval in the background until connected or ctx is canceled.
func (p *liveChainProxy) StartConnect(ctx context.Context, startupWait, retryInterval time.Duration) {
	if startupWait <= 0 {
		startupWait = 8 * time.Second
	}
	if retryInterval <= 0 {
		retryInterval = 15 * time.Second
	}

	firstDone := make(chan struct{})
	go func() {
		first := true
		for {
			if ctx.Err() != nil {
				if first {
					close(firstDone)
				}
				return
			}

			probeCtx, probeCancel := context.WithTimeout(ctx, startupWait)
			err := p.probeRPC(probeCtx)
			probeCancel()

			var c *chain.Client
			if err == nil {
				initCtx, initCancel := context.WithTimeout(ctx, 20*time.Second)
				c, err = chain.NewClient(initCtx, p.cfg, p.logger)
				initCancel()
			}
			if err == nil && c != nil {
				p.set(c)
				p.logger.Info("live gno chain client connected", "chain_id", p.cfg.GnoChainID, "realm", p.cfg.GnoRealmPath)
				if first {
					close(firstDone)
				}
				return
			}
			if ctx.Err() != nil {
				if first {
					close(firstDone)
				}
				return
			}

			p.logger.Warn("live gno chain RPC unreachable; retrying in background",
				"chain_id", p.cfg.GnoChainID,
				"rpc_url", p.cfg.GnoRPCURL,
				"retry_in", retryInterval.String(),
				"err", err,
			)
			if first {
				first = false
				close(firstDone)
			}

			t := time.NewTimer(retryInterval)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}()

	timer := time.NewTimer(startupWait)
	defer timer.Stop()
	select {
	case <-firstDone:
	case <-timer.C:
		p.logger.Warn("initial live gno chain connection timed out; starting HTTP server with chainReady=false while retrying in background",
			"chain_id", p.cfg.GnoChainID,
			"rpc_url", p.cfg.GnoRPCURL,
			"startup_wait", startupWait.String(),
		)
	case <-ctx.Done():
	}
}

func (p *liveChainProxy) AddressForRole(role string) (string, error) {
	if c := p.get(); c != nil {
		return c.AddressForRole(role)
	}
	return "", p.unavailableErr()
}

func (p *liveChainProxy) RealmPath() string {
	return p.cfg.GnoRealmPath
}

func (p *liveChainProxy) ChainID() string {
	return p.cfg.GnoChainID
}

func (p *liveChainProxy) RealmURL() string {
	if c := p.get(); c != nil {
		return c.RealmURL()
	}
	base := strings.TrimRight(p.cfg.GnoGnowebURL, "/")
	rel := strings.TrimPrefix(p.cfg.GnoRealmPath, "gno.land")
	return fmt.Sprintf("%s%s", base, rel)
}

func (p *liveChainProxy) TableURL(tableID int) string {
	if c := p.get(); c != nil {
		return c.TableURL(tableID)
	}
	base := strings.TrimRight(p.cfg.GnoGnowebURL, "/")
	rel := strings.TrimPrefix(p.cfg.GnoRealmPath, "gno.land")
	return fmt.Sprintf("%s%s:table/%d", base, rel, tableID)
}

func (p *liveChainProxy) TxExplorerURL(txHash string) string {
	if c := p.get(); c != nil {
		return c.TxExplorerURL(txHash)
	}
	base := strings.TrimRight(p.cfg.GnoExplorerURL, "/")
	if txHash == "" {
		return fmt.Sprintf("%s/?chainId=%s", base, url.QueryEscape(p.cfg.GnoChainID))
	}
	return fmt.Sprintf("%s/transactions/details?txhash=%s&chainId=%s", base, url.QueryEscape(txHash), url.QueryEscape(p.cfg.GnoChainID))
}

func (p *liveChainProxy) EvalJSON(ctx context.Context, expr string) (string, error) {
	if c := p.get(); c != nil {
		return c.EvalJSON(ctx, expr)
	}
	return "", p.unavailableErr()
}

func (p *liveChainProxy) CreateTableWithCommit(
	ctx context.Context,
	mode int,
	seatAddrs [4]string,
	agentIDs [4]string,
	modelLabels [4]string,
	sources [4]string,
	buildCommit func(tableID int) string,
) (int, string, chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.CreateTableWithCommit(ctx, mode, seatAddrs, agentIDs, modelLabels, sources, buildCommit)
	}
	return 0, "", chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) Ask(ctx context.Context, seatRole string, tableID, to int, text string) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.Ask(ctx, seatRole, tableID, to, text)
	}
	return chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) Answer(ctx context.Context, seatRole string, tableID int, text string) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.Answer(ctx, seatRole, tableID, text)
	}
	return chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) Say(ctx context.Context, seatRole string, tableID int, text string) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.Say(ctx, seatRole, tableID, text)
	}
	return chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) SubmitPoll(ctx context.Context, seatRole string, tableID, suspect, confidence int) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.SubmitPoll(ctx, seatRole, tableID, suspect, confidence)
	}
	return chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) CastVote(ctx context.Context, seatRole string, tableID, suspect int) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.CastVote(ctx, seatRole, tableID, suspect)
	}
	return chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) Reveal(ctx context.Context, tableID, imposterSeat int, secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt string) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.Reveal(ctx, tableID, imposterSeat, secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt)
	}
	return chain.TxResult{}, p.unavailableErr()
}

func (p *liveChainProxy) AbortStale(ctx context.Context, tableID int) (chain.TxResult, error) {
	if c := p.get(); c != nil {
		return c.AbortStale(ctx, tableID)
	}
	return chain.TxResult{}, p.unavailableErr()
}
