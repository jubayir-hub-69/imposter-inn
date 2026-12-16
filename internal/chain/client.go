package chain

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoclient"
	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/tm2/pkg/amino"
	rpcclient "github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	bfttypes "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"

	"imposter-inn/internal/config"
)

type ctypesStatus struct {
	Network           string
	LatestBlockHeight int64
}

type TxResult struct {
	Hash    string
	Height  int64
	Data    string
	GasUsed int64
}

// TableSummary mirrors realm/imposterinn/types.gno TableSummary for on-chain state verification.
type TableSummary struct {
	ID               int
	Mode             int
	Phase            int
	Commit           string
	Round            int
	Turn             int
	ExpectAnswer     bool
	PendingTarget    int
	MsgCount         int
	TranscriptPruned bool
	DeadlineUnix     int64
	ImposterSeat     int
	Accused          int
	InsidersWin      bool
	SeatAddrs        [4]string
}

type rpcTransport interface {
	Status(ctx context.Context, heightGte *int64) (*ctypes.ResultStatus, error)
	ABCIQuery(ctx context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error)
	BroadcastTxSync(ctx context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTx, error)
	BroadcastTxCommit(ctx context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTxCommit, error)
	Tx(ctx context.Context, hash []byte) (*ctypes.ResultTx, error)
}

type rpcEntry struct {
	url    string
	client rpcTransport
}

type retryPolicy struct {
	rpcRequestTimeout       time.Duration
	readAttemptTimeout      time.Duration
	broadcastAttemptTimeout time.Duration
	failoverProbeTimeout    time.Duration
	confirmTimeout          time.Duration
	confirmInitialDelay     time.Duration
	confirmPollInterval     time.Duration
	confirmStatusDelay      time.Duration
	checkBeforeResendPolls  int
	maxReadAttempts         int
	maxWriteAttempts        int
	backoffSchedule         []time.Duration
	maxJitter               time.Duration
}

func defaultRetryPolicy() retryPolicy {
	return retryPolicy{
		rpcRequestTimeout:       45 * time.Second,
		readAttemptTimeout:      25 * time.Second,
		broadcastAttemptTimeout: 25 * time.Second,
		failoverProbeTimeout:    10 * time.Second,
		confirmTimeout:          45 * time.Second,
		confirmInitialDelay:     1200 * time.Millisecond,
		confirmPollInterval:     2 * time.Second,
		confirmStatusDelay:      8 * time.Second,
		checkBeforeResendPolls:  3,
		maxReadAttempts:         4,
		maxWriteAttempts:        4,
		backoffSchedule:         []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second},
		maxJitter:               400 * time.Millisecond,
	}
}

type signerQueue struct {
	mu      sync.Mutex
	role    string
	addr    crypto.Address
	signer  gnoclient.Signer
	acctNum uint64
	seqNum  uint64
	synced  bool
}

type stateVerifier func(ctx context.Context) (bool, error)

type Client struct {
	cfg           *config.Config
	rpcMu         sync.RWMutex
	failoverMu    sync.Mutex
	endpoints     []rpcEntry
	activeIdx     int
	probeHTTP     *http.Client
	probeStatusFn func(ctx context.Context, ep rpcEntry) (string, int64, error)
	logger        *slog.Logger
	policy        retryPolicy
	dealer        *signerQueue
	agents        map[string]*signerQueue // "agent1".."agent8"
	gasPriceN     int64                   // numerator ugnot per gasPriceD gas
	gasPriceD     int64
}

func NewClient(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*Client, error) {
	return NewClientWithInitialRPC(ctx, cfg, "", logger)
}

// NewClientWithInitialRPC connects to the Gno chain using all configured RPC endpoints
// [GNO_RPC_URL, ...GNO_RPC_FALLBACK_URLS], preferring preferredURL first if provided while
// keeping all endpoints registered for automatic runtime failover.
func NewClientWithInitialRPC(ctx context.Context, cfg *config.Config, preferredURL string, logger *slog.Logger) (*Client, error) {
	if logger == nil {
		logger = slog.Default()
	}
	policy := defaultRetryPolicy()
	rawURLs := cfg.GnoRPCEndpoints()
	if len(rawURLs) == 0 {
		return nil, fmt.Errorf("no GNO RPC endpoints configured")
	}

	entries := make([]rpcEntry, 0, len(rawURLs))
	for _, u := range rawURLs {
		rpc, err := rpcclient.NewHTTPClient(u, rpcclient.WithRequestTimeout(policy.rpcRequestTimeout))
		if err != nil {
			logger.Warn("skipping invalid gno rpc url", "rpc_url", u, "err", err)
			continue
		}
		entries = append(entries, rpcEntry{url: u, client: rpc})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("create gno rpc client: no valid RPC URLs in %v", rawURLs)
	}

	c := &Client{
		cfg:       cfg,
		endpoints: entries,
		activeIdx: 0,
		probeHTTP: &http.Client{},
		logger:    logger,
		policy:    policy,
		agents:    make(map[string]*signerQueue, 8),
		gasPriceN: 1,
		gasPriceD: 1000,
	}

	// Build candidate probe order: preferredURL first (if specified and present), then the rest.
	order := make([]int, 0, len(entries))
	prefTrim := strings.TrimRight(strings.TrimSpace(preferredURL), "/")
	if prefTrim != "" {
		for i, ep := range entries {
			if strings.TrimRight(ep.url, "/") == prefTrim {
				order = append(order, i)
				break
			}
		}
	}
	for i := range entries {
		already := false
		for _, idx := range order {
			if idx == i {
				already = true
				break
			}
		}
		if !already {
			order = append(order, i)
		}
	}

	// 1. Verify chain ID against live RPC status across candidate endpoints.
	var status *ctypesStatus
	var statusErr error
	selectedIdx := -1
	for _, idx := range order {
		ep := entries[idx]
		epAttempts := policy.maxReadAttempts
		if len(order) > 1 {
			epAttempts = 2
		}
		for attempt := 1; attempt <= epAttempts; attempt++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			probeTimeout := policy.readAttemptTimeout
			if len(order) > 1 && probeTimeout > 12*time.Second {
				probeTimeout = 12 * time.Second
			}
			stCtx, cancel := context.WithTimeout(ctx, probeTimeout)
			netName, height, err := c.probeEndpointStatus(stCtx, ep)
			cancel()
			if err == nil {
				if netName != cfg.GnoChainID {
					statusErr = fmt.Errorf("chain ID mismatch on %s: config GNO_CHAIN_ID=%q, rpc live network=%q", ep.url, cfg.GnoChainID, netName)
					logger.Warn("rpc endpoint chain ID mismatch; skipping",
						"rpc_url", ep.url,
						"expected_chain_id", cfg.GnoChainID,
						"actual_chain_id", netName,
					)
					break
				}
				status = &ctypesStatus{
					Network:           netName,
					LatestBlockHeight: height,
				}
				statusErr = nil
				selectedIdx = idx
				break
			}
			statusErr = err
			if attempt < epAttempts {
				logger.Warn("rpc status transient error, retrying", "rpc_url", ep.url, "attempt", attempt, "max_attempts", epAttempts, "err", err)
				if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
					return nil, err
				}
			}
		}
		if selectedIdx >= 0 {
			break
		}
	}
	if statusErr != nil || status == nil || selectedIdx < 0 {
		return nil, fmt.Errorf("query rpc status: %w", statusErr)
	}
	c.activeIdx = selectedIdx
	logger.Info("connected to gno chain",
		"chain_id", status.Network,
		"height", status.LatestBlockHeight,
		"rpc_url", entries[selectedIdx].url,
		"fallbacks", len(entries)-1,
	)

	// 2. Refresh live gas price (best-effort; falls back to 1ugnot/1000gas floor).
	gpCtx, gpCancel := context.WithTimeout(ctx, 12*time.Second)
	c.refreshGasPrice(gpCtx)
	gpCancel()

	// 3. Initialize dealer + 8 agent signers (never log mnemonics).
	dealerQ, err := newSignerQueue("dealer", cfg.DealerMnemonic, cfg.GnoChainID)
	if err != nil {
		return nil, fmt.Errorf("init dealer signer: %w", err)
	}
	c.dealer = dealerQ

	for i := 0; i < 8; i++ {
		role := fmt.Sprintf("agent%d", i+1)
		q, err := newSignerQueue(role, cfg.AgentMnemonics[i], cfg.GnoChainID)
		if err != nil {
			return nil, fmt.Errorf("init %s signer: %w", role, err)
		}
		c.agents[role] = q
	}

	// 4. Verify balances on startup (warn below threshold; refuse if dealer cannot fund a match).
	if err := c.checkStartupBalances(ctx); err != nil {
		return nil, err
	}

	return c, nil
}

func (c *Client) activeRPC() (rpcTransport, int, string) {
	c.rpcMu.RLock()
	defer c.rpcMu.RUnlock()
	if len(c.endpoints) == 0 {
		return nil, -1, ""
	}
	idx := c.activeIdx
	if idx < 0 || idx >= len(c.endpoints) {
		idx = 0
	}
	ep := c.endpoints[idx]
	return ep.client, idx, ep.url
}

// ActiveRPCURL returns the currently active RPC endpoint URL.
func (c *Client) ActiveRPCURL() string {
	_, _, u := c.activeRPC()
	return u
}

func (c *Client) probeEndpointStatus(ctx context.Context, ep rpcEntry) (string, int64, error) {
	if c.probeStatusFn != nil {
		return c.probeStatusFn(ctx, ep)
	}
	return c.httpProbeStatus(ctx, ep.url)
}

// httpProbeStatus checks endpoint health via GET <rpcURL>/status (avoiding POST / JSON-RPC
// status calls that return -32602 on some Gno RPC endpoints) and extracts network + latest height.
func (c *Client) httpProbeStatus(ctx context.Context, rpcURL string) (string, int64, error) {
	statusURL := strings.TrimRight(strings.TrimSpace(rpcURL), "/") + "/status"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
	if err != nil {
		return "", 0, fmt.Errorf("build status request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "imposter-inn/1.0")
	hc := c.probeHTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("GET /status failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", 0, fmt.Errorf("read /status body: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("GET /status returned HTTP %d", resp.StatusCode)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "", 0, errors.New("GET /status returned empty body")
	}
	var env struct {
		Error  json.RawMessage `json:"error"`
		Result struct {
			NodeInfo struct {
				Network string `json:"network"`
			} `json:"node_info"`
			SyncInfo struct {
				LatestBlockHeight json.RawMessage `json:"latest_block_height"`
			} `json:"sync_info"`
		} `json:"result"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return "", 0, fmt.Errorf("decode /status json: %w", err)
	}
	errTrim := bytes.TrimSpace(env.Error)
	if len(errTrim) > 0 && !bytes.Equal(errTrim, []byte("null")) {
		return "", 0, fmt.Errorf("GET /status returned rpc error: %s", string(errTrim))
	}
	network := strings.TrimSpace(env.Result.NodeInfo.Network)
	if network == "" {
		return "", 0, errors.New("GET /status missing result.node_info.network")
	}
	var height int64
	if hRaw := strings.Trim(strings.TrimSpace(string(env.Result.SyncInfo.LatestBlockHeight)), `"`); hRaw != "" {
		if parsed, perr := strconv.ParseInt(hRaw, 10, 64); perr == nil {
			height = parsed
		}
	}
	return network, height, nil
}

// tryFailoverRPC switches the active RPC endpoint to the next healthy endpoint matching
// cfg.GnoChainID when failedIdx experiences a timeout or transport error.
// Thread-safe across concurrent dealer/seat goroutines.
func (c *Client) tryFailoverRPC(ctx context.Context, failedIdx int, kind string) bool {
	c.rpcMu.RLock()
	n := len(c.endpoints)
	c.rpcMu.RUnlock()
	if n <= 1 || failedIdx < 0 || ctx.Err() != nil {
		return false
	}

	c.failoverMu.Lock()
	defer c.failoverMu.Unlock()

	c.rpcMu.RLock()
	curIdx := c.activeIdx
	fromURL := ""
	if failedIdx < len(c.endpoints) {
		fromURL = c.endpoints[failedIdx].url
	}
	c.rpcMu.RUnlock()

	// Another concurrent goroutine already failed over away from failedIdx.
	if curIdx != failedIdx {
		return true
	}

	probeTimeout := c.policy.failoverProbeTimeout
	if probeTimeout <= 0 {
		probeTimeout = 10 * time.Second
	}

	for offset := 1; offset < n; offset++ {
		if ctx.Err() != nil {
			return false
		}
		candIdx := (failedIdx + offset) % n
		c.rpcMu.RLock()
		cand := c.endpoints[candIdx]
		c.rpcMu.RUnlock()

		pCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		netName, height, err := c.probeEndpointStatus(pCtx, cand)
		cancel()
		if err != nil {
			c.logger.Warn("backup gno RPC probe failed during failover",
				"rpc_url", cand.url,
				"kind", kind,
				"err", err,
			)
			continue
		}
		if netName != c.cfg.GnoChainID {
			c.logger.Warn("backup gno RPC chain ID mismatch during failover",
				"rpc_url", cand.url,
				"expected_chain_id", c.cfg.GnoChainID,
				"actual_chain_id", netName,
			)
			continue
		}

		c.rpcMu.Lock()
		c.activeIdx = candIdx
		c.rpcMu.Unlock()

		c.logger.Warn("switched active gno RPC endpoint",
			"chain_id", c.cfg.GnoChainID,
			"kind", kind,
			"from_url", fromURL,
			"to_url", cand.url,
			"height", height,
		)
		msg := fmt.Sprintf("Primary %s RPC is slow, retrying %s via backup RPC...", c.cfg.GnoChainID, kind)
		if failedIdx > 0 {
			msg = fmt.Sprintf("Current %s RPC is slow, retrying %s via alternate RPC...", c.cfg.GnoChainID, kind)
		}
		EmitStatus(ctx, StatusEvent{
			Kind:    kind,
			State:   StatusRetrying,
			Message: msg,
		})
		return true
	}
	return false
}

func newSignerQueue(role, mnemonic, chainID string) (*signerQueue, error) {
	signer, err := gnoclient.SignerFromBip39(mnemonic, chainID, "", 0, 0)
	if err != nil {
		return nil, fmt.Errorf("derive signer for %s: %w", role, err)
	}
	info, err := signer.Info()
	if err != nil {
		return nil, fmt.Errorf("signer info for %s: %w", role, err)
	}
	return &signerQueue{
		role:   role,
		addr:   info.GetAddress(),
		signer: signer,
	}, nil
}

func (c *Client) backoffForRetry(retryIdx int) time.Duration {
	if len(c.policy.backoffSchedule) == 0 {
		return time.Second
	}
	idx := retryIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(c.policy.backoffSchedule) {
		idx = len(c.policy.backoffSchedule) - 1
	}
	base := c.policy.backoffSchedule[idx]
	if c.policy.maxJitter <= 0 {
		return base
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(c.policy.maxJitter)))
	if err != nil {
		return base
	}
	return base + time.Duration(n.Int64())
}

func (c *Client) abciQueryOnce(ctx context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
	rpc, _, _ := c.activeRPC()
	if rpc == nil {
		return nil, errors.New("no active gno rpc client")
	}
	qCtx, cancel := context.WithTimeout(ctx, c.policy.readAttemptTimeout)
	defer cancel()
	res, err := rpc.ABCIQuery(qCtx, path, data)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("empty ABCI query response for %s", path)
	}
	if res.Response.Error != nil {
		return res, fmt.Errorf("abci query %s error: %w (log: %s)", path, res.Response.Error, res.Response.Log)
	}
	return res, nil
}

func isDeterministicABCIError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "table not found") ||
		strings.Contains(s, "invalid table id") ||
		strings.Contains(s, "unknown address") ||
		strings.Contains(s, "package not found")
}

func (c *Client) abciQueryWithRetry(ctx context.Context, kind, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
	maxAttempts := c.policy.maxReadAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var lastErr error
	retried := false

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if attempt > 1 {
			retried = true
			EmitStatus(ctx, StatusEvent{
				Kind:        kind,
				State:       StatusRetrying,
				Attempt:     attempt,
				MaxAttempts: maxAttempts,
				Message:     fmt.Sprintf("Chain is slow, retrying %s (attempt %d/%d)...", kind, attempt, maxAttempts),
			})
		}

		_, usedIdx, _ := c.activeRPC()
		res, err := c.abciQueryOnce(ctx, path, data)
		if err == nil {
			if retried {
				EmitStatus(ctx, StatusEvent{
					Kind:    kind,
					State:   StatusConfirmed,
					Message: fmt.Sprintf("%s synced from %s.", kind, c.cfg.GnoChainID),
				})
			}
			return res, nil
		}
		lastErr = err

		if isDeterministicABCIError(err) || ctx.Err() != nil {
			return nil, err
		}

		c.logger.Warn("chain read query failed",
			"kind", kind,
			"path", path,
			"attempt", attempt,
			"max_attempts", maxAttempts,
			"err", err,
		)
		if attempt < maxAttempts {
			if c.tryFailoverRPC(ctx, usedIdx, kind) {
				retried = true
				continue
			}
			if serr := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); serr != nil {
				return nil, serr
			}
		}
	}
	return nil, lastErr
}

func (c *Client) queryAccountOnce(ctx context.Context, addr crypto.Address) (*std.BaseAccount, error) {
	bech32 := crypto.AddressToBech32(addr)
	res, err := c.abciQueryOnce(ctx, "auth/accounts/"+bech32, []byte{})
	if err != nil {
		return nil, err
	}
	if len(res.Response.Data) == 0 || string(res.Response.Data) == "null" {
		return nil, std.ErrUnknownAddress("unknown address: " + bech32)
	}
	var qret gnoland.GnoAccount
	if err := amino.UnmarshalJSON(res.Response.Data, &qret); err != nil {
		return nil, fmt.Errorf("unmarshal account %s: %w", bech32, err)
	}
	return &qret.BaseAccount, nil
}

func (c *Client) queryAccountWithRetry(ctx context.Context, role string, addr crypto.Address) (*std.BaseAccount, error) {
	bech32 := crypto.AddressToBech32(addr)
	res, err := c.abciQueryWithRetry(ctx, "AccountSync", "auth/accounts/"+bech32, []byte{})
	if err != nil {
		return nil, fmt.Errorf("query account %s: %w", role, err)
	}
	if len(res.Response.Data) == 0 || string(res.Response.Data) == "null" {
		return nil, std.ErrUnknownAddress("unknown address: " + bech32)
	}
	var qret gnoland.GnoAccount
	if err := amino.UnmarshalJSON(res.Response.Data, &qret); err != nil {
		return nil, fmt.Errorf("unmarshal account %s: %w", role, err)
	}
	return &qret.BaseAccount, nil
}

func (c *Client) queryBalanceWithRetry(ctx context.Context, role string, addr crypto.Address) (std.Coins, error) {
	bech32 := crypto.AddressToBech32(addr)
	res, err := c.abciQueryWithRetry(ctx, "BalanceCheck", "bank/balances/"+bech32, []byte{})
	if err != nil {
		return nil, fmt.Errorf("query balance %s: %w", role, err)
	}
	var coins std.Coins
	if err := amino.UnmarshalJSON(res.Response.Data, &coins); err != nil {
		return nil, fmt.Errorf("unmarshal balance %s: %w", role, err)
	}
	return coins, nil
}

func (c *Client) refreshGasPrice(ctx context.Context) {
	res, err := c.abciQueryWithRetry(ctx, "GasPrice", "auth/gasprice", nil)
	if err != nil || res == nil || len(res.Response.Data) == 0 {
		return
	}
	var gp struct {
		Gas   string `json:"gas"`
		Price string `json:"price"`
	}
	if err := json.Unmarshal(res.Response.Data, &gp); err != nil {
		return
	}
	g, err1 := strconv.ParseInt(strings.TrimSpace(gp.Gas), 10, 64)
	coin, err2 := std.ParseCoin(strings.TrimSpace(gp.Price))
	if err1 == nil && err2 == nil && g > 0 && coin.Amount > 0 && coin.Denom == "ugnot" {
		c.gasPriceN = coin.Amount
		c.gasPriceD = g
	}
}

func (c *Client) checkStartupBalances(ctx context.Context) error {
	all := make([]*signerQueue, 0, 9)
	all = append(all, c.dealer)
	for i := 1; i <= 8; i++ {
		all = append(all, c.agents[fmt.Sprintf("agent%d", i)])
	}

	// Cap startup balance query concurrency to 3 so community RPCs do not hit HTTP 429 bursts on boot.
	const maxStartupBalanceConcurrency = 3
	sem := make(chan struct{}, maxStartupBalanceConcurrency)

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, q := range all {
		q := q
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errMu.Lock()
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				errMu.Unlock()
				return
			}
			coins, err := c.queryBalanceWithRetry(ctx, q.role, q.addr)
			if err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("query balance for %s (%s): %w", q.role, q.addr.String(), err)
				}
				errMu.Unlock()
				return
			}
			bal := coins.AmountOf("ugnot")
			if q.role == "dealer" && bal < c.cfg.GnoMinBalanceUgnot {
				errMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("dealer balance too low to run matches: %d ugnot (min %d ugnot)", bal, c.cfg.GnoMinBalanceUgnot)
				}
				errMu.Unlock()
				return
			}
			if bal < c.cfg.GnoMinBalanceUgnot {
				c.logger.Warn("agent key balance below threshold", "role", q.role, "addr", q.addr.String(), "ugnot", bal, "min_ugnot", c.cfg.GnoMinBalanceUgnot)
			}
		}()
	}
	wg.Wait()
	return firstErr
}

func (c *Client) AddressForRole(role string) (string, error) {
	q, err := c.queueFor(role)
	if err != nil {
		return "", err
	}
	return q.addr.String(), nil
}

func (c *Client) RealmPath() string {
	return c.cfg.GnoRealmPath
}

func (c *Client) ChainID() string {
	return c.cfg.GnoChainID
}

func (c *Client) TableURL(tableID int) string {
	base := strings.TrimRight(c.cfg.GnoGnowebURL, "/")
	rel := strings.TrimPrefix(c.cfg.GnoRealmPath, "gno.land")
	return fmt.Sprintf("%s%s:table/%d", base, rel, tableID)
}

func (c *Client) RealmURL() string {
	base := strings.TrimRight(c.cfg.GnoGnowebURL, "/")
	rel := strings.TrimPrefix(c.cfg.GnoRealmPath, "gno.land")
	return fmt.Sprintf("%s%s", base, rel)
}

func (c *Client) TxExplorerURL(txHash string) string {
	base := strings.TrimRight(c.cfg.GnoExplorerURL, "/")
	if txHash == "" {
		return fmt.Sprintf("%s/?chainId=%s", base, url.QueryEscape(c.cfg.GnoChainID))
	}
	return fmt.Sprintf("%s/transactions/details?txhash=%s&chainId=%s", base, url.QueryEscape(txHash), url.QueryEscape(c.cfg.GnoChainID))
}

func (c *Client) queueFor(role string) (*signerQueue, error) {
	if role == "dealer" {
		return c.dealer, nil
	}
	q, ok := c.agents[role]
	if !ok {
		return nil, fmt.Errorf("unknown signer role %q", role)
	}
	return q, nil
}

func (c *Client) feeForGas(gasWanted int64) string {
	// ceil(gasWanted * gasPriceN / gasPriceD) + 1 ugnot safety margin
	fee := (gasWanted*c.gasPriceN + c.gasPriceD - 1) / c.gasPriceD
	fee += 1
	if fee < 1000 {
		fee = 1000
	}
	return fmt.Sprintf("%dugnot", fee)
}

func (c *Client) syncAccountLocked(ctx context.Context, q *signerQueue) error {
	acct, err := c.queryAccountWithRetry(ctx, q.role, q.addr)
	if err != nil {
		return err
	}
	q.acctNum = acct.GetAccountNumber()
	q.seqNum = acct.GetSequence()
	q.synced = true
	return nil
}

type txCheckOutcome int

const (
	txOutcomeNotLanded txCheckOutcome = iota
	txOutcomeConfirmed
	txOutcomeDeliverOOG
	txOutcomeDeliverErr
)

func isSequenceError(msg string) bool {
	s := strings.ToLower(msg)
	return strings.Contains(s, "invalid sequence") ||
		strings.Contains(s, "signature verification failed") ||
		strings.Contains(s, "account sequence")
}

func isOutOfGasError(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "out of gas")
}

func isInsufficientFundsError(msg string) bool {
	s := strings.ToLower(msg)
	return strings.Contains(s, "insufficient coins") ||
		strings.Contains(s, "insufficient funds") ||
		strings.Contains(s, "lockstoragedeposit")
}

// CheckMatchFunding verifies dealer and seats agent1..agent4 hold enough ugnot to cover
// on-chain fees and storage deposits before starting a new match.
func (c *Client) CheckMatchFunding(ctx context.Context) error {
	const (
		minDealerMatchUgnot      = 4_800_000 // CreateTable (~1.45 GNOT) + Reveal (~2.5-3.2 GNOT) + gas
		minDealerFirstMatchUgnot = 9_200_000 // First settled match also initializes AVL stats nodes (~7.5 GNOT Reveal)
		minSeatMatchUgnot        = 1_650_000 // 17 seat txs fees & storage deposit (~1.45-1.56 GNOT measured)
	)
	dealerMin := int64(minDealerMatchUgnot)
	if nextID, err := c.NextTableID(ctx); err == nil && nextID <= 2 {
		// On a fresh realm (tables 1..2), first Reveal allocates initial AgentStats & PersonalityStats AVL nodes.
		dealerMin = minDealerFirstMatchUgnot
	}
	check := func(q *signerQueue, minUgnot int64) error {
		coins, err := c.queryBalanceWithRetry(ctx, "BalanceCheck", q.addr)
		if err != nil {
			// Do not block dealing on transient balance-query hiccup; CreateTable will handle RPC failover.
			c.logger.Warn("pre-flight balance check skipped due to query error", "role", q.role, "err", err)
			return nil
		}
		bal := coins.AmountOf("ugnot")
		if bal < minUgnot {
			return fmt.Errorf("insufficient coins for %s (%s): have %d ugnot, need at least %d ugnot", q.role, q.addr.String(), bal, minUgnot)
		}
		return nil
	}
	if err := check(c.dealer, dealerMin); err != nil {
		return err
	}
	for i := 1; i <= 4; i++ {
		if q, ok := c.agents[fmt.Sprintf("agent%d", i)]; ok && q != nil {
			if err := check(q, minSeatMatchUgnot); err != nil {
				return err
			}
		}
	}
	return nil
}

func isAlreadyInCacheError(msg string) bool {
	s := strings.ToLower(msg)
	return strings.Contains(s, "tx already exists in cache") || strings.Contains(s, "already in mempool")
}

func isTxIndexDisabled(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "indexing is disabled") || strings.Contains(s, "tx index")
}

func formatDeliverError(txRes *ctypes.ResultTx) string {
	if txRes == nil {
		return "deliver transaction failed"
	}
	if txRes.TxResult.Error != nil && strings.TrimSpace(txRes.TxResult.Log) != "" {
		return fmt.Sprintf("%v (log: %s)", txRes.TxResult.Error, txRes.TxResult.Log)
	}
	if txRes.TxResult.Error != nil {
		return txRes.TxResult.Error.Error()
	}
	if strings.TrimSpace(txRes.TxResult.Log) != "" {
		return txRes.TxResult.Log
	}
	return "deliver transaction failed"
}

func (c *Client) queryTxOnce(ctx context.Context, txHash []byte) (*ctypes.ResultTx, error) {
	rpc, _, _ := c.activeRPC()
	if rpc == nil {
		return nil, errors.New("no active gno rpc client")
	}
	qCtx, cancel := context.WithTimeout(ctx, c.policy.readAttemptTimeout)
	defer cancel()
	return rpc.Tx(qCtx, txHash)
}

func (c *Client) inspectLandedBySeqAndStateLocked(
	ctx context.Context,
	q *signerQueue,
	funcName string,
	txHash []byte,
	hashB64 string,
	sentSeq uint64,
	verifyLanded stateVerifier,
) (txCheckOutcome, TxResult, error) {
	// 1. Re-check exact tx hash once in case tx index lagged briefly behind state commit.
	if res, err := c.queryTxOnce(ctx, txHash); err == nil && res != nil && res.Height > 0 {
		q.seqNum = sentSeq + 1
		q.synced = true
		if res.TxResult.IsErr() {
			errStr := formatDeliverError(res)
			if isOutOfGasError(errStr) {
				return txOutcomeDeliverOOG, TxResult{}, fmt.Errorf("%s.%s deliver out of gas: %s", q.role, funcName, errStr)
			}
			return txOutcomeDeliverErr, TxResult{}, fmt.Errorf("%s.%s deliver failed: %s", q.role, funcName, errStr)
		}
		return txOutcomeConfirmed, TxResult{
			Hash:    hashB64,
			Height:  res.Height,
			Data:    string(res.TxResult.Data),
			GasUsed: res.TxResult.GasUsed,
		}, nil
	}

	// 2. Fall back to on-chain realm state verification (handles nodes with tx_index disabled).
	if verifyLanded != nil {
		landed, verr := verifyLanded(ctx)
		if verr == nil && landed {
			return txOutcomeConfirmed, TxResult{Hash: hashB64}, nil
		}
		if verr == nil && !landed {
			// Sequence advanced on-chain while the expected realm transition did NOT occur,
			// which means DeliverTx reverted (e.g., out of gas).
			return txOutcomeDeliverOOG, TxResult{}, fmt.Errorf("%s.%s sequence advanced without state change", q.role, funcName)
		}
	}
	return txOutcomeNotLanded, TxResult{}, nil
}

// checkBeforeResend checks whether a previously signed tx at sentSeq already landed on-chain
// via /tx lookup, account sequence check, and realm state verification.
func (c *Client) checkBeforeResendLocked(
	ctx context.Context,
	q *signerQueue,
	funcName string,
	txHash []byte,
	hashB64 string,
	sentSeq uint64,
	verifyLanded stateVerifier,
) (txCheckOutcome, TxResult, error) {
	polls := c.policy.checkBeforeResendPolls
	if polls < 1 {
		polls = 1
	}

	for i := 0; i < polls; i++ {
		if ctx.Err() != nil {
			return txOutcomeNotLanded, TxResult{}, ctx.Err()
		}
		res, txErr := c.queryTxOnce(ctx, txHash)
		if txErr == nil && res != nil && res.Height > 0 {
			q.seqNum = sentSeq + 1
			q.synced = true
			if res.TxResult.IsErr() {
				errStr := formatDeliverError(res)
				if isOutOfGasError(errStr) {
					return txOutcomeDeliverOOG, TxResult{}, fmt.Errorf("%s.%s deliver out of gas: %s", q.role, funcName, errStr)
				}
				return txOutcomeDeliverErr, TxResult{}, fmt.Errorf("%s.%s deliver failed: %s", q.role, funcName, errStr)
			}
			c.logger.Info("recovered confirmed tx after timeout via tx lookup",
				"role", q.role,
				"func", funcName,
				"hash", hashB64,
				"height", res.Height,
			)
			return txOutcomeConfirmed, TxResult{
				Hash:    hashB64,
				Height:  res.Height,
				Data:    string(res.TxResult.Data),
				GasUsed: res.TxResult.GasUsed,
			}, nil
		}

		// Also inspect on-chain sequence (if advanced past sentSeq, our tx definitely executed in a block).
		if acct, aerr := c.queryAccountOnce(ctx, q.addr); aerr == nil && acct != nil {
			q.acctNum = acct.GetAccountNumber()
			if acct.GetSequence() > sentSeq {
				q.seqNum = acct.GetSequence()
				q.synced = true
				outcome, txRes, ierr := c.inspectLandedBySeqAndStateLocked(ctx, q, funcName, txHash, hashB64, sentSeq, verifyLanded)
				if outcome != txOutcomeNotLanded {
					if outcome == txOutcomeConfirmed {
						c.logger.Info("recovered confirmed tx after timeout via sequence and realm state",
							"role", q.role,
							"func", funcName,
							"hash", hashB64,
							"new_seq", q.seqNum,
						)
					}
					return outcome, txRes, ierr
				}
			}
		}

		if i+1 < polls {
			if serr := SleepWithContext(ctx, c.policy.confirmPollInterval); serr != nil {
				return txOutcomeNotLanded, TxResult{}, serr
			}
		}
	}
	return txOutcomeNotLanded, TxResult{}, nil
}

// waitForTxConfirmationLocked polls for a mempool-accepted tx until confirmed, delivered with error,
// or confirmTimeout expires.
func (c *Client) waitForTxConfirmationLocked(
	ctx context.Context,
	q *signerQueue,
	funcName string,
	txHash []byte,
	hashB64 string,
	sentSeq uint64,
	attempt int,
	maxAttempts int,
	notifiedStatus *bool,
	verifyLanded stateVerifier,
) (txCheckOutcome, TxResult, error) {
	pollStart := time.Now()
	confirmDeadline := pollStart.Add(c.policy.confirmTimeout)

	if c.policy.confirmInitialDelay > 0 {
		if err := SleepWithContext(ctx, c.policy.confirmInitialDelay); err != nil {
			return txOutcomeNotLanded, TxResult{}, err
		}
	}

	emittedWaiting := false
	pollCount := 0
	txIndexOff := false

	for {
		if ctx.Err() != nil {
			return txOutcomeNotLanded, TxResult{}, ctx.Err()
		}
		pollCount++

		if !emittedWaiting && time.Since(pollStart) >= c.policy.confirmStatusDelay {
			emittedWaiting = true
			*notifiedStatus = true
			EmitStatus(ctx, StatusEvent{
				Kind:        funcName,
				State:       StatusChecking,
				Attempt:     attempt,
				MaxAttempts: maxAttempts,
				TxHash:      hashB64,
				Message:     fmt.Sprintf("Waiting for %s confirmation on %s...", funcName, c.cfg.GnoChainID),
			})
		}

		if !txIndexOff {
			res, txErr := c.queryTxOnce(ctx, txHash)
			if txErr == nil && res != nil && res.Height > 0 {
				q.seqNum = sentSeq + 1
				q.synced = true
				if res.TxResult.IsErr() {
					errStr := formatDeliverError(res)
					if isOutOfGasError(errStr) {
						return txOutcomeDeliverOOG, TxResult{}, fmt.Errorf("%s.%s deliver out of gas: %s", q.role, funcName, errStr)
					}
					return txOutcomeDeliverErr, TxResult{}, fmt.Errorf("%s.%s deliver failed: %s", q.role, funcName, errStr)
				}
				return txOutcomeConfirmed, TxResult{
					Hash:    hashB64,
					Height:  res.Height,
					Data:    string(res.TxResult.Data),
					GasUsed: res.TxResult.GasUsed,
				}, nil
			}
			if isTxIndexDisabled(txErr) {
				txIndexOff = true
			}
		}

		// Periodically (or immediately when tx_index is disabled) cross-check account sequence + realm state.
		if txIndexOff || (pollCount >= 3 && pollCount%3 == 0) {
			if acct, aerr := c.queryAccountOnce(ctx, q.addr); aerr == nil && acct != nil && acct.GetSequence() > sentSeq {
				q.acctNum = acct.GetAccountNumber()
				q.seqNum = acct.GetSequence()
				q.synced = true
				outcome, txRes, ierr := c.inspectLandedBySeqAndStateLocked(ctx, q, funcName, txHash, hashB64, sentSeq, verifyLanded)
				if outcome != txOutcomeNotLanded {
					return outcome, txRes, ierr
				}
			}
		}

		if time.Now().After(confirmDeadline) {
			return txOutcomeNotLanded, TxResult{}, fmt.Errorf("timed out waiting for %s confirmation after %s", funcName, c.policy.confirmTimeout)
		}

		if err := SleepWithContext(ctx, c.policy.confirmPollInterval); err != nil {
			return txOutcomeNotLanded, TxResult{}, err
		}
	}
}

func (c *Client) signCallTx(q *signerQueue, msg vm.MsgCall, gasWanted int64) ([]byte, []byte, string, error) {
	txCfg := gnoclient.BaseTxCfg{
		GasWanted:      gasWanted,
		GasFee:         c.feeForGas(gasWanted),
		AccountNumber:  q.acctNum,
		SequenceNumber: q.seqNum,
	}
	unsignedTx, err := gnoclient.NewCallTx(txCfg, msg)
	if err != nil {
		return nil, nil, "", fmt.Errorf("build call tx: %w", err)
	}
	signedTx, err := q.signer.Sign(gnoclient.SignCfg{
		UnsignedTX:     *unsignedTx,
		AccountNumber:  q.acctNum,
		SequenceNumber: q.seqNum,
	})
	if err != nil {
		return nil, nil, "", fmt.Errorf("sign tx: %w", err)
	}
	bz, err := amino.Marshal(signedTx)
	if err != nil {
		return nil, nil, "", fmt.Errorf("marshal tx: %w", err)
	}
	txHash := bfttypes.Tx(bz).Hash()
	hashB64 := base64.StdEncoding.EncodeToString(txHash)
	return bz, txHash, hashB64, nil
}

// execCallLocked must be called while q.mu is held.
// It uses BroadcastTxSync + confirmation polling, with exponential backoff retries
// and strict check-before-resend idempotency so timed-out transactions that already
// landed on-chain are recovered cleanly without sending duplicates.
func (c *Client) execCallLocked(
	ctx context.Context,
	q *signerQueue,
	funcName string,
	args []string,
	gasWanted int64,
	maxDepositUgnot int64,
	verifyLanded stateVerifier,
) (TxResult, error) {
	if err := ctx.Err(); err != nil {
		return TxResult{}, err
	}

	maxAttempts := c.policy.maxWriteAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	notifiedStatus := false
	if funcName == "CreateTable" || funcName == "Reveal" {
		notifiedStatus = true
		msgText := fmt.Sprintf("Opening table on %s...", c.cfg.GnoChainID)
		if funcName == "Reveal" {
			msgText = fmt.Sprintf("Settling reveal on %s...", c.cfg.GnoChainID)
		}
		EmitStatus(ctx, StatusEvent{
			Kind:        funcName,
			State:       StatusSubmitting,
			Attempt:     1,
			MaxAttempts: maxAttempts,
			Message:     msgText,
		})
	}

	if !q.synced {
		if err := c.syncAccountLocked(ctx, q); err != nil {
			if notifiedStatus {
				EmitStatus(ctx, StatusEvent{
					Kind:    funcName,
					State:   StatusFailed,
					Message: fmt.Sprintf("Could not reach %s for %s.", c.cfg.GnoChainID, funcName),
				})
			}
			return TxResult{}, err
		}
	}

	var maxDep std.Coins
	if maxDepositUgnot > 0 {
		maxDep = std.Coins{std.NewCoin("ugnot", maxDepositUgnot)}
	}
	msg := vm.MsgCall{
		Caller:     q.addr,
		MaxDeposit: maxDep,
		PkgPath:    c.cfg.GnoRealmPath,
		Func:       funcName,
		Args:       args,
	}

	curGas := gasWanted
	var (
		lastErr        error
		hasSentTx      bool
		lastSentHash   []byte
		lastSentHash64 string
		lastSentSeq    uint64
	)

	bumpGas := func() {
		nextGas := curGas * 2
		if nextGas > 300000000 {
			nextGas = 300000000
		}
		c.logger.Warn("tx out of gas; retrying with higher gas",
			"role", q.role,
			"func", funcName,
			"prev_gas", curGas,
			"next_gas", nextGas,
		)
		curGas = nextGas
	}

	confirmSuccess := func(res TxResult) (TxResult, error) {
		if notifiedStatus {
			EmitStatus(ctx, StatusEvent{
				Kind:    funcName,
				State:   StatusConfirmed,
				TxHash:  res.Hash,
				Message: fmt.Sprintf("%s confirmed on %s.", funcName, c.cfg.GnoChainID),
			})
		}
		return res, nil
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return TxResult{}, err
		}

		// Before any retry attempt, refresh account sequence from chain AND double-check
		// whether a previously broadcast tx landed during our backoff sleep!
		if attempt > 1 {
			if serr := c.syncAccountLocked(ctx, q); serr != nil {
				lastErr = fmt.Errorf("%s.%s sequence refresh failed: %w", q.role, funcName, serr)
				c.logger.Warn("sequence refresh before retry failed",
					"role", q.role,
					"func", funcName,
					"attempt", attempt,
					"err", serr,
				)
				if attempt < maxAttempts {
					if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
						return TxResult{}, err
					}
					continue
				}
				break
			}
			if hasSentTx && q.seqNum > lastSentSeq {
				outcome, recovered, rerr := c.inspectLandedBySeqAndStateLocked(ctx, q, funcName, lastSentHash, lastSentHash64, lastSentSeq, verifyLanded)
				if outcome == txOutcomeConfirmed {
					return confirmSuccess(recovered)
				}
				if outcome == txOutcomeDeliverOOG {
					hasSentTx = false
					bumpGas()
				} else if outcome == txOutcomeDeliverErr {
					return TxResult{}, rerr
				}
			}
		}

		bz, txHash, hashB64, err := c.signCallTx(q, msg, curGas)
		if err != nil {
			return TxResult{}, fmt.Errorf("%s.%s: %w", q.role, funcName, err)
		}
		sentSeq := q.seqNum

		rpc, usedIdx, _ := c.activeRPC()
		if rpc == nil {
			return TxResult{}, fmt.Errorf("%s.%s: no active gno rpc client", q.role, funcName)
		}
		bCtx, bCancel := context.WithTimeout(ctx, c.policy.broadcastAttemptTimeout)
		syncRes, bErr := rpc.BroadcastTxSync(bCtx, bfttypes.Tx(bz))
		bCancel()

		if bErr == nil && syncRes != nil && syncRes.Error == nil {
			hasSentTx = true
			lastSentHash = txHash
			lastSentHash64 = hashB64
			lastSentSeq = sentSeq

			outcome, res, cerr := c.waitForTxConfirmationLocked(
				ctx, q, funcName, txHash, hashB64, sentSeq, attempt, maxAttempts, &notifiedStatus, verifyLanded,
			)
			switch outcome {
			case txOutcomeConfirmed:
				return confirmSuccess(res)
			case txOutcomeDeliverOOG:
				lastErr = cerr
				hasSentTx = false
				if attempt < maxAttempts {
					bumpGas()
					notifiedStatus = true
					EmitStatus(ctx, StatusEvent{
						Kind:        funcName,
						State:       StatusRetrying,
						Attempt:     attempt + 1,
						MaxAttempts: maxAttempts,
						Message:     fmt.Sprintf("Adjusting gas and retrying %s (attempt %d/%d)...", funcName, attempt+1, maxAttempts),
					})
					if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
						return TxResult{}, err
					}
					continue
				}
			case txOutcomeDeliverErr:
				q.synced = false
				if notifiedStatus {
					failMsg := fmt.Sprintf("%s failed on %s.", funcName, c.cfg.GnoChainID)
					if cerr != nil && isInsufficientFundsError(cerr.Error()) {
						failMsg = fmt.Sprintf("House wallet on %s needs more GNOT to cover the table deposit.", c.cfg.GnoChainID)
					}
					EmitStatus(ctx, StatusEvent{
						Kind:    funcName,
						State:   StatusFailed,
						Message: failMsg,
					})
				}
				return TxResult{}, cerr
			case txOutcomeNotLanded:
				lastErr = cerr
				c.logger.Warn("tx confirmation timed out; checking on-chain status before retry",
					"role", q.role,
					"func", funcName,
					"hash", hashB64,
					"attempt", attempt,
					"max_attempts", maxAttempts,
					"err", cerr,
				)
				notifiedStatus = true
				switched := c.tryFailoverRPC(ctx, usedIdx, funcName)
				EmitStatus(ctx, StatusEvent{
					Kind:        funcName,
					State:       StatusChecking,
					Attempt:     attempt,
					MaxAttempts: maxAttempts,
					TxHash:      hashB64,
					Message:     fmt.Sprintf("Checking if %s landed on %s...", funcName, c.cfg.GnoChainID),
				})
				chkOutcome, chkRes, chkErr := c.checkBeforeResendLocked(ctx, q, funcName, txHash, hashB64, sentSeq, verifyLanded)
				if chkOutcome == txOutcomeConfirmed {
					return confirmSuccess(chkRes)
				}
				if chkOutcome == txOutcomeDeliverOOG {
					lastErr = chkErr
					hasSentTx = false
					bumpGas()
				} else if chkOutcome == txOutcomeDeliverErr {
					q.synced = false
					return TxResult{}, chkErr
				}
				if attempt < maxAttempts {
					EmitStatus(ctx, StatusEvent{
						Kind:        funcName,
						State:       StatusRetrying,
						Attempt:     attempt + 1,
						MaxAttempts: maxAttempts,
						Message:     fmt.Sprintf("Chain is slow, retrying %s (attempt %d/%d)...", funcName, attempt+1, maxAttempts),
					})
					if !switched {
						if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
							return TxResult{}, err
						}
					}
					continue
				}
			}
			break
		}

		// Handle CheckTx rejection returned cleanly by RPC.
		if bErr == nil && syncRes != nil && syncRes.Error != nil {
			checkMsg := fmt.Sprintf("%v (log: %s)", syncRes.Error, syncRes.Log)
			if isAlreadyInCacheError(checkMsg) {
				hasSentTx = true
				lastSentHash = txHash
				lastSentHash64 = hashB64
				lastSentSeq = sentSeq
				c.logger.Info("tx already in mempool cache; polling confirmation",
					"role", q.role,
					"func", funcName,
					"hash", hashB64,
				)
				outcome, res, cerr := c.waitForTxConfirmationLocked(
					ctx, q, funcName, txHash, hashB64, sentSeq, attempt, maxAttempts, &notifiedStatus, verifyLanded,
				)
				if outcome == txOutcomeConfirmed {
					return confirmSuccess(res)
				}
				if outcome == txOutcomeDeliverErr {
					q.synced = false
					return TxResult{}, cerr
				}
				lastErr = cerr
				if outcome == txOutcomeDeliverOOG {
					hasSentTx = false
					bumpGas()
				}
				if attempt < maxAttempts {
					notifiedStatus = true
					EmitStatus(ctx, StatusEvent{
						Kind:        funcName,
						State:       StatusRetrying,
						Attempt:     attempt + 1,
						MaxAttempts: maxAttempts,
						Message:     fmt.Sprintf("Chain is slow, retrying %s (attempt %d/%d)...", funcName, attempt+1, maxAttempts),
					})
					if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
						return TxResult{}, err
					}
					continue
				}
				break
			}

			// If we already broadcast a previous attempt, check if it actually landed before failing!
			if hasSentTx {
				chkOutcome, chkRes, _ := c.checkBeforeResendLocked(ctx, q, funcName, lastSentHash, lastSentHash64, lastSentSeq, verifyLanded)
				if chkOutcome == txOutcomeConfirmed {
					return confirmSuccess(chkRes)
				}
			}

			if isInsufficientFundsError(checkMsg) {
				if notifiedStatus {
					EmitStatus(ctx, StatusEvent{
						Kind:    funcName,
						State:   StatusFailed,
						Message: fmt.Sprintf("House wallet on %s needs more GNOT to cover the table deposit.", c.cfg.GnoChainID),
					})
				}
				return TxResult{}, fmt.Errorf("%s.%s check_tx failed: %s", q.role, funcName, checkMsg)
			}

			if isSequenceError(checkMsg) && attempt < maxAttempts {
				lastErr = fmt.Errorf("%s.%s check_tx sequence error: %s", q.role, funcName, checkMsg)
				c.logger.Warn("check_tx sequence mismatch; refreshing sequence and retrying",
					"role", q.role,
					"func", funcName,
					"attempt", attempt,
					"err", checkMsg,
				)
				q.synced = false
				notifiedStatus = true
				EmitStatus(ctx, StatusEvent{
					Kind:        funcName,
					State:       StatusRetrying,
					Attempt:     attempt + 1,
					MaxAttempts: maxAttempts,
					Message:     fmt.Sprintf("Syncing chain state and retrying %s (attempt %d/%d)...", funcName, attempt+1, maxAttempts),
				})
				if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
					return TxResult{}, err
				}
				continue
			}

			if isOutOfGasError(checkMsg) && attempt < maxAttempts {
				lastErr = fmt.Errorf("%s.%s check_tx out of gas: %s", q.role, funcName, checkMsg)
				bumpGas()
				q.synced = false
				notifiedStatus = true
				EmitStatus(ctx, StatusEvent{
					Kind:        funcName,
					State:       StatusRetrying,
					Attempt:     attempt + 1,
					MaxAttempts: maxAttempts,
					Message:     fmt.Sprintf("Adjusting gas and retrying %s (attempt %d/%d)...", funcName, attempt+1, maxAttempts),
				})
				if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
					return TxResult{}, err
				}
				continue
			}

			return TxResult{}, fmt.Errorf("%s.%s check_tx failed: %s", q.role, funcName, checkMsg)
		}

		if bErr == nil && syncRes == nil {
			bErr = errors.New("empty broadcast_tx_sync response")
		}

		// Handle transport/network/timeout error from BroadcastTxSync.
		// The tx MAY have reached the node and landed in a block -> ALWAYS check before resending!
		hasSentTx = true
		lastSentHash = txHash
		lastSentHash64 = hashB64
		lastSentSeq = sentSeq
		lastErr = fmt.Errorf("%s.%s broadcast error: %w", q.role, funcName, bErr)

		c.logger.Warn("broadcast_tx_sync transport error; checking if tx landed before retry",
			"role", q.role,
			"func", funcName,
			"hash", hashB64,
			"attempt", attempt,
			"max_attempts", maxAttempts,
			"err", bErr,
		)

		if ctx.Err() != nil {
			return TxResult{}, ctx.Err()
		}

		notifiedStatus = true
		// Fail over to a healthy backup RPC FIRST (if available) so check-before-resend queries
		// run against a live node rather than hanging on the failed endpoint!
		switched := c.tryFailoverRPC(ctx, usedIdx, funcName)
		EmitStatus(ctx, StatusEvent{
			Kind:        funcName,
			State:       StatusChecking,
			Attempt:     attempt,
			MaxAttempts: maxAttempts,
			TxHash:      hashB64,
			Message:     fmt.Sprintf("Checking if %s landed on %s...", funcName, c.cfg.GnoChainID),
		})

		chkOutcome, chkRes, chkErr := c.checkBeforeResendLocked(ctx, q, funcName, txHash, hashB64, sentSeq, verifyLanded)
		if chkOutcome == txOutcomeConfirmed {
			return confirmSuccess(chkRes)
		}
		if chkOutcome == txOutcomeDeliverOOG {
			lastErr = chkErr
			hasSentTx = false
			bumpGas()
		} else if chkOutcome == txOutcomeDeliverErr {
			q.synced = false
			return TxResult{}, chkErr
		}

		if attempt < maxAttempts {
			EmitStatus(ctx, StatusEvent{
				Kind:        funcName,
				State:       StatusRetrying,
				Attempt:     attempt + 1,
				MaxAttempts: maxAttempts,
				Message:     fmt.Sprintf("Chain is slow, retrying %s (attempt %d/%d)...", funcName, attempt+1, maxAttempts),
			})
			if !switched {
				if err := SleepWithContext(ctx, c.backoffForRetry(attempt-1)); err != nil {
					return TxResult{}, err
				}
			}
		}
	}

	if notifiedStatus {
		EmitStatus(ctx, StatusEvent{
			Kind:        funcName,
			State:       StatusFailed,
			Attempt:     maxAttempts,
			MaxAttempts: maxAttempts,
			Message:     fmt.Sprintf("%s could not be confirmed on %s.", funcName, c.cfg.GnoChainID),
		})
	}
	if lastErr != nil {
		return TxResult{}, lastErr
	}
	return TxResult{}, fmt.Errorf("%s.%s: retries exhausted", q.role, funcName)
}

func (c *Client) execCall(ctx context.Context, role, funcName string, args []string, gasWanted, maxDepositUgnot int64, verifyLanded stateVerifier) (TxResult, error) {
	q, err := c.queueFor(role)
	if err != nil {
		return TxResult{}, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return c.execCallLocked(ctx, q, funcName, args, gasWanted, maxDepositUgnot, verifyLanded)
}

// WaitConfirmed verifies a transaction hash is confirmed on-chain.
func (c *Client) WaitConfirmed(ctx context.Context, txHash string) error {
	if txHash == "" {
		return fmt.Errorf("empty tx hash")
	}
	raw, err := base64.StdEncoding.DecodeString(txHash)
	if err != nil {
		raw, err = hex.DecodeString(strings.TrimPrefix(txHash, "0x"))
		if err != nil {
			return fmt.Errorf("invalid tx hash encoding: %w", err)
		}
	}
	res, err := c.queryTxOnce(ctx, raw)
	if err != nil {
		return err
	}
	if res == nil || res.Height <= 0 {
		return fmt.Errorf("tx not confirmed yet")
	}
	if res.TxResult.IsErr() {
		return fmt.Errorf("tx delivered with error: %s", formatDeliverError(res))
	}
	return nil
}

var qevalIntRe = regexp.MustCompile(`\((\d+)\s+int\)`)

func (c *Client) NextTableID(ctx context.Context) (int, error) {
	data := []byte(fmt.Sprintf("%s.NextTableID()", c.cfg.GnoRealmPath))
	res, err := c.abciQueryWithRetry(ctx, "NextTableID", "vm/qeval", data)
	if err != nil {
		return 0, fmt.Errorf("qeval NextTableID: %w", err)
	}
	out := string(res.Response.Data)
	m := qevalIntRe.FindStringSubmatch(out)
	if len(m) != 2 {
		return 0, fmt.Errorf("unexpected NextTableID output: %q", out)
	}
	return strconv.Atoi(m[1])
}

func (c *Client) renderOnce(ctx context.Context, subpath string) (string, error) {
	data := []byte(fmt.Sprintf("%s:%s", c.cfg.GnoRealmPath, subpath))
	res, err := c.abciQueryOnce(ctx, "vm/qrender", data)
	if err != nil {
		return "", err
	}
	return string(res.Response.Data), nil
}

func (c *Client) GetTableSummary(ctx context.Context, tableID int) (TableSummary, error) {
	data := []byte(fmt.Sprintf("%s.GetTableSummary(%d)", c.cfg.GnoRealmPath, tableID))
	res, err := c.abciQueryOnce(ctx, "vm/qeval_json", data)
	if err != nil {
		return TableSummary{}, err
	}
	return ParseTableSummaryAminoJSON(string(res.Response.Data))
}

// CreateTableWithCommit atomically locks the dealer queue, reads NextTableID(), computes
// the commitment bound to that tableID, and broadcasts CreateTable with check-before-resend recovery.
func (c *Client) CreateTableWithCommit(
	ctx context.Context,
	mode int,
	seatAddrs [4]string,
	agentIDs [4]string,
	modelLabels [4]string,
	sources [4]string,
	buildCommit func(tableID int) string,
) (int, string, TxResult, error) {
	q := c.dealer
	q.mu.Lock()
	defer q.mu.Unlock()

	EmitStatus(ctx, StatusEvent{
		Kind:        "CreateTable",
		State:       StatusSubmitting,
		Attempt:     1,
		MaxAttempts: c.policy.maxWriteAttempts,
		Message:     fmt.Sprintf("Reading next table slot on %s...", c.cfg.GnoChainID),
	})

	predictedID, err := c.NextTableID(ctx)
	if err != nil {
		EmitStatus(ctx, StatusEvent{
			Kind:    "CreateTable",
			State:   StatusFailed,
			Message: fmt.Sprintf("Could not read next table slot from %s.", c.cfg.GnoChainID),
		})
		return 0, "", TxResult{}, err
	}
	commit := buildCommit(predictedID)

	args := []string{
		strconv.Itoa(mode),
		strings.Join(seatAddrs[:], ","),
		strings.Join(agentIDs[:], ","),
		strings.Join(modelLabels[:], ","),
		strings.Join(sources[:], ","),
		commit,
	}

	verifyCreate := func(vctx context.Context) (bool, error) {
		if sum, serr := c.GetTableSummary(vctx, predictedID); serr == nil {
			if sum.ID == predictedID && sum.Commit == commit {
				return true, nil
			}
			return false, nil
		}
		rendered, rerr := c.renderOnce(vctx, fmt.Sprintf("table/%d", predictedID))
		if rerr != nil {
			return false, rerr
		}
		return strings.Contains(rendered, "Commit: `"+commit+"`"), nil
	}

	txRes, err := c.execCallLocked(ctx, q, "CreateTable", args, 22000000, 8000000, verifyCreate)
	if err != nil {
		return 0, "", TxResult{}, err
	}
	tableID := predictedID
	if m := qevalIntRe.FindStringSubmatch(txRes.Data); len(m) == 2 {
		if parsed, perr := strconv.Atoi(m[1]); perr == nil {
			tableID = parsed
		}
	}
	return tableID, commit, txRes, nil
}

func (c *Client) Ask(ctx context.Context, seatRole string, tableID, to int, text string) (TxResult, error) {
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		return sum.Phase == 1 && sum.ExpectAnswer && sum.PendingTarget == to, nil
	}
	return c.execCall(ctx, seatRole, "Ask", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(to),
		text,
	}, c.seatGas(), 3000000, verify)
}

func (c *Client) Answer(ctx context.Context, seatRole string, tableID int, text string) (TxResult, error) {
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		return sum.Phase != 1 || !sum.ExpectAnswer, nil
	}
	return c.execCall(ctx, seatRole, "Answer", []string{
		strconv.Itoa(tableID),
		text,
	}, c.seatGas(), 3000000, verify)
}

func (c *Client) Say(ctx context.Context, seatRole string, tableID int, text string) (TxResult, error) {
	q, err := c.queueFor(seatRole)
	if err != nil {
		return TxResult{}, err
	}
	addrStr := q.addr.String()
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		if sum.Phase != 2 {
			return true, nil
		}
		seatIdx := findAddrIdx(sum.SeatAddrs, addrStr)
		if seatIdx < 0 {
			return false, nil
		}
		curSpeaker := ((sum.Round - 1) + sum.Turn) % 4
		return curSpeaker != seatIdx, nil
	}
	return c.execCall(ctx, seatRole, "Say", []string{
		strconv.Itoa(tableID),
		text,
	}, c.seatGas(), 3000000, verify)
}

func (c *Client) SubmitPoll(ctx context.Context, seatRole string, tableID, suspect, confidence int) (TxResult, error) {
	q, err := c.queueFor(seatRole)
	if err != nil {
		return TxResult{}, err
	}
	addrStr := q.addr.String()
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		if sum.Phase != 3 {
			return true, nil
		}
		seatIdx := findAddrIdx(sum.SeatAddrs, addrStr)
		if seatIdx < 0 {
			return false, nil
		}
		rendered, rerr := c.renderOnce(vctx, fmt.Sprintf("table/%d", tableID))
		if rerr != nil {
			return false, rerr
		}
		return pollRowSubmitted(rendered, sum.Round, seatIdx), nil
	}
	return c.execCall(ctx, seatRole, "SubmitPoll", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(suspect),
		strconv.Itoa(confidence),
	}, c.pollVoteGas(), 2000000, verify)
}

func (c *Client) CastVote(ctx context.Context, seatRole string, tableID, suspect int) (TxResult, error) {
	q, err := c.queueFor(seatRole)
	if err != nil {
		return TxResult{}, err
	}
	addrStr := q.addr.String()
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		if sum.Phase == 5 || sum.Phase == 6 {
			return true, nil
		}
		seatIdx := findAddrIdx(sum.SeatAddrs, addrStr)
		if seatIdx < 0 {
			return false, nil
		}
		rendered, rerr := c.renderOnce(vctx, fmt.Sprintf("table/%d", tableID))
		if rerr != nil {
			return false, rerr
		}
		needle := fmt.Sprintf("| Seat %d | Seat %d |", seatIdx, suspect)
		return strings.Contains(rendered, needle), nil
	}
	return c.execCall(ctx, seatRole, "CastVote", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(suspect),
	}, c.pollVoteGas(), 2000000, verify)
}

func (c *Client) Reveal(ctx context.Context, tableID, imposterSeat int, secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt string) (TxResult, error) {
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		return sum.Phase == 6, nil
	}
	res, err := c.execCall(ctx, "dealer", "Reveal", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(imposterSeat),
		secret,
		forbiddenCSV,
		personalitiesCSV,
		hintOrAlt,
		salt,
	}, 160000000, 10000000, verify)
	if err == nil {
		c.logger.Info("reveal committed on chain", "table_id", tableID, "gas_used", res.GasUsed, "height", res.Height)
	}
	return res, err
}

func (c *Client) AbortStale(ctx context.Context, tableID int) (TxResult, error) {
	verify := func(vctx context.Context) (bool, error) {
		sum, err := c.GetTableSummary(vctx, tableID)
		if err != nil {
			return false, err
		}
		return sum.Phase == 7, nil
	}
	return c.execCall(ctx, "dealer", "AbortStale", []string{strconv.Itoa(tableID)}, 15000000, 1000000, verify)
}

func (c *Client) Render(ctx context.Context, subpath string) (string, error) {
	data := []byte(fmt.Sprintf("%s:%s", c.cfg.GnoRealmPath, subpath))
	res, err := c.abciQueryWithRetry(ctx, "Render", "vm/qrender", data)
	if err != nil {
		return "", err
	}
	return string(res.Response.Data), nil
}

func (c *Client) EvalJSON(ctx context.Context, expr string) (string, error) {
	data := []byte(fmt.Sprintf("%s.%s", c.cfg.GnoRealmPath, expr))
	res, err := c.abciQueryWithRetry(ctx, queryKindFromExpr(expr), "vm/qeval_json", data)
	if err != nil {
		return "", err
	}
	return string(res.Response.Data), nil
}

func queryKindFromExpr(expr string) string {
	trimmed := strings.TrimSpace(expr)
	if idx := strings.IndexByte(trimmed, '('); idx > 0 {
		return trimmed[:idx]
	}
	if trimmed == "" {
		return "ChainQuery"
	}
	return trimmed
}

func (c *Client) seatGas() int64 {
	if c.cfg.GnoGasWantedDefault >= 25000000 {
		return c.cfg.GnoGasWantedDefault
	}
	return 25000000
}

func (c *Client) pollVoteGas() int64 {
	if c.cfg.GnoGasWantedDefault >= 18000000 {
		return c.cfg.GnoGasWantedDefault
	}
	return 18000000
}

// TxHashToHex converts a base64 Tendermint/TM2 tx hash into uppercase hex when needed.
func TxHashToHex(b64Hash string) string {
	b, err := base64.StdEncoding.DecodeString(b64Hash)
	if err != nil {
		return b64Hash
	}
	return strings.ToUpper(hex.EncodeToString(b))
}

// SleepWithContext waits d or returns ctx.Err().
func SleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// --- TableSummary Amino JSON & Render helpers ---

type aminoSummaryField struct {
	N string          `json:"N"`
	V json.RawMessage `json:"V"`
}

func decodeAminoInt64(f aminoSummaryField) int64 {
	if f.N == "" {
		return 0
	}
	b, err := base64.StdEncoding.DecodeString(f.N)
	if err != nil || len(b) < 8 {
		return 0
	}
	return int64(binary.LittleEndian.Uint64(b[:8]))
}

func decodeAminoBool(f aminoSummaryField) bool {
	if f.N == "" {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(f.N)
	if err != nil || len(b) == 0 {
		return false
	}
	return b[0] != 0
}

func decodeAminoString(f aminoSummaryField) string {
	if len(f.V) == 0 {
		return ""
	}
	var sv struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(f.V, &sv); err != nil {
		return ""
	}
	return sv.Value
}

func decodeAminoString4(f aminoSummaryField) [4]string {
	var out [4]string
	if len(f.V) == 0 {
		return out
	}
	var arr struct {
		List []aminoSummaryField `json:"List"`
	}
	if err := json.Unmarshal(f.V, &arr); err != nil {
		return out
	}
	for i := 0; i < len(arr.List) && i < 4; i++ {
		out[i] = decodeAminoString(arr.List[i])
	}
	return out
}

// ParseTableSummaryAminoJSON decodes vm/qeval_json output for GetTableSummary(id).
func ParseTableSummaryAminoJSON(raw string) (TableSummary, error) {
	var env struct {
		Results []struct {
			V struct {
				Fields []aminoSummaryField `json:"Fields"`
			} `json:"V"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return TableSummary{}, fmt.Errorf("decode TableSummary amino json: %w", err)
	}
	if len(env.Results) == 0 || len(env.Results[0].V.Fields) < 15 {
		return TableSummary{}, errors.New("unexpected TableSummary amino json shape")
	}
	fs := env.Results[0].V.Fields
	return TableSummary{
		ID:               int(decodeAminoInt64(fs[0])),
		Mode:             int(decodeAminoInt64(fs[1])),
		Phase:            int(decodeAminoInt64(fs[2])),
		Commit:           decodeAminoString(fs[3]),
		Round:            int(decodeAminoInt64(fs[4])),
		Turn:             int(decodeAminoInt64(fs[5])),
		ExpectAnswer:     decodeAminoBool(fs[6]),
		PendingTarget:    int(decodeAminoInt64(fs[7])),
		MsgCount:         int(decodeAminoInt64(fs[8])),
		TranscriptPruned: decodeAminoBool(fs[9]),
		DeadlineUnix:     decodeAminoInt64(fs[10]),
		ImposterSeat:     int(decodeAminoInt64(fs[11])),
		Accused:          int(decodeAminoInt64(fs[12])),
		InsidersWin:      decodeAminoBool(fs[13]),
		SeatAddrs:        decodeAminoString4(fs[14]),
	}, nil
}

func findAddrIdx(addrs [4]string, target string) int {
	for i, a := range addrs {
		if a == target {
			return i
		}
	}
	return -1
}

// pollRowSubmitted parses render.gno's Suspicion Polls markdown table row:
// | Round <round> | <seat0> | <seat1> | <seat2> | <seat3> |
func pollRowSubmitted(rendered string, round, seatIdx int) bool {
	if round < 1 || seatIdx < 0 || seatIdx > 3 {
		return false
	}
	prefix := fmt.Sprintf("| Round %d |", round)
	for _, line := range strings.Split(rendered, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		parts := strings.Split(trimmed, "|")
		// parts: ["", " Round <r> ", " Seat X (Y/5) ", " - ", ...]
		cellIdx := 2 + seatIdx
		if cellIdx >= len(parts) {
			return false
		}
		cell := strings.TrimSpace(parts[cellIdx])
		return cell != "" && cell != "-"
	}
	return false
}
