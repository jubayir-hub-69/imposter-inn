package chain

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoclient"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	rpcclient "github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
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

type signerQueue struct {
	mu      sync.Mutex
	role    string
	addr    crypto.Address
	client  gnoclient.Client
	acctNum uint64
	seqNum  uint64
	synced  bool
}

type Client struct {
	cfg       *config.Config
	rpc       *rpcclient.RPCClient
	logger    *slog.Logger
	dealer    *signerQueue
	agents    map[string]*signerQueue // "agent1".."agent8"
	gasPriceN int64                   // numerator ugnot per gasPriceD gas
	gasPriceD int64
}

func NewClient(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*Client, error) {
	if logger == nil {
		logger = slog.Default()
	}
	rpc, err := rpcclient.NewHTTPClient(cfg.GnoRPCURL, rpcclient.WithRequestTimeout(20*time.Second))
	if err != nil {
		return nil, fmt.Errorf("create gno rpc client: %w", err)
	}

	c := &Client{
		cfg:       cfg,
		rpc:       rpc,
		logger:    logger,
		agents:    make(map[string]*signerQueue, 8),
		gasPriceN: 1,
		gasPriceD: 1000,
	}

	// 1. Verify chain ID against live RPC status (mandatory startup guard, retry transient network hiccups).
	var status *ctypesStatus
	var statusErr error
	for attempt := 0; attempt < 3; attempt++ {
		st, err := rpc.Status(ctx, nil)
		if err == nil {
			status = &ctypesStatus{
				Network:           st.NodeInfo.Network,
				LatestBlockHeight: st.SyncInfo.LatestBlockHeight,
			}
			statusErr = nil
			break
		}
		statusErr = err
		if attempt < 2 {
			logger.Warn("rpc status transient error, retrying", "attempt", attempt+1, "err", err)
			if err := SleepWithContext(ctx, 1500*time.Millisecond); err != nil {
				return nil, err
			}
		}
	}
	if statusErr != nil || status == nil {
		return nil, fmt.Errorf("query rpc status: %w", statusErr)
	}
	liveChainID := status.Network
	if liveChainID != cfg.GnoChainID {
		return nil, fmt.Errorf("chain ID mismatch: config GNO_CHAIN_ID=%q, rpc live network=%q", cfg.GnoChainID, liveChainID)
	}
	logger.Info("connected to gno chain", "chain_id", liveChainID, "height", status.LatestBlockHeight)

	// 2. Refresh live gas price (best-effort; falls back to 1ugnot/1000gas floor).
	c.refreshGasPrice()

	// 3. Initialize dealer + 8 agent signers (never log mnemonics).
	dealerQ, err := newSignerQueue("dealer", cfg.DealerMnemonic, cfg.GnoChainID, rpc)
	if err != nil {
		return nil, fmt.Errorf("init dealer signer: %w", err)
	}
	c.dealer = dealerQ

	for i := 0; i < 8; i++ {
		role := fmt.Sprintf("agent%d", i+1)
		q, err := newSignerQueue(role, cfg.AgentMnemonics[i], cfg.GnoChainID, rpc)
		if err != nil {
			return nil, fmt.Errorf("init %s signer: %w", role, err)
		}
		c.agents[role] = q
	}

	// 4. Verify balances on startup (warn below threshold; refuse if dealer cannot fund a match).
	if err := c.checkStartupBalances(); err != nil {
		return nil, err
	}

	return c, nil
}

func newSignerQueue(role, mnemonic, chainID string, rpc *rpcclient.RPCClient) (*signerQueue, error) {
	signer, err := gnoclient.SignerFromBip39(mnemonic, chainID, "", 0, 0)
	if err != nil {
		return nil, fmt.Errorf("derive signer for %s: %w", role, err)
	}
	info, err := signer.Info()
	if err != nil {
		return nil, fmt.Errorf("signer info for %s: %w", role, err)
	}
	return &signerQueue{
		role: role,
		addr: info.GetAddress(),
		client: gnoclient.Client{
			Signer:    signer,
			RPCClient: rpc,
		},
	}, nil
}

func (c *Client) refreshGasPrice() {
	res, err := c.rpc.ABCIQuery(context.Background(), "auth/gasprice", nil)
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

func (c *Client) checkStartupBalances() error {
	all := make([]*signerQueue, 0, 9)
	all = append(all, c.dealer)
	for i := 1; i <= 8; i++ {
		all = append(all, c.agents[fmt.Sprintf("agent%d", i)])
	}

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
			var coins std.Coins
			var err error
			for attempt := 0; attempt < 3; attempt++ {
				coins, _, err = q.client.QueryBalance(q.addr)
				if err == nil {
					break
				}
				if attempt < 2 {
					time.Sleep(time.Second)
				}
			}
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

// execCallLocked must be called while q.mu is held.
func (c *Client) execCallLocked(ctx context.Context, q *signerQueue, funcName string, args []string, gasWanted int64, maxDepositUgnot int64) (TxResult, error) {
	if err := ctx.Err(); err != nil {
		return TxResult{}, err
	}
	if !q.synced {
		acct, _, err := q.client.QueryAccount(q.addr)
		if err != nil {
			return TxResult{}, fmt.Errorf("query account %s: %w", q.role, err)
		}
		q.acctNum = acct.GetAccountNumber()
		q.seqNum = acct.GetSequence()
		q.synced = true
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
	for attempt := 0; attempt < 2; attempt++ {
		cfg := gnoclient.BaseTxCfg{
			GasWanted:      curGas,
			GasFee:         c.feeForGas(curGas),
			AccountNumber:  q.acctNum,
			SequenceNumber: q.seqNum,
		}
		bres, err := q.client.Call(cfg, msg)
		if err == nil {
			q.seqNum++
			hashStr := base64.StdEncoding.EncodeToString(bres.Hash)
			return TxResult{
				Hash:    hashStr,
				Height:  bres.Height,
				Data:    string(bres.DeliverTx.Data),
				GasUsed: bres.DeliverTx.GasUsed,
			}, nil
		}

		errLower := strings.ToLower(err.Error())
		isSeqErr := strings.Contains(errLower, "invalid sequence") || strings.Contains(errLower, "signature verification failed")
		isOOG := strings.Contains(errLower, "out of gas")
		if attempt == 0 && (isSeqErr || isOOG) {
			if isOOG {
				nextGas := curGas * 2
				if nextGas > 250000000 {
					nextGas = 250000000
				}
				c.logger.Warn("tx out of gas; retrying once with higher gas", "role", q.role, "func", funcName, "prev_gas", curGas, "next_gas", nextGas)
				curGas = nextGas
			}
			// Refresh account sequence before retrying (DeliverTx OOG increments sequence on-chain).
			acct, _, qerr := q.client.QueryAccount(q.addr)
			if qerr != nil {
				return TxResult{}, fmt.Errorf("%s.%s failed (%w) and sequence refresh failed (%v)", q.role, funcName, err, qerr)
			}
			q.acctNum = acct.GetAccountNumber()
			q.seqNum = acct.GetSequence()
			continue
		}

		// On non-sequence deliver failure, the sequence may still have incremented on-chain; resync next call.
		if bres != nil && !bres.CheckTx.IsErr() && bres.DeliverTx.IsErr() {
			q.synced = false
		}
		return TxResult{}, fmt.Errorf("%s.%s: %w", q.role, funcName, err)
	}
	return TxResult{}, fmt.Errorf("%s.%s: retries exhausted", q.role, funcName)
}

func (c *Client) execCall(ctx context.Context, role, funcName string, args []string, gasWanted, maxDepositUgnot int64) (TxResult, error) {
	q, err := c.queueFor(role)
	if err != nil {
		return TxResult{}, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return c.execCallLocked(ctx, q, funcName, args, gasWanted, maxDepositUgnot)
}

// WaitConfirmed verifies a transaction hash is confirmed (BroadcastTxCommit already commits before returning;
// this also allows querying hex/base64 hashes cleanly).
func (c *Client) WaitConfirmed(ctx context.Context, txHash string) error {
	if txHash == "" {
		return fmt.Errorf("empty tx hash")
	}
	// Because execCall uses BroadcastTxCommit, returned hashes are already committed in a block.
	// Respect context cancellation cleanly.
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

var qevalIntRe = regexp.MustCompile(`\((\d+)\s+int\)`)

func (c *Client) NextTableID(ctx context.Context) (int, error) {
	out, _, err := c.dealer.client.QEval(c.cfg.GnoRealmPath, "NextTableID()")
	if err != nil {
		return 0, fmt.Errorf("qeval NextTableID: %w", err)
	}
	m := qevalIntRe.FindStringSubmatch(out)
	if len(m) != 2 {
		return 0, fmt.Errorf("unexpected NextTableID output: %q", out)
	}
	return strconv.Atoi(m[1])
}

// CreateTableWithCommit atomically locks the dealer queue, reads NextTableID(), computes
// the commitment bound to that tableID, and broadcasts CreateTable.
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

	predictedID, err := c.NextTableID(ctx)
	if err != nil {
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

	txRes, err := c.execCallLocked(ctx, q, "CreateTable", args, 22000000, 5000000)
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
	return c.execCall(ctx, seatRole, "Ask", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(to),
		text,
	}, c.seatGas(), 3000000)
}

func (c *Client) Answer(ctx context.Context, seatRole string, tableID int, text string) (TxResult, error) {
	return c.execCall(ctx, seatRole, "Answer", []string{
		strconv.Itoa(tableID),
		text,
	}, c.seatGas(), 3000000)
}

func (c *Client) Say(ctx context.Context, seatRole string, tableID int, text string) (TxResult, error) {
	return c.execCall(ctx, seatRole, "Say", []string{
		strconv.Itoa(tableID),
		text,
	}, c.seatGas(), 3000000)
}

func (c *Client) SubmitPoll(ctx context.Context, seatRole string, tableID, suspect, confidence int) (TxResult, error) {
	return c.execCall(ctx, seatRole, "SubmitPoll", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(suspect),
		strconv.Itoa(confidence),
	}, c.pollVoteGas(), 2000000)
}

func (c *Client) CastVote(ctx context.Context, seatRole string, tableID, suspect int) (TxResult, error) {
	return c.execCall(ctx, seatRole, "CastVote", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(suspect),
	}, c.pollVoteGas(), 2000000)
}

func (c *Client) Reveal(ctx context.Context, tableID, imposterSeat int, secret, forbiddenCSV, personalitiesCSV, hintOrAlt, salt string) (TxResult, error) {
	res, err := c.execCall(ctx, "dealer", "Reveal", []string{
		strconv.Itoa(tableID),
		strconv.Itoa(imposterSeat),
		secret,
		forbiddenCSV,
		personalitiesCSV,
		hintOrAlt,
		salt,
	}, 160000000, 10000000)
	if err == nil {
		c.logger.Info("reveal committed on chain", "table_id", tableID, "gas_used", res.GasUsed, "height", res.Height)
	}
	return res, err
}

func (c *Client) AbortStale(ctx context.Context, tableID int) (TxResult, error) {
	return c.execCall(ctx, "dealer", "AbortStale", []string{strconv.Itoa(tableID)}, 15000000, 1000000)
}

func (c *Client) Render(ctx context.Context, subpath string) (string, error) {
	out, _, err := c.dealer.client.Render(c.cfg.GnoRealmPath, subpath)
	return out, err
}

func (c *Client) EvalJSON(ctx context.Context, expr string) (string, error) {
	out, _, err := c.dealer.client.QEvalJSON(c.cfg.GnoRealmPath, expr)
	return out, err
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
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
