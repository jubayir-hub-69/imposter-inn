package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/sdk/bank"
	"github.com/gnolang/gno/tm2/pkg/std"

	"imposter-inn/internal/store"
)

func signAdenaArbitraryForTest(t *testing.T, priv secp256k1.PrivKeySecp256k1, chainID, signer, data, origin, purpose string) (json.RawMessage, string, string) {
	t.Helper()
	signBytes, err := BuildAdenaArbitrarySignBytes(chainID, signer, data, origin, purpose)
	if err != nil {
		t.Fatalf("BuildAdenaArbitrarySignBytes: %v", err)
	}
	sig, err := priv.Sign(signBytes)
	if err != nil {
		t.Fatalf("priv.Sign: %v", err)
	}
	pub := priv.PubKey().(secp256k1.PubKeySecp256k1)
	return json.RawMessage(signBytes), base64.StdEncoding.EncodeToString(pub[:]), base64.StdEncoding.EncodeToString(sig)
}

func doJSONWithSession(t *testing.T, handler http.Handler, method, path string, body any, cookies []*http.Cookie, csrf string, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:45678"
	req.Host = "127.0.0.1:8080"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func mergeCookies(prev []*http.Cookie, resp *httptest.ResponseRecorder) []*http.Cookie {
	byName := make(map[string]*http.Cookie)
	for _, c := range prev {
		byName[c.Name] = c
	}
	for _, c := range resp.Result().Cookies() {
		byName[c.Name] = c
	}
	out := make([]*http.Cookie, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	return out
}

func TestAdenaWalletAuthAndEncryptedBYOKPersistence(t *testing.T) {
	srv, _, _ := newTestServer(t, 0)
	srv.cfg.PublicBaseURL = "http://127.0.0.1:8080"
	srv.cfg.AllowedOrigin = "http://127.0.0.1:8080"
	origin := "http://127.0.0.1:8080"

	// Unauthenticated visitor cannot access BYOK configs.
	unauth := doJSONWithSession(t, srv.Handler(), http.MethodGet, "/api/byok/configs", nil, nil, "", origin)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated GET /api/byok/configs, got %d: %s", unauth.Code, unauth.Body.String())
	}

	// Bootstrap anonymous session & CSRF token via GET /api/config.
	cfgRec := doJSONWithSession(t, srv.Handler(), http.MethodGet, "/api/config", nil, nil, "", origin)
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("GET /api/config failed: %d", cfgRec.Code)
	}
	var cfgBody struct {
		CSRFToken  string `json:"csrfToken"`
		WalletAuth struct {
			Provider      string `json:"provider"`
			Authenticated bool   `json:"authenticated"`
			WalletAddress string `json:"walletAddress"`
		} `json:"walletAuth"`
	}
	if err := json.Unmarshal(cfgRec.Body.Bytes(), &cfgBody); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if cfgBody.WalletAuth.Authenticated || cfgBody.WalletAuth.Provider != "adena" {
		t.Fatalf("unexpected initial walletAuth: %+v", cfgBody.WalletAuth)
	}
	cookiesA := mergeCookies(nil, cfgRec)
	csrfA := cfgBody.CSRFToken

	// Generate real secp256k1 keypair for Wallet A (Adena signer).
	privA := secp256k1.GenPrivKey()
	addrA := privA.PubKey().Address().String()

	// Step 1: Request challenge nonce.
	chRec := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/challenge", map[string]any{
		"address": addrA,
	}, cookiesA, csrfA, origin)
	if chRec.Code != http.StatusOK {
		t.Fatalf("challenge failed: %d %s", chRec.Code, chRec.Body.String())
	}
	var chBody struct {
		Nonce   string `json:"nonce"`
		Message string `json:"message"`
		Purpose string `json:"purpose"`
		Origin  string `json:"origin"`
		ChainID string `json:"chainId"`
	}
	if err := json.Unmarshal(chRec.Body.Bytes(), &chBody); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	if strings.Contains(chBody.Message, "\n") {
		t.Fatalf("challenge message must be single-line for Ledger compatibility: %q", chBody.Message)
	}

	// Step 2: Sign exact Adena SignArbitrary canonical document.
	signedRaw, pubB64, sigB64 := signAdenaArbitraryForTest(t, privA, chBody.ChainID, addrA, chBody.Message, chBody.Origin, chBody.Purpose)

	// Tampered signature must fail (and consume nonce!).
	badSigBytes, _ := base64.StdEncoding.DecodeString(sigB64)
	badSigBytes[0] ^= 0xff
	badVerify := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/verify", map[string]any{
		"nonce":   chBody.Nonce,
		"address": addrA,
		"mode":    "arbitrary",
		"signed":  signedRaw,
		"signature": map[string]any{
			"pubKey":    map[string]any{"typeUrl": adenaSecp256k1TypeURL, "value": pubB64},
			"signature": base64.StdEncoding.EncodeToString(badSigBytes),
		},
	}, cookiesA, csrfA, origin)
	if badVerify.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on tampered signature, got %d", badVerify.Code)
	}

	// Replaying the consumed nonce with the REAL signature must also fail!
	replayVerify := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/verify", map[string]any{
		"nonce":   chBody.Nonce,
		"address": addrA,
		"mode":    "arbitrary",
		"signed":  signedRaw,
		"signature": map[string]any{
			"pubKey":    map[string]any{"typeUrl": adenaSecp256k1TypeURL, "value": pubB64},
			"signature": sigB64,
		},
	}, cookiesA, csrfA, origin)
	if replayVerify.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed nonce, got %d", replayVerify.Code)
	}

	// Fresh challenge -> valid signature succeeds!
	chRec2 := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/challenge", map[string]any{
		"address": addrA,
	}, cookiesA, csrfA, origin)
	if err := json.Unmarshal(chRec2.Body.Bytes(), &chBody); err != nil {
		t.Fatalf("decode challenge 2: %v", err)
	}
	signedRaw, pubB64, sigB64 = signAdenaArbitraryForTest(t, privA, chBody.ChainID, addrA, chBody.Message, chBody.Origin, chBody.Purpose)

	verifyRec := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/verify", map[string]any{
		"nonce":   chBody.Nonce,
		"address": addrA,
		"mode":    "arbitrary",
		"signed":  signedRaw,
		"signature": map[string]any{
			"pubKey":    map[string]any{"typeUrl": adenaSecp256k1TypeURL, "value": pubB64},
			"signature": sigB64,
		},
	}, cookiesA, csrfA, origin)
	if verifyRec.Code != http.StatusOK {
		t.Fatalf("valid Adena verify failed: %d %s", verifyRec.Code, verifyRec.Body.String())
	}
	var verifyBody struct {
		Authenticated bool   `json:"authenticated"`
		WalletAddress string `json:"walletAddress"`
		CSRFToken     string `json:"csrfToken"`
	}
	if err := json.Unmarshal(verifyRec.Body.Bytes(), &verifyBody); err != nil {
		t.Fatalf("decode verify response: %v", err)
	}
	if !verifyBody.Authenticated || verifyBody.WalletAddress != addrA || verifyBody.CSRFToken == "" {
		t.Fatalf("unexpected verify response: %+v", verifyBody)
	}
	cookiesA = mergeCookies(cookiesA, verifyRec)
	csrfA = verifyBody.CSRFToken

	// Refresh check: GET /api/config returns authenticated wallet.
	cfgAfter := doJSONWithSession(t, srv.Handler(), http.MethodGet, "/api/config", nil, cookiesA, "", origin)
	if err := json.Unmarshal(cfgAfter.Body.Bytes(), &cfgBody); err != nil {
		t.Fatalf("decode config after login: %v", err)
	}
	if !cfgBody.WalletAuth.Authenticated || cfgBody.WalletAuth.WalletAddress != addrA {
		t.Fatalf("expected authenticated wallet after refresh, got %+v", cfgBody.WalletAuth)
	}

	// Unvalidated custom model must be rejected before saving.
	rawSecretKey := "sk-secret-player-a-live-987654"
	rejectCustom := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/byok/configs", map[string]any{
		"provider":        "openai",
		"modelId":         "custom/my-finetune",
		"apiKey":          rawSecretKey,
		"customModel":     true,
		"customValidated": false,
	}, cookiesA, csrfA, origin)
	if rejectCustom.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unvalidated custom model, got %d", rejectCustom.Code)
	}

	// Save valid BYOK config (preset or validated custom).
	saveRec := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/byok/configs", map[string]any{
		"label":           "Player A OpenAI",
		"provider":        "openai",
		"modelId":         "gpt-5-mini",
		"modelLabel":      "GPT-5 Mini",
		"apiKey":          rawSecretKey,
		"customModel":     false,
		"customValidated": true,
	}, cookiesA, csrfA, origin)
	if saveRec.Code != http.StatusCreated {
		t.Fatalf("save BYOK config failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	if strings.Contains(saveRec.Body.String(), rawSecretKey) {
		t.Fatalf("CRITICAL: API response echoed plaintext API key!")
	}
	var saveResp struct {
		Config store.PlayerBYOKConfig `json:"config"`
	}
	if err := json.Unmarshal(saveRec.Body.Bytes(), &saveResp); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	if saveResp.Config.ID == "" || saveResp.Config.KeyHint != "...7654" {
		t.Fatalf("unexpected saved config metadata: %+v", saveResp.Config)
	}

	// Save 4-seat layout referencing the saved BYOK config.
	seatPrefRec := doJSONWithSession(t, srv.Handler(), http.MethodPut, "/api/byok/seats", map[string]any{
		"seats": []map[string]any{
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "house", "agentId": "groq-gpt-oss-120b"},
			{"source": "house", "agentId": "groq-qwen-38-27b"},
			{"source": "house", "agentId": "groq-gpt-oss-20b"},
		},
	}, cookiesA, csrfA, origin)
	if seatPrefRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/byok/seats failed: %d %s", seatPrefRec.Code, seatPrefRec.Body.String())
	}

	// Authenticate a second wallet B and prove strict cross-wallet isolation!
	privB := secp256k1.GenPrivKey()
	addrB := privB.PubKey().Address().String()
	cfgB := doJSONWithSession(t, srv.Handler(), http.MethodGet, "/api/config", nil, nil, "", origin)
	var cfgBBody struct{ CSRFToken string `json:"csrfToken"` }
	_ = json.Unmarshal(cfgB.Body.Bytes(), &cfgBBody)
	cookiesB := mergeCookies(nil, cfgB)
	csrfB := cfgBBody.CSRFToken

	chBRec := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/challenge", map[string]any{"address": addrB}, cookiesB, csrfB, origin)
	_ = json.Unmarshal(chBRec.Body.Bytes(), &chBody)
	sB, pB, sigB := signAdenaArbitraryForTest(t, privB, chBody.ChainID, addrB, chBody.Message, chBody.Origin, chBody.Purpose)
	verB := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/verify", map[string]any{
		"nonce": chBody.Nonce, "address": addrB, "mode": "arbitrary", "signed": sB,
		"signature": map[string]any{"pubKey": map[string]any{"typeUrl": adenaSecp256k1TypeURL, "value": pB}, "signature": sigB},
	}, cookiesB, csrfB, origin)
	if verB.Code != http.StatusOK {
		t.Fatalf("wallet B verify failed: %d %s", verB.Code, verB.Body.String())
	}
	_ = json.Unmarshal(verB.Body.Bytes(), &verifyBody)
	cookiesB = mergeCookies(cookiesB, verB)
	csrfB = verifyBody.CSRFToken

	// Wallet B cannot delete or use Wallet A's saved BYOK config in /api/matches!
	delByB := doJSONWithSession(t, srv.Handler(), http.MethodDelete, "/api/byok/configs/"+saveResp.Config.ID, nil, cookiesB, csrfB, origin)
	if delByB.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting wallet A config as wallet B, got %d", delByB.Code)
	}
	matchByB := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/matches", map[string]any{
		"mode": "knowing",
		"seats": []map[string]any{
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
		},
	}, cookiesB, csrfB, origin)
	if matchByB.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 using wallet A config from wallet B, got %d: %s", matchByB.Code, matchByB.Body.String())
	}

	// Wallet A CAN deal a match referencing byokConfigId with NO plaintext apiKey sent from browser!
	matchByA := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/matches", map[string]any{
		"mode": "knowing",
		"seats": []map[string]any{
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
			{"source": "byok", "byokConfigId": saveResp.Config.ID},
		},
	}, cookiesA, csrfA, origin)
	if matchByA.Code != http.StatusCreated {
		t.Fatalf("expected 201 dealing with saved byokConfigId, got %d: %s", matchByA.Code, matchByA.Body.String())
	}
	var matchResp struct {
		MatchID   string `json:"matchId"`
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(matchByA.Body.Bytes(), &matchResp)
	cookiesA = mergeCookies(cookiesA, matchByA)
	csrfA = matchResp.CSRFToken

	// Dealing rotated the session cookie — verify Wallet A is STILL authenticated!
	listAfterDeal := doJSONWithSession(t, srv.Handler(), http.MethodGet, "/api/byok/configs", nil, cookiesA, "", origin)
	if listAfterDeal.Code != http.StatusOK {
		t.Fatalf("expected wallet session preserved after match creation rotation, got %d: %s", listAfterDeal.Code, listAfterDeal.Body.String())
	}
	if strings.Contains(listAfterDeal.Body.String(), rawSecretKey) {
		t.Fatalf("CRITICAL: GET /api/byok/configs leaked plaintext API key!")
	}

	// Logout invalidates session, and reconnecting Adena restores saved BYOK configs & seatPrefs!
	logoutRec := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/logout", nil, cookiesA, csrfA, origin)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout failed: %d", logoutRec.Code)
	}
	var logoutBody struct{ CSRFToken string `json:"csrfToken"` }
	_ = json.Unmarshal(logoutRec.Body.Bytes(), &logoutBody)
	cookiesA = mergeCookies(cookiesA, logoutRec)
	csrfA = logoutBody.CSRFToken

	afterLogout := doJSONWithSession(t, srv.Handler(), http.MethodGet, "/api/byok/configs", nil, cookiesA, "", origin)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterLogout.Code)
	}

	// Reconnect Wallet A -> configs and seatPrefs immediately restored!
	chRe := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/challenge", map[string]any{"address": addrA}, cookiesA, csrfA, origin)
	_ = json.Unmarshal(chRe.Body.Bytes(), &chBody)
	sRe, pRe, sigRe := signAdenaArbitraryForTest(t, privA, chBody.ChainID, addrA, chBody.Message, chBody.Origin, chBody.Purpose)
	verRe := doJSONWithSession(t, srv.Handler(), http.MethodPost, "/api/auth/wallet/verify", map[string]any{
		"nonce": chBody.Nonce, "address": addrA, "mode": "arbitrary", "signed": sRe,
		"signature": map[string]any{"pubKey": map[string]any{"typeUrl": adenaSecp256k1TypeURL, "value": pRe}, "signature": sigRe},
	}, cookiesA, csrfA, origin)
	if verRe.Code != http.StatusOK {
		t.Fatalf("reconnect verify failed: %d %s", verRe.Code, verRe.Body.String())
	}
	var reconnectResp struct {
		Authenticated bool                     `json:"authenticated"`
		BYOKConfigs   []store.PlayerBYOKConfig `json:"byokConfigs"`
		SeatPrefs     []store.PlayerSeatPref   `json:"seatPrefs"`
	}
	_ = json.Unmarshal(verRe.Body.Bytes(), &reconnectResp)
	if !reconnectResp.Authenticated || len(reconnectResp.BYOKConfigs) != 1 || reconnectResp.BYOKConfigs[0].ID != saveResp.Config.ID {
		t.Fatalf("expected saved BYOK config restored on reconnect: %+v", reconnectResp)
	}
	if len(reconnectResp.SeatPrefs) != 4 || reconnectResp.SeatPrefs[0].BYOKConfigID != saveResp.Config.ID {
		t.Fatalf("expected seat prefs restored on reconnect: %+v", reconnectResp.SeatPrefs)
	}
}

func TestVerifyAdenaSignTxFallbackAndLowSCheck(t *testing.T) {
	priv := secp256k1.GenPrivKey()
	pub := priv.PubKey().(secp256k1.PubKeySecp256k1)
	addr := pub.Address()
	memo := "Imposter Inn Sign-In | addr=" + addr.String() + " | nonce=abc123 | origin=http://127.0.0.1:8080 | exp=2026-12-14T15:00:00Z"

	// Build zero-value self-send offline auth tx (never broadcast; 0ugnot satisfies Adena's non-empty amount string check).
	tx := std.Tx{
		Msgs: []std.Msg{
			bank.MsgSend{
				FromAddress: addr,
				ToAddress:   addr,
				Amount:      std.NewCoins(std.NewCoin("ugnot", 0)),
			},
		},
		Fee:  std.NewFee(1, std.NewCoin("ugnot", 1)),
		Memo: memo,
	}
	signBytes, err := tx.GetSignBytes("onyx-1", 0, 0)
	if err != nil {
		t.Fatalf("GetSignBytes: %v", err)
	}
	sig, err := priv.Sign(signBytes)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	tx.Signatures = []std.Signature{{PubKey: pub, Signature: sig}}

	encoded, err := amino.Marshal(tx)
	if err != nil {
		t.Fatalf("amino.Marshal: %v", err)
	}
	b64 := base64.StdEncoding.EncodeToString(encoded)

	if err := VerifyAdenaSignTxProof(addr.String(), memo, b64, "onyx-1", 0, 0); err != nil {
		t.Fatalf("VerifyAdenaSignTxProof valid tx failed: %v", err)
	}
	// Wrong memo must fail.
	if err := VerifyAdenaSignTxProof(addr.String(), memo+"-tampered", b64, "onyx-1", 0, 0); err == nil {
		t.Fatalf("expected error on mismatched memo")
	}
	// Non-zero transfer amount must fail.
	txNonZero := tx
	txNonZero.Msgs = []std.Msg{bank.MsgSend{FromAddress: addr, ToAddress: addr, Amount: std.NewCoins(std.NewCoin("ugnot", 1))}}
	rawNZ, _ := amino.Marshal(txNonZero)
	if err := VerifyAdenaSignTxProof(addr.String(), memo, base64.StdEncoding.EncodeToString(rawNZ), "onyx-1", 0, 0); err == nil {
		t.Fatalf("expected error on non-zero MsgSend")
	}

	// High-S signature check: construct s = halfOrder + 1 and assert isLowSSignature rejects it.
	highS := new(big.Int).Add(secp256k1HalfOrder, big.NewInt(1))
	badSig := make([]byte, 64)
	copy(badSig[:32], sig[:32])
	highS.FillBytes(badSig[32:64])
	if isLowSSignature(badSig) {
		t.Fatalf("expected high-S signature to be rejected")
	}
}
