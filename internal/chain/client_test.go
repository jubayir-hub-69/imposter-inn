package chain

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnolang/gno/gno.land/pkg/gnoclient"
	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	bfttypes "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/p2p/types"
	"github.com/gnolang/gno/tm2/pkg/std"

	"imposter-inn/internal/config"
)

// Standard public BIP39 test vector (not a secret, used strictly in local unit tests).
const testMnemonic = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"

type fakeRPC struct {
	mu               sync.Mutex
	statusFn         func(ctx context.Context, heightGte *int64) (*ctypes.ResultStatus, error)
	abciFn           func(ctx context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error)
	broadcastSyncFn  func(ctx context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTx, error)
	txFn             func(ctx context.Context, hash []byte) (*ctypes.ResultTx, error)
	broadcastCalls   int
	broadcastedTxs   []bfttypes.Tx
	abciCalls        int
	txLookupCalls    int
}

func (f *fakeRPC) Status(ctx context.Context, heightGte *int64) (*ctypes.ResultStatus, error) {
	f.mu.Lock()
	fn := f.statusFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, heightGte)
	}
	return &ctypes.ResultStatus{
		NodeInfo: types.NodeInfo{Network: "onyx-1"},
	}, nil
}

func (f *fakeRPC) ABCIQuery(ctx context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
	f.mu.Lock()
	f.abciCalls++
	fn := f.abciFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, path, data)
	}
	return nil, errors.New("unexpected ABCIQuery")
}

func (f *fakeRPC) BroadcastTxSync(ctx context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
	f.mu.Lock()
	f.broadcastCalls++
	f.broadcastedTxs = append(f.broadcastedTxs, tx)
	fn := f.broadcastSyncFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, tx)
	}
	return &ctypes.ResultBroadcastTx{Hash: tx.Hash()}, nil
}

func (f *fakeRPC) BroadcastTxCommit(_ context.Context, _ bfttypes.Tx) (*ctypes.ResultBroadcastTxCommit, error) {
	return nil, errors.New("BroadcastTxCommit should not be used by resilient client")
}

func (f *fakeRPC) Tx(ctx context.Context, hash []byte) (*ctypes.ResultTx, error) {
	f.mu.Lock()
	f.txLookupCalls++
	fn := f.txFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, hash)
	}
	return nil, errors.New("tx not found")
}

func fastTestPolicy() retryPolicy {
	return retryPolicy{
		rpcRequestTimeout:       2 * time.Second,
		readAttemptTimeout:      500 * time.Millisecond,
		broadcastAttemptTimeout: 500 * time.Millisecond,
		failoverProbeTimeout:    200 * time.Millisecond,
		confirmTimeout:          120 * time.Millisecond,
		confirmInitialDelay:     5 * time.Millisecond,
		confirmPollInterval:     10 * time.Millisecond,
		confirmStatusDelay:      25 * time.Millisecond,
		checkBeforeResendPolls:  2,
		maxReadAttempts:         4,
		maxWriteAttempts:        4,
		backoffSchedule:         []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 15 * time.Millisecond},
		maxJitter:               2 * time.Millisecond,
	}
}

func newUnitTestClient(t *testing.T, rpc rpcTransport) *Client {
	return newMultiRPCUnitTestClient(t, []rpcEntry{
		{url: "https://rpc.onyx.testnets.gno.land:443", client: rpc},
	})
}

func newMultiRPCUnitTestClient(t *testing.T, endpoints []rpcEntry) *Client {
	t.Helper()
	signer, err := gnoclient.SignerFromBip39(testMnemonic, "onyx-1", "", 0, 0)
	if err != nil {
		t.Fatalf("SignerFromBip39: %v", err)
	}
	info, err := signer.Info()
	if err != nil {
		t.Fatalf("signer.Info: %v", err)
	}
	q := &signerQueue{
		role:   "dealer",
		addr:   info.GetAddress(),
		signer: signer,
	}
	agentQ := &signerQueue{
		role:   "agent1",
		addr:   info.GetAddress(),
		signer: signer,
	}
	primaryURL := ""
	var fallbacks []string
	if len(endpoints) > 0 {
		primaryURL = endpoints[0].url
		for _, ep := range endpoints[1:] {
			fallbacks = append(fallbacks, ep.url)
		}
	}
	return &Client{
		cfg: &config.Config{
			GnoChainID:          "onyx-1",
			GnoRPCURL:           primaryURL,
			GnoRPCFallbackURLs:  fallbacks,
			GnoRealmPath:        "gno.land/r/g1test/imposterinn",
			GnoGnowebURL:        "https://onyx.testnets.gno.land",
			GnoExplorerURL:      "https://gnoscan.io",
			GnoGasWantedDefault: 8000000,
		},
		endpoints: endpoints,
		activeIdx: 0,
		probeHTTP: &http.Client{},
		probeStatusFn: func(ctx context.Context, ep rpcEntry) (string, int64, error) {
			st, err := ep.client.Status(ctx, nil)
			if err != nil || st == nil {
				return "", 0, fmt.Errorf("status failed: %w", err)
			}
			return st.NodeInfo.Network, st.SyncInfo.LatestBlockHeight, nil
		},
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		policy:    fastTestPolicy(),
		dealer:    q,
		agents:    map[string]*signerQueue{"agent1": agentQ},
		gasPriceN: 1,
		gasPriceD: 1000,
	}
}

func encodeTestAccountJSON(t *testing.T, addr crypto.Address, acctNum, seq uint64) []byte {
	t.Helper()
	ga := gnoland.GnoAccount{
		BaseAccount: std.BaseAccount{
			Address:       addr,
			AccountNumber: acctNum,
			Sequence:      seq,
		},
	}
	bz, err := amino.MarshalJSON(ga)
	if err != nil {
		t.Fatalf("marshal test account: %v", err)
	}
	return bz
}

func encodeAminoUint64(v int64) string {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(v))
	return base64.StdEncoding.EncodeToString(b[:])
}

func TestCreateTableRetryAndCheckBeforeResendRecoversLandedTx(t *testing.T) {
	var (
		mu             sync.Mutex
		nextIDAttempts int
		seqOnChain     uint64 = 7
		landedHash     []byte
		statuses       []StatusEvent
	)

	rpc := &fakeRPC{}
	client := newUnitTestClient(t, rpc)
	dealerAddr := client.dealer.addr

	rpc.abciFn = func(_ context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, dealerAddr, 42, seqOnChain)},
			}, nil
		}
		if path == "vm/qeval" && strings.Contains(string(data), "NextTableID()") {
			nextIDAttempts++
			if nextIDAttempts <= 2 {
				return nil, context.DeadlineExceeded
			}
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: []byte("(9 int)")},
			}, nil
		}
		return nil, fmt.Errorf("unexpected query %s %s", path, string(data))
	}

	// Simulate BroadcastTxSync timing out on HTTP even though the tx actually landed on-chain!
	rpc.broadcastSyncFn = func(_ context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
		mu.Lock()
		landedHash = tx.Hash()
		seqOnChain = 8
		mu.Unlock()
		return nil, fmt.Errorf("Post https://rpc.onyx.testnets.gno.land:443: context deadline exceeded")
	}

	rpc.txFn = func(_ context.Context, hash []byte) (*ctypes.ResultTx, error) {
		mu.Lock()
		lh := landedHash
		mu.Unlock()
		if len(lh) > 0 && string(hash) == string(lh) {
			return &ctypes.ResultTx{
				Hash:   lh,
				Height: 1835001,
				TxResult: abci.ResponseDeliverTx{
					Data:    []byte("(9 int)"),
					GasUsed: 13450000,
				},
			}, nil
		}
		return nil, errors.New("tx not found")
	}

	ctx := WithStatusCallback(context.Background(), func(ev StatusEvent) {
		mu.Lock()
		statuses = append(statuses, ev)
		mu.Unlock()
	})

	seats := [4]string{"g1a", "g1b", "g1c", "g1d"}
	agents := [4]string{"a1", "a2", "a3", "a4"}
	labels := [4]string{"M1", "M2", "M3", "M4"}
	sources := [4]string{"house", "house", "house", "house"}

	tableID, commit, res, err := client.CreateTableWithCommit(ctx, 0, seats, agents, labels, sources, func(id int) string {
		return fmt.Sprintf("commit-for-%d", id)
	})
	if err != nil {
		t.Fatalf("expected CreateTableWithCommit to recover landed tx, got err: %v", err)
	}
	if tableID != 9 || commit != "commit-for-9" {
		t.Fatalf("unexpected tableID=%d commit=%q", tableID, commit)
	}
	if res.Height != 1835001 || res.GasUsed != 13450000 {
		t.Fatalf("unexpected recovered tx result: %+v", res)
	}
	if rpc.broadcastCalls != 1 {
		t.Fatalf("expected EXACTLY 1 broadcast (no duplicate resend), got %d", rpc.broadcastCalls)
	}
	if client.dealer.seqNum != 8 {
		t.Fatalf("expected dealer sequence updated to 8, got %d", client.dealer.seqNum)
	}

	// Verify live progress statuses emitted: retrying NextTableID, checking CreateTable, confirmed.
	var sawRetrying, sawChecking, sawConfirmed bool
	for _, st := range statuses {
		if strings.Contains(st.Message, "https://") || strings.Contains(st.Message, "deadline exceeded") {
			t.Fatalf("chain_status leaked raw technical detail: %+v", st)
		}
		switch st.State {
		case StatusRetrying:
			sawRetrying = true
		case StatusChecking:
			sawChecking = true
		case StatusConfirmed:
			sawConfirmed = true
		}
	}
	if !sawRetrying || !sawChecking || !sawConfirmed {
		t.Fatalf("expected retrying, checking, and confirmed status events, got %+v", statuses)
	}
}

func TestCheckBeforeResendRecoversViaRealmStateWhenTxIndexDisabled(t *testing.T) {
	var (
		mu         sync.Mutex
		seqOnChain uint64 = 12
		landed     bool
		wantCommit = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	)

	rpc := &fakeRPC{}
	client := newUnitTestClient(t, rpc)
	dealerAddr := client.dealer.addr

	rpc.abciFn = func(_ context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, dealerAddr, 5, seqOnChain)},
			}, nil
		}
		if path == "vm/qeval" && strings.Contains(string(data), "NextTableID()") {
			return &ctypes.ResultABCIQuery{Response: abci.ResponseQuery{Data: []byte("(4 int)")}}, nil
		}
		if path == "vm/qrender" && strings.Contains(string(data), ":table/4") {
			if landed {
				return &ctypes.ResultABCIQuery{
					Response: abci.ResponseQuery{Data: []byte("# Table #4\nCommit: `" + wantCommit + "`\n")},
				}, nil
			}
			return &ctypes.ResultABCIQuery{Response: abci.ResponseQuery{Data: []byte("Table #4 not found.")}}, nil
		}
		return nil, errors.New("table not found")
	}

	rpc.broadcastSyncFn = func(_ context.Context, _ bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
		mu.Lock()
		seqOnChain = 13
		landed = true
		mu.Unlock()
		return nil, errors.New("EOF")
	}
	rpc.txFn = func(_ context.Context, _ []byte) (*ctypes.ResultTx, error) {
		return nil, errors.New("transaction indexing is disabled")
	}

	tableID, commit, res, err := client.CreateTableWithCommit(
		context.Background(),
		0,
		[4]string{"g1a", "g1b", "g1c", "g1d"},
		[4]string{"a1", "a2", "a3", "a4"},
		[4]string{"M1", "M2", "M3", "M4"},
		[4]string{"house", "house", "house", "house"},
		func(_ int) string { return wantCommit },
	)
	if err != nil {
		t.Fatalf("expected recovery via sequence+realm state when tx_index disabled, got err: %v", err)
	}
	if tableID != 4 || commit != wantCommit || res.Hash == "" {
		t.Fatalf("unexpected result: tableID=%d commit=%q res=%+v", tableID, commit, res)
	}
	if rpc.broadcastCalls != 1 {
		t.Fatalf("expected single broadcast without duplicate resend, got %d", rpc.broadcastCalls)
	}
}

func TestWriteRetryWhenNotLandedAndOutOfGasBumpsGas(t *testing.T) {
	var (
		mu         sync.Mutex
		seqOnChain uint64 = 20
		txs        = map[string]*ctypes.ResultTx{}
	)

	rpc := &fakeRPC{}
	client := newUnitTestClient(t, rpc)
	addr := client.agents["agent1"].addr

	rpc.abciFn = func(_ context.Context, path string, _ []byte) (*ctypes.ResultABCIQuery, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, addr, 11, seqOnChain)},
			}, nil
		}
		return nil, errors.New("table not found")
	}

	rpc.broadcastSyncFn = func(_ context.Context, raw bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
		mu.Lock()
		defer mu.Unlock()
		callNum := rpc.broadcastCalls
		h := raw.Hash()
		if callNum == 1 {
			// Attempt 1: transport error AND did NOT land (seq stays 20).
			return nil, errors.New("502 Bad Gateway")
		}
		if callNum == 2 {
			// Attempt 2: accepted into block, but DeliverTx runs Out of Gas (seq advances to 21!).
			seqOnChain = 21
			txs[string(h)] = &ctypes.ResultTx{
				Hash:   h,
				Height: 200,
				TxResult: abci.ResponseDeliverTx{
					Error: std.OutOfGasError{},
					Log:   "out of gas error",
				},
			}
			return &ctypes.ResultBroadcastTx{Hash: h}, nil
		}
		// Attempt 3: succeeds with bumped gas & refreshed sequence 21!
		var decoded std.Tx
		if err := amino.Unmarshal(raw, &decoded); err != nil {
			t.Errorf("unmarshal attempt 3 tx: %v", err)
		} else if decoded.Fee.GasWanted <= 25000000 {
			t.Errorf("expected bumped gas > 25000000 on attempt 3, got %d", decoded.Fee.GasWanted)
		}
		seqOnChain = 22
		txs[string(h)] = &ctypes.ResultTx{
			Hash:   h,
			Height: 201,
			TxResult: abci.ResponseDeliverTx{
				GasUsed: 31000000,
			},
		}
		return &ctypes.ResultBroadcastTx{Hash: h}, nil
	}

	rpc.txFn = func(_ context.Context, hash []byte) (*ctypes.ResultTx, error) {
		mu.Lock()
		defer mu.Unlock()
		if res, ok := txs[string(hash)]; ok {
			return res, nil
		}
		return nil, errors.New("tx not found")
	}

	res, err := client.Ask(context.Background(), "agent1", 5, 1, "Is this indoors?")
	if err != nil {
		t.Fatalf("expected Ask to succeed after not-landed retry + OOG retry, got: %v", err)
	}
	if res.Height != 201 || res.GasUsed != 31000000 {
		t.Fatalf("unexpected Ask result: %+v", res)
	}
	if rpc.broadcastCalls != 3 {
		t.Fatalf("expected 3 broadcast attempts, got %d", rpc.broadcastCalls)
	}
	if client.agents["agent1"].seqNum != 22 {
		t.Fatalf("expected final sequence 22, got %d", client.agents["agent1"].seqNum)
	}
}

func TestParseTableSummaryAndPollRowHelpers(t *testing.T) {
	raw := fmt.Sprintf(`{"results":[{"V":{"Fields":[
		{"N":%q},
		{"N":%q},
		{"N":%q},
		{"V":{"value":"abc123"}},
		{"N":%q},
		{"N":%q},
		{"N":%q},
		{"N":%q},
		{"N":%q},
		{},
		{"N":%q},
		{},
		{},
		{},
		{"V":{"List":[{"V":{"value":"g1s0"}},{"V":{"value":"g1s1"}},{"V":{"value":"g1s2"}},{"V":{"value":"g1s3"}}]}}
	]}}]}`,
		encodeAminoUint64(7),
		encodeAminoUint64(1),
		encodeAminoUint64(1),
		encodeAminoUint64(2),
		encodeAminoUint64(3),
		encodeAminoUint64(1),
		encodeAminoUint64(2),
		encodeAminoUint64(15),
		encodeAminoUint64(1796999999),
	)
	sum, err := ParseTableSummaryAminoJSON(raw)
	if err != nil {
		t.Fatalf("ParseTableSummaryAminoJSON: %v", err)
	}
	if sum.ID != 7 || sum.Mode != 1 || sum.Phase != 1 || sum.Commit != "abc123" ||
		sum.Round != 2 || sum.Turn != 3 || !sum.ExpectAnswer || sum.PendingTarget != 2 ||
		sum.MsgCount != 15 || sum.SeatAddrs[2] != "g1s2" {
		t.Fatalf("unexpected decoded TableSummary: %+v", sum)
	}

	rendered := "## Suspicion Polls\n| Round | Seat 0 | Seat 1 | Seat 2 | Seat 3 |\n|---|---|---|---|---|\n| Round 1 | Seat 2 (4/5) | - | Seat 0 (3/5) | - |\n"
	if !pollRowSubmitted(rendered, 1, 0) || pollRowSubmitted(rendered, 1, 1) || !pollRowSubmitted(rendered, 1, 2) || pollRowSubmitted(rendered, 1, 3) {
		t.Fatalf("unexpected pollRowSubmitted results")
	}
}

func TestRPCFailoverSkipsWrongChainAndRecoversLandedWriteWithoutDuplicate(t *testing.T) {
	var (
		mu         sync.Mutex
		landedHash []byte
		seqOnChain uint64 = 30
		statuses   []StatusEvent
	)

	primary := &fakeRPC{}
	wrongChain := &fakeRPC{
		statusFn: func(_ context.Context, _ *int64) (*ctypes.ResultStatus, error) {
			return &ctypes.ResultStatus{NodeInfo: types.NodeInfo{Network: "gnoland-1"}}, nil
		},
	}
	backup := &fakeRPC{
		statusFn: func(_ context.Context, _ *int64) (*ctypes.ResultStatus, error) {
			return &ctypes.ResultStatus{
				NodeInfo: types.NodeInfo{Network: "onyx-1"},
				SyncInfo: ctypes.SyncInfo{LatestBlockHeight: 1835100},
			}, nil
		},
	}

	const (
		primaryURL = "https://rpc.onyx.testnets.gno.land:443"
		wrongURL   = "https://rpc.gno.land:443"
		backupURL  = "https://gnoland-testnet-rpc.itrocket.net"
	)

	client := newMultiRPCUnitTestClient(t, []rpcEntry{
		{url: primaryURL, client: primary},
		{url: wrongURL, client: wrongChain},
		{url: backupURL, client: backup},
	})
	addr := client.agents["agent1"].addr

	// Primary responds to initial account sync, then hangs/times out on BroadcastTxSync
	// AFTER the tx actually reached the mempool and landed on-chain!
	primary.abciFn = func(_ context.Context, path string, _ []byte) (*ctypes.ResultABCIQuery, error) {
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, addr, 9, seqOnChain)},
			}, nil
		}
		return nil, context.DeadlineExceeded
	}
	primary.broadcastSyncFn = func(_ context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
		mu.Lock()
		landedHash = tx.Hash()
		seqOnChain = 31
		mu.Unlock()
		return nil, context.DeadlineExceeded
	}
	// Primary is now wedged for /tx too!
	primary.txFn = func(_ context.Context, _ []byte) (*ctypes.ResultTx, error) {
		return nil, context.DeadlineExceeded
	}

	// Backup RPC sees the landed tx immediately when check-before-resend runs after failover!
	backup.abciFn = func(_ context.Context, path string, _ []byte) (*ctypes.ResultABCIQuery, error) {
		mu.Lock()
		s := seqOnChain
		mu.Unlock()
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, addr, 9, s)},
			}, nil
		}
		return nil, errors.New("unexpected backup query")
	}
	backup.txFn = func(_ context.Context, hash []byte) (*ctypes.ResultTx, error) {
		mu.Lock()
		lh := landedHash
		mu.Unlock()
		if len(lh) > 0 && string(hash) == string(lh) {
			return &ctypes.ResultTx{
				Hash:   lh,
				Height: 1835101,
				TxResult: abci.ResponseDeliverTx{
					GasUsed: 9500000,
				},
			}, nil
		}
		return nil, errors.New("tx not found")
	}

	ctx := WithStatusCallback(context.Background(), func(ev StatusEvent) {
		mu.Lock()
		statuses = append(statuses, ev)
		mu.Unlock()
	})

	res, err := client.Ask(ctx, "agent1", 5, 2, "Does it float?")
	if err != nil {
		t.Fatalf("expected failover + check-before-resend to recover tx, got err: %v", err)
	}
	if client.ActiveRPCURL() != backupURL {
		t.Fatalf("expected active RPC switched to %s (skipping wrong-chain %s), got %s", backupURL, wrongURL, client.ActiveRPCURL())
	}
	if res.Height != 1835101 || res.GasUsed != 9500000 {
		t.Fatalf("unexpected recovered tx result: %+v", res)
	}
	if primary.broadcastCalls != 1 || backup.broadcastCalls != 0 {
		t.Fatalf("expected 1 broadcast on primary and 0 duplicate broadcasts on backup, got primary=%d backup=%d", primary.broadcastCalls, backup.broadcastCalls)
	}

	var sawFailoverMsg bool
	for _, st := range statuses {
		if strings.Contains(st.Message, "https://") || strings.Contains(st.Message, "itrocket") {
			t.Fatalf("chain_status must not leak raw RPC URLs: %+v", st)
		}
		if strings.Contains(strings.ToLower(st.Message), "backup rpc") {
			sawFailoverMsg = true
		}
	}
	if !sawFailoverMsg {
		t.Fatalf("expected friendly backup RPC failover chain_status, got %+v", statuses)
	}
}

func TestRPCFailoverOnReadAndNotLandedWriteResendsOnBackup(t *testing.T) {
	var (
		mu         sync.Mutex
		seqOnChain uint64 = 40
		backupTxs         = map[string]*ctypes.ResultTx{}
	)

	primary := &fakeRPC{
		abciFn: func(_ context.Context, _ string, _ []byte) (*ctypes.ResultABCIQuery, error) {
			return nil, context.DeadlineExceeded
		},
		broadcastSyncFn: func(_ context.Context, _ bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
			return nil, context.DeadlineExceeded
		},
		txFn: func(_ context.Context, _ []byte) (*ctypes.ResultTx, error) {
			return nil, context.DeadlineExceeded
		},
	}
	backup := &fakeRPC{
		statusFn: func(_ context.Context, _ *int64) (*ctypes.ResultStatus, error) {
			return &ctypes.ResultStatus{
				NodeInfo: types.NodeInfo{Network: "onyx-1"},
				SyncInfo: ctypes.SyncInfo{LatestBlockHeight: 1835200},
			}, nil
		},
	}

	const (
		primaryURL = "https://rpc.onyx.testnets.gno.land:443"
		backupURL  = "https://gnoland-testnet-rpc.itrocket.net"
	)

	client := newMultiRPCUnitTestClient(t, []rpcEntry{
		{url: primaryURL, client: primary},
		{url: backupURL, client: backup},
	})
	addr := client.agents["agent1"].addr

	backup.abciFn = func(_ context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
		mu.Lock()
		s := seqOnChain
		mu.Unlock()
		if path == "vm/qeval" && strings.Contains(string(data), "NextTableID()") {
			return &ctypes.ResultABCIQuery{Response: abci.ResponseQuery{Data: []byte("(12 int)")}}, nil
		}
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, addr, 3, s)},
			}, nil
		}
		return nil, errors.New("not found")
	}
	backup.broadcastSyncFn = func(_ context.Context, tx bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
		mu.Lock()
		h := tx.Hash()
		seqOnChain = 41
		backupTxs[string(h)] = &ctypes.ResultTx{
			Hash:     h,
			Height:   1835202,
			TxResult: abci.ResponseDeliverTx{GasUsed: 8100000},
		}
		mu.Unlock()
		return &ctypes.ResultBroadcastTx{Hash: h}, nil
	}
	backup.txFn = func(_ context.Context, hash []byte) (*ctypes.ResultTx, error) {
		mu.Lock()
		defer mu.Unlock()
		if r, ok := backupTxs[string(hash)]; ok {
			return r, nil
		}
		return nil, errors.New("tx not found")
	}

	// 1. Read fails over from hanging primary to backup cleanly.
	id, err := client.NextTableID(context.Background())
	if err != nil || id != 12 {
		t.Fatalf("expected NextTableID=12 via backup failover, got id=%d err=%v", id, err)
	}
	if client.ActiveRPCURL() != backupURL {
		t.Fatalf("expected active RPC %s after read failover, got %s", backupURL, client.ActiveRPCURL())
	}

	// 2. Reset activeIdx to primary (0) and test write failing on primary without landing -> resends cleanly on backup.
	client.rpcMu.Lock()
	client.activeIdx = 0
	client.rpcMu.Unlock()
	client.agents["agent1"].acctNum = 3
	client.agents["agent1"].seqNum = 40
	client.agents["agent1"].synced = true

	res, err := client.Say(context.Background(), "agent1", 12, "I suspect seat 2.")
	if err != nil {
		t.Fatalf("expected Say to fail over and confirm on backup, got err: %v", err)
	}
	if res.Height != 1835202 || primary.broadcastCalls != 1 || backup.broadcastCalls != 1 {
		t.Fatalf("unexpected failover write outcome: res=%+v primaryCalls=%d backupCalls=%d", res, primary.broadcastCalls, backup.broadcastCalls)
	}
	if client.ActiveRPCURL() != backupURL {
		t.Fatalf("expected active RPC %s after write failover, got %s", backupURL, client.ActiveRPCURL())
	}
}

func TestInsufficientCoinsNotRetriedAndCheckMatchFunding(t *testing.T) {
	var (
		mu         sync.Mutex
		seqOnChain uint64 = 50
		statuses   []StatusEvent
		txs               = map[string]*ctypes.ResultTx{}
	)
	rpc := &fakeRPC{}
	client := newUnitTestClient(t, rpc)
	dealerAddr := client.dealer.addr

	rpc.abciFn = func(_ context.Context, path string, data []byte) (*ctypes.ResultABCIQuery, error) {
		if strings.HasPrefix(path, "auth/accounts/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: encodeTestAccountJSON(t, dealerAddr, 1, seqOnChain)},
			}, nil
		}
		if strings.HasPrefix(path, "bank/balances/") {
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: []byte(`"1227186ugnot"`)},
			}, nil
		}
		if path == "vm/qeval" && strings.Contains(string(data), "NextTableID()") {
			return &ctypes.ResultABCIQuery{Response: abci.ResponseQuery{Data: []byte("(6 int)")}}, nil
		}
		return nil, errors.New("not found")
	}

	// 1. CheckMatchFunding fails fast with insufficient coins when dealer balance < 2.5 GNOT.
	if err := client.CheckMatchFunding(context.Background()); err == nil || !isInsufficientFundsError(err.Error()) {
		t.Fatalf("expected insufficient coins error from CheckMatchFunding, got %v", err)
	}

	// 2. DeliverTx insufficient coins error is NOT retried and emits clear non-network StatusFailed.
	rpc.broadcastSyncFn = func(_ context.Context, raw bfttypes.Tx) (*ctypes.ResultBroadcastTx, error) {
		mu.Lock()
		h := raw.Hash()
		seqOnChain = 51
		txs[string(h)] = &ctypes.ResultTx{
			Hash:   h,
			Height: 1835300,
			TxResult: abci.ResponseDeliverTx{
				Error: std.InsufficientCoinsError{},
				Log:   "lockStorageDeposit failed: insufficient coins error",
			},
		}
		mu.Unlock()
		return &ctypes.ResultBroadcastTx{Hash: h}, nil
	}
	rpc.txFn = func(_ context.Context, hash []byte) (*ctypes.ResultTx, error) {
		mu.Lock()
		defer mu.Unlock()
		if r, ok := txs[string(hash)]; ok {
			return r, nil
		}
		return nil, errors.New("tx not found")
	}

	ctx := WithStatusCallback(context.Background(), func(ev StatusEvent) {
		mu.Lock()
		statuses = append(statuses, ev)
		mu.Unlock()
	})
	_, _, _, err := client.CreateTableWithCommit(
		ctx, 0,
		[4]string{"g1a", "g1b", "g1c", "g1d"},
		[4]string{"a1", "a2", "a3", "a4"},
		[4]string{"M1", "M2", "M3", "M4"},
		[4]string{"house", "house", "house", "house"},
		func(_ int) string { return "0000000000000000000000000000000000000000000000000000000000000000" },
	)
	if err == nil || !isInsufficientFundsError(err.Error()) {
		t.Fatalf("expected insufficient coins error, got %v", err)
	}
	if rpc.broadcastCalls != 1 {
		t.Fatalf("insufficient coins must NOT retry; expected 1 broadcast, got %d", rpc.broadcastCalls)
	}
	var sawDepositFail bool
	for _, st := range statuses {
		if st.State == StatusRetrying {
			t.Fatalf("insufficient coins must not emit retrying chain_status: %+v", st)
		}
		if st.State == StatusFailed && strings.Contains(strings.ToLower(st.Message), "deposit") {
			sawDepositFail = true
		}
	}
	if !sawDepositFail {
		t.Fatalf("expected clear deposit StatusFailed event, got %+v", statuses)
	}
}

func TestTryFailoverRPCUsesGETStatusAndStartupBalanceConcurrencyCapped(t *testing.T) {
	var (
		mu         sync.Mutex
		gotMethods []string
		gotPaths   []string
	)

	wrongSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotMethods = append(gotMethods, r.Method)
		gotPaths = append(gotPaths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"","result":{"node_info":{"network":"gnoland-1"},"sync_info":{"latest_block_height":"100"}}}`))
	}))
	defer wrongSrv.Close()

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotMethods = append(gotMethods, r.Method)
		gotPaths = append(gotPaths, r.URL.Path)
		mu.Unlock()
		if r.Method != http.MethodGet || r.URL.Path != "/status" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"","result":{"node_info":{"network":"onyx-1"},"sync_info":{"latest_block_height":"1835600"}}}`))
	}))
	defer okSrv.Close()

	// Build client with nil probeStatusFn so tryFailoverRPC exercises real HTTP GET /status!
	c := newMultiRPCUnitTestClient(t, []rpcEntry{
		{url: "http://127.0.0.1:1", client: &fakeRPC{}},
		{url: wrongSrv.URL, client: &fakeRPC{}},
		{url: okSrv.URL, client: &fakeRPC{}},
	})
	c.probeStatusFn = nil

	if ok := c.tryFailoverRPC(context.Background(), 0, "NextTableID"); !ok {
		t.Fatalf("expected tryFailoverRPC to succeed via GET /status")
	}
	if c.ActiveRPCURL() != okSrv.URL {
		t.Fatalf("expected failover to %s (skipping wrong-chain %s), got %s", okSrv.URL, wrongSrv.URL, c.ActiveRPCURL())
	}
	for i := range gotMethods {
		if gotMethods[i] != http.MethodGet || gotPaths[i] != "/status" {
			t.Fatalf("expected GET /status probe, got %s %s", gotMethods[i], gotPaths[i])
		}
	}

	// Verify checkStartupBalances caps in-flight queries at <= 3 across all 9 wallets.
	var inFlight, maxInFlight atomic.Int32
	balRPC := &fakeRPC{
		abciFn: func(_ context.Context, path string, _ []byte) (*ctypes.ResultABCIQuery, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			inFlight.Add(-1)
			return &ctypes.ResultABCIQuery{
				Response: abci.ResponseQuery{Data: []byte(`"10000000ugnot"`)},
			}, nil
		},
	}
	cBal := newUnitTestClient(t, balRPC)
	cBal.cfg.GnoMinBalanceUgnot = 5_000_000
	for i := 2; i <= 8; i++ {
		cBal.agents[fmt.Sprintf("agent%d", i)] = &signerQueue{
			role: fmt.Sprintf("agent%d", i),
			addr: cBal.dealer.addr,
		}
	}
	if err := cBal.checkStartupBalances(context.Background()); err != nil {
		t.Fatalf("checkStartupBalances failed: %v", err)
	}
	if got := maxInFlight.Load(); got > 3 {
		t.Fatalf("expected startup balance concurrency <= 3, saw peak %d", got)
	}
}
