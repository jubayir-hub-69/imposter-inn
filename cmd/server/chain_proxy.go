package main

import (
	"bytes"
	"context"
	"encoding/json"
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
	_ engine.ChainBackend                                        = (*liveChainProxy)(nil)
	_ api.ChainQueryBackend                                      = (*liveChainProxy)(nil)
	_ interface{ Render(context.Context, string) (string, error) } = (*liveChainProxy)(nil)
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

const backgroundProbeTimeout = 20 * time.Second

// probeRPC verifies live RPC reachability for rpcURL via GET /status with strict context timeout,
// checking HTTP 200, non-empty JSON body without JSON-RPC errors, and exact chain ID match.
func (p *liveChainProxy) probeRPC(ctx context.Context, rpcURL string) error {
	statusURL := strings.TrimRight(strings.TrimSpace(rpcURL), "/") + "/status"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
	if err != nil {
		return fmt.Errorf("build rpc probe request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("rpc status probe failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("read rpc status probe body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("rpc status probe returned HTTP %d", resp.StatusCode)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return fmt.Errorf("rpc status probe returned empty body")
	}

	var rpcEnv struct {
		Error  json.RawMessage `json:"error"`
		Result struct {
			NodeInfo struct {
				Network string `json:"network"`
			} `json:"node_info"`
		} `json:"result"`
	}
	if err := json.Unmarshal(trimmed, &rpcEnv); err != nil {
		return fmt.Errorf("rpc status probe returned invalid json: %w", err)
	}
	errTrim := bytes.TrimSpace(rpcEnv.Error)
	if len(errTrim) > 0 && !bytes.Equal(errTrim, []byte("null")) {
		return fmt.Errorf("rpc status probe returned rpc error: %s", string(errTrim))
	}
	network := strings.TrimSpace(rpcEnv.Result.NodeInfo.Network)
	if network == "" {
		return fmt.Errorf("rpc status probe missing result.node_info.network")
	}
	if p.cfg.GnoChainID != "" && network != p.cfg.GnoChainID {
		return fmt.Errorf("rpc chain ID mismatch: expected %q, got %q", p.cfg.GnoChainID, network)
	}
	return nil
}

// findHealthyRPC probes [GnoRPCURL, ...GnoRPCFallbackURLs] in order and returns the first
// endpoint whose GET /status succeeds and matches cfg.GnoChainID.
func (p *liveChainProxy) findHealthyRPC(ctx context.Context, perEndpointTimeout time.Duration) (string, error) {
	endpoints := p.cfg.GnoRPCEndpoints()
	if len(endpoints) == 0 {
		return "", fmt.Errorf("no GNO RPC endpoints configured")
	}
	var lastErr error
	for idx, ep := range endpoints {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		probeCtx, probeCancel := context.WithTimeout(ctx, perEndpointTimeout)
		err := p.probeRPC(probeCtx, ep)
		probeCancel()
		if err == nil {
			if idx > 0 {
				p.logger.Warn("primary gno RPC unhealthy; selected fallback RPC endpoint",
					"chain_id", p.cfg.GnoChainID,
					"primary_rpc", endpoints[0],
					"selected_rpc", ep,
				)
			}
			return ep, nil
		}
		lastErr = fmt.Errorf("%s: %w", ep, err)
		if idx+1 < len(endpoints) {
			p.logger.Warn("gno RPC probe failed; trying next fallback endpoint",
				"chain_id", p.cfg.GnoChainID,
				"failed_rpc", ep,
				"next_rpc", endpoints[idx+1],
				"err", err,
			)
		}
	}
	return "", lastErr
}

// StartConnect attempts an initial live chain connection, waiting at most startupWait
// before returning so the HTTP server stays available. If all RPCs are unreachable, it
// continues retrying every retryInterval in the background (with a 20s probe timeout)
// until connected or ctx is canceled.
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

			probeTimeout := backgroundProbeTimeout
			if first {
				probeTimeout = startupWait
				if len(p.cfg.GnoRPCEndpoints()) > 1 && startupWait >= 2*time.Second {
					// Give primary half of startupWait (at least 2s) so a healthy fallback can
					// be promoted quickly when primary is hanging.
					half := startupWait / 2
					if half < 2*time.Second {
						half = 2 * time.Second
					}
					probeTimeout = half
				}
			}

			healthyURL, err := p.findHealthyRPC(ctx, probeTimeout)

			var c *chain.Client
			if err == nil {
				initCtx, initCancel := context.WithTimeout(ctx, 45*time.Second)
				c, err = chain.NewClientWithInitialRPC(initCtx, p.cfg, healthyURL, p.logger)
				initCancel()
			}
			if err == nil && c != nil {
				p.set(c)
				p.logger.Info("live gno chain client connected",
					"chain_id", p.cfg.GnoChainID,
					"realm", p.cfg.GnoRealmPath,
					"rpc_url", c.ActiveRPCURL(),
				)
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
				"rpc_endpoints", p.cfg.GnoRPCEndpoints(),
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
			"rpc_endpoints", p.cfg.GnoRPCEndpoints(),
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

func (p *liveChainProxy) Render(ctx context.Context, subpath string) (string, error) {
	if c := p.get(); c != nil {
		return c.Render(ctx, subpath)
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

func (p *liveChainProxy) CheckMatchFunding(ctx context.Context) error {
	if c := p.get(); c != nil {
		return c.CheckMatchFunding(ctx)
	}
	return p.unavailableErr()
}
