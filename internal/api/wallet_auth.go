package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/sdk/bank"
	"github.com/gnolang/gno/tm2/pkg/std"
)

const (
	walletAuthPurpose       = "auth/SignIn"
	walletChallengeTTL      = 5 * time.Minute
	walletSessionTTL        = 7 * 24 * time.Hour
	maxWalletChallenges     = 10000
	maxWalletAuthReqPerHr   = 60
	adenaSecp256k1TypeURL   = "/tm.PubKeySecp256k1"
	adenaArbitraryMsgType   = "sign/MsgSignData"
)

// secp256k1HalfOrder matches TM2 / Cosmos / Adena low-S canonical signature enforcement.
var secp256k1HalfOrder = func() *big.Int {
	n, ok := new(big.Int).SetString("7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0", 16)
	if !ok {
		panic("invalid secp256k1 half order constant")
	}
	return n
}()

type walletChallenge struct {
	Nonce     string
	Address   string
	Origin    string
	Purpose   string
	Message   string
	ExpiresAt time.Time
}

type walletChallengeStore struct {
	mu    sync.Mutex
	items map[string]walletChallenge
}

func (cs *walletChallengeStore) put(ch walletChallenge) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.items == nil {
		cs.items = make(map[string]walletChallenge)
	}
	now := time.Now()
	if len(cs.items) >= maxWalletChallenges {
		for k, v := range cs.items {
			if !now.Before(v.ExpiresAt) {
				delete(cs.items, k)
			}
		}
	}
	if len(cs.items) >= maxWalletChallenges {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range cs.items {
			if oldestKey == "" || v.ExpiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.ExpiresAt
			}
		}
		if oldestKey != "" {
			delete(cs.items, oldestKey)
		}
	}
	cs.items[ch.Nonce] = ch
}

// consume atomically removes and returns a challenge so each nonce is strictly single-use.
func (cs *walletChallengeStore) consume(nonce string) (walletChallenge, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.items == nil {
		return walletChallenge{}, false
	}
	ch, ok := cs.items[nonce]
	if ok {
		delete(cs.items, nonce)
	}
	return ch, ok
}

// canonicalArbitraryFee matches Adena's ADR-036 sign-data fee (`{"amount":[],"gas":"0"}`).
type canonicalArbitraryFee struct {
	Amount []any  `json:"amount"`
	Gas    string `json:"gas"`
}

// canonicalArbitraryMsgValue keeps fields in strict alphabetical order (`data`, `origin`, `purpose`, `signer`).
type canonicalArbitraryMsgValue struct {
	Data    string `json:"data"`
	Origin  string `json:"origin"`
	Purpose string `json:"purpose"`
	Signer  string `json:"signer"`
}

type canonicalArbitraryMsg struct {
	Type  string                     `json:"type"`
	Value canonicalArbitraryMsgValue `json:"value"`
}

// canonicalArbitrarySignDoc keeps top-level keys in strict alphabetical order matching
// Adena's `getArbitraryMessageSignBytes` (`encodeCharacterSet(sortedJsonStringify(doc))`).
type canonicalArbitrarySignDoc struct {
	AccountNumber string                  `json:"account_number"`
	ChainID       string                  `json:"chain_id"`
	Fee           canonicalArbitraryFee   `json:"fee"`
	Memo          string                  `json:"memo"`
	Msgs          []canonicalArbitraryMsg `json:"msgs"`
	Sequence      string                  `json:"sequence"`
}

// BuildAdenaArbitrarySignBytes constructs the exact UTF-8 JSON bytes signed by
// Adena's `window.adena.SignArbitrary` (`makeArbitraryMessageDoc` + `sortedJsonStringify`).
func BuildAdenaArbitrarySignBytes(chainID, signer, data, origin, purpose string) ([]byte, error) {
	doc := canonicalArbitrarySignDoc{
		AccountNumber: "0",
		ChainID:       chainID,
		Fee: canonicalArbitraryFee{
			Amount: []any{},
			Gas:    "0",
		},
		Memo: "",
		Msgs: []canonicalArbitraryMsg{
			{
				Type: adenaArbitraryMsgType,
				Value: canonicalArbitraryMsgValue{
					Data:    data,
					Origin:  origin,
					Purpose: purpose,
					Signer:  signer,
				},
			},
		},
		Sequence: "0",
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return std.MustSortJSON(raw), nil
}

func isLowSSignature(sig []byte) bool {
	if len(sig) != 64 {
		return false
	}
	s := new(big.Int).SetBytes(sig[32:64])
	if s.Sign() <= 0 {
		return false
	}
	return s.Cmp(secp256k1HalfOrder) <= 0
}

func validateGnoAddress(addr string) (crypto.Address, error) {
	clean := strings.TrimSpace(addr)
	if !strings.HasPrefix(clean, "g1") || len(clean) < 30 || len(clean) > 90 {
		return crypto.Address{}, errors.New("valid Gno.land g1 address is required")
	}
	parsed, err := crypto.AddressFromBech32(clean)
	if err != nil {
		return crypto.Address{}, errors.New("invalid Gno.land Bech32 address")
	}
	if parsed.String() != clean {
		return crypto.Address{}, errors.New("address must be canonical lowercase Bech32")
	}
	return parsed, nil
}

func normalizeOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	if (scheme == "http" && strings.HasSuffix(host, ":80")) || (scheme == "https" && strings.HasSuffix(host, ":443")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	return scheme + "://" + host
}

func (s *Server) requestOrigin(r *http.Request) string {
	if origin := normalizeOrigin(r.Header.Get("Origin")); origin != "" && s.isAllowedOrigin(r, origin) {
		return origin
	}
	if origin := normalizeOrigin(s.cfg.PublicBaseURL); origin != "" {
		return origin
	}
	if r.Host != "" {
		scheme := "http"
		if s.isHTTPS() || r.TLS != nil {
			scheme = "https"
		}
		return normalizeOrigin(scheme + "://" + r.Host)
	}
	return ""
}

// VerifyAdenaArbitraryProof cryptographically validates an Adena `SignArbitrary` proof against
// the server's expected signer address, challenge message, origin, and purpose.
func VerifyAdenaArbitraryProof(
	expectedSigner, expectedData, expectedOrigin, expectedPurpose string,
	signedRaw json.RawMessage,
	pubKeyTypeURL, pubKeyBase64, sigBase64 string,
) error {
	if strings.TrimSpace(pubKeyTypeURL) != adenaSecp256k1TypeURL {
		return fmt.Errorf("unsupported public key type %q", pubKeyTypeURL)
	}
	pubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubKeyBase64))
	if err != nil || len(pubBytes) != secp256k1.PubKeySecp256k1Size {
		return errors.New("invalid 33-byte compressed secp256k1 public key")
	}
	var pub secp256k1.PubKeySecp256k1
	copy(pub[:], pubBytes)
	if pub.Address().String() != expectedSigner {
		return errors.New("public key does not match claimed wallet address")
	}

	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigBase64))
	if err != nil || len(sigBytes) != 64 {
		return errors.New("invalid 64-byte secp256k1 signature")
	}
	if !isLowSSignature(sigBytes) {
		return errors.New("signature is not in canonical low-S form")
	}

	var signedDoc struct {
		ChainID string `json:"chain_id"`
	}
	if len(signedRaw) == 0 || json.Unmarshal(signedRaw, &signedDoc) != nil {
		return errors.New("signed payload is missing or malformed")
	}
	chainID := strings.TrimSpace(signedDoc.ChainID)
	if chainID == "" || len(chainID) > 64 {
		return errors.New("signed payload missing valid chain_id")
	}

	expectedBytes, err := BuildAdenaArbitrarySignBytes(chainID, expectedSigner, expectedData, expectedOrigin, expectedPurpose)
	if err != nil {
		return fmt.Errorf("build canonical sign doc: %w", err)
	}
	// Verify the client-echoed `signed` document matches our canonical server-built document byte-for-byte.
	var compactBuf bytes.Buffer
	if err := json.Compact(&compactBuf, signedRaw); err != nil {
		return errors.New("invalid signed JSON payload")
	}
	if !bytes.Equal(std.MustSortJSON(compactBuf.Bytes()), expectedBytes) {
		return errors.New("signed document does not match expected authentication challenge")
	}
	if !pub.VerifyBytes(expectedBytes, sigBytes) {
		return errors.New("invalid wallet signature")
	}
	return nil
}

// VerifyAdenaSignTxProof validates an offline-signed (never broadcast) zero-value self-send
// transaction produced by older Adena extension versions via `window.adena.SignTx`.
func VerifyAdenaSignTxProof(
	expectedSigner, expectedMemo, encodedTxBase64, chainID string,
	accountNumber, sequence uint64,
) error {
	expectedAddr, err := validateGnoAddress(expectedSigner)
	if err != nil {
		return err
	}
	cid := strings.TrimSpace(chainID)
	if cid == "" || len(cid) > 64 {
		return errors.New("chainId is required for transaction signature verification")
	}
	txBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encodedTxBase64))
	if err != nil || len(txBytes) == 0 || len(txBytes) > 16384 {
		return errors.New("invalid encodedTransaction")
	}
	var tx std.Tx
	if err := amino.Unmarshal(txBytes, &tx); err != nil {
		return errors.New("failed to decode signed Gno transaction")
	}
	if tx.Memo != expectedMemo {
		return errors.New("signed transaction memo does not match authentication challenge")
	}
	if len(tx.Msgs) != 1 {
		return errors.New("signed authentication transaction must contain exactly one message")
	}
	sendMsg, ok := tx.Msgs[0].(bank.MsgSend)
	if !ok {
		return errors.New("signed authentication transaction must use a zero-value bank.MsgSend")
	}
	if sendMsg.FromAddress != expectedAddr || sendMsg.ToAddress != expectedAddr || len(sendMsg.Amount) != 0 {
		return errors.New("signed authentication message must be a zero-value self-transfer")
	}
	if len(tx.Signatures) != 1 {
		return errors.New("signed transaction must contain exactly one signature")
	}
	sig := tx.Signatures[0]
	pub, ok := sig.PubKey.(secp256k1.PubKeySecp256k1)
	if !ok {
		return errors.New("unsupported transaction signature public key type")
	}
	if pub.Address() != expectedAddr {
		return errors.New("transaction signer does not match claimed wallet address")
	}
	if !isLowSSignature(sig.Signature) {
		return errors.New("transaction signature is not in canonical low-S form")
	}
	rendering, err := std.VerifySignaturePayload(pub, tx.SignDoc(cid, accountNumber, sequence), sig.Signature)
	if err != nil || rendering == std.PayloadRenderingNone {
		return errors.New("invalid transaction signature")
	}
	return nil
}

// authenticatedWallet resolves the verified Gno.land g1 address bound to the current
// signed imposter_inn_sid session cookie, or returns "" if unauthenticated.
func (s *Server) authenticatedWallet(r *http.Request) string {
	if s.store == nil {
		return ""
	}
	sid := s.readVisitorID(r)
	if sid == "" {
		return ""
	}
	addr, err := s.store.GetWalletSession(r.Context(), sid)
	if err != nil {
		return ""
	}
	return addr
}

func (s *Server) migrateWalletSession(ctx context.Context, oldSID, newSID string) {
	if s.store == nil || oldSID == "" || newSID == "" || oldSID == newSID {
		return
	}
	addr, err := s.store.GetWalletSession(ctx, oldSID)
	if err != nil || addr == "" {
		return
	}
	if err := s.store.UpsertWalletSession(ctx, newSID, addr, walletSessionTTL); err == nil {
		_ = s.store.DeleteWalletSession(ctx, oldSID)
	}
}

// POST /api/auth/wallet/challenge
func (s *Server) handleWalletChallenge(w http.ResponseWriter, r *http.Request) {
	sid := s.readVisitorID(r)
	if !s.verifyCSRF(r, sid) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid session token; refresh and retry"})
		return
	}
	if !s.walletAuthLimiter.allow(s.hashClientIP(r), maxWalletAuthReqPerHr, time.Hour) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many wallet sign-in attempts. Please wait a minute."})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	addr, err := validateGnoAddress(body.Address)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	origin := s.requestOrigin(r)
	if origin == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "could not determine application origin"})
		return
	}

	nonce := randomHex128()
	exp := time.Now().UTC().Add(walletChallengeTTL)
	// Single-line ASCII message (no '\n') so both browser Adena and Ledger-backed Adena sign cleanly.
	msg := fmt.Sprintf(
		"Imposter Inn Sign-In | addr=%s | nonce=%s | origin=%s | exp=%s",
		addr.String(), nonce, origin, exp.Format(time.RFC3339),
	)

	s.walletChallenges.put(walletChallenge{
		Nonce:     nonce,
		Address:   addr.String(),
		Origin:    origin,
		Purpose:   walletAuthPurpose,
		Message:   msg,
		ExpiresAt: exp,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"nonce":     nonce,
		"message":   msg,
		"purpose":   walletAuthPurpose,
		"origin":    origin,
		"chainId":   s.cfg.GnoChainID,
		"expiresAt": exp.Unix(),
	})
}

// POST /api/auth/wallet/verify
func (s *Server) handleWalletVerify(w http.ResponseWriter, r *http.Request) {
	existingSID := s.readVisitorID(r)
	if !s.verifyCSRF(r, existingSID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid session token; refresh and retry"})
		return
	}
	if s.store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "player session storage is unavailable"})
		return
	}
	if !s.walletAuthLimiter.allow(s.hashClientIP(r), maxWalletAuthReqPerHr, time.Hour) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many wallet sign-in attempts. Please wait a minute."})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 24<<10)
	var body struct {
		Nonce   string `json:"nonce"`
		Address string `json:"address"`
		Mode    string `json:"mode"` // "arbitrary" (default) | "tx"

		// Adena SignArbitrary proof
		Signed    json.RawMessage `json:"signed"`
		Signature struct {
			PubKey struct {
				TypeURL string `json:"typeUrl"`
				Value   string `json:"value"`
			} `json:"pubKey"`
			Signature string `json:"signature"`
		} `json:"signature"`

		// Adena SignTx fallback proof (offline only, never broadcast)
		EncodedTransaction string `json:"encodedTransaction"`
		ChainID            string `json:"chainId"`
		AccountNumber      string `json:"accountNumber"`
		Sequence           string `json:"sequence"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}

	nonce := strings.TrimSpace(body.Nonce)
	if nonce == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "nonce is required"})
		return
	}
	ch, ok := s.walletChallenges.consume(nonce)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign-in challenge expired or already used; please sign in again"})
		return
	}
	if !time.Now().UTC().Before(ch.ExpiresAt) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "sign-in challenge expired; please sign in again"})
		return
	}
	addrClean := strings.TrimSpace(body.Address)
	if subtle.ConstantTimeCompare([]byte(addrClean), []byte(ch.Address)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "wallet address does not match issued challenge"})
		return
	}

	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "arbitrary"
	}
	switch mode {
	case "arbitrary":
		if err := VerifyAdenaArbitraryProof(
			ch.Address, ch.Message, ch.Origin, ch.Purpose,
			body.Signed,
			body.Signature.PubKey.TypeURL, body.Signature.PubKey.Value, body.Signature.Signature,
		); err != nil {
			s.logger.Warn("adena arbitrary signature rejected", "addr", ch.Address, "err", err)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Wallet signature verification failed."})
			return
		}
	case "tx":
		accNum, _ := strconv.ParseUint(strings.TrimSpace(body.AccountNumber), 10, 64)
		seq, _ := strconv.ParseUint(strings.TrimSpace(body.Sequence), 10, 64)
		if err := VerifyAdenaSignTxProof(
			ch.Address, ch.Message, body.EncodedTransaction, body.ChainID, accNum, seq,
		); err != nil {
			s.logger.Warn("adena signTx signature rejected", "addr", ch.Address, "err", err)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Wallet signature verification failed."})
			return
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported verification mode"})
		return
	}

	// Rotate session ID on authentication to prevent session fixation, then bind wallet address.
	newSID := randomHex128()
	if existingSID != "" {
		_ = s.store.DeleteWalletSession(r.Context(), existingSID)
	}
	if err := s.store.UpsertWalletSession(r.Context(), newSID, ch.Address, walletSessionTTL); err != nil {
		s.logger.Warn("persist wallet session failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to establish authenticated session"})
		return
	}
	s.setSessionCookie(w, r, newSID)

	configs, err := s.store.ListPlayerBYOKConfigs(r.Context(), ch.Address)
	if err != nil {
		configs = nil
	}
	seatPrefs, err := s.store.GetPlayerSeatPrefs(r.Context(), ch.Address)
	if err != nil {
		seatPrefs = nil
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"walletAddress": ch.Address,
		"csrfToken":     s.csrfTokenFor(newSID),
		"byokConfigs":   configs,
		"seatPrefs":     seatPrefs,
	})
}

// POST /api/auth/wallet/logout
func (s *Server) handleWalletLogout(w http.ResponseWriter, r *http.Request) {
	existingSID := s.readVisitorID(r)
	if !s.verifyCSRF(r, existingSID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid session token; refresh and retry"})
		return
	}
	if s.store != nil && existingSID != "" {
		_ = s.store.DeleteWalletSession(r.Context(), existingSID)
	}
	newSID := randomHex128()
	s.setSessionCookie(w, r, newSID)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": false,
		"walletAddress": "",
		"csrfToken":     s.csrfTokenFor(newSID),
	})
}
