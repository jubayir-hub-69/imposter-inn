package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBYOKCipherRoundTripAndAADIsolation(t *testing.T) {
	cipher, err := NewBYOKCipher([]byte("test-session-secret-0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewBYOKCipher: %v", err)
	}
	walletA := "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5"
	walletB := "g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp"
	secretKey := "sk-live-secret-api-key-9876543210"

	ct, err := cipher.Encrypt(walletA, "openai", "cfg-1", secretKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if strings.Contains(ct, secretKey) || strings.Contains(ct, "9876543210") {
		t.Fatalf("ciphertext leaked plaintext material")
	}

	got, err := cipher.Decrypt(walletA, "openai", "cfg-1", ct)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if got != secretKey {
		t.Fatalf("decrypted mismatch: got %q", got)
	}

	// Cross-wallet transplant MUST fail GCM authentication.
	if _, err := cipher.Decrypt(walletB, "openai", "cfg-1", ct); err == nil {
		t.Fatalf("expected error decrypting with wrong wallet address")
	}
	// Cross-provider transplant MUST fail GCM authentication.
	if _, err := cipher.Decrypt(walletA, "groq", "cfg-1", ct); err == nil {
		t.Fatalf("expected error decrypting with wrong provider")
	}
	// Cross-config-ID transplant MUST fail GCM authentication.
	if _, err := cipher.Decrypt(walletA, "openai", "cfg-2", ct); err == nil {
		t.Fatalf("expected error decrypting with wrong config id")
	}

	if hint := MaskAPIKey(secretKey); hint != "...3210" {
		t.Fatalf("unexpected mask: %q", hint)
	}
	if hint := MaskAPIKey("short"); hint != "****" {
		t.Fatalf("unexpected short mask: %q", hint)
	}
}

func TestWalletSessionsAndPlayerBYOKPersistence(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	walletA := "g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5"
	walletB := "g17y5g2dh5vht0smrpjjdx4ancu4p7853s9g63qp"

	if err := st.UpsertWalletSession(ctx, "sid-1", walletA, time.Hour); err != nil {
		t.Fatalf("UpsertWalletSession: %v", err)
	}
	gotAddr, err := st.GetWalletSession(ctx, "sid-1")
	if err != nil || gotAddr != walletA {
		t.Fatalf("GetWalletSession got %q, err=%v", gotAddr, err)
	}

	cipher, _ := NewBYOKCipher([]byte("another-secret-key-for-testing-123456"))
	ct, err := cipher.Encrypt(walletA, "claude", "cfg-claude-1", "sk-ant-secret-abcd")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	rec := PlayerBYOKConfigRecord{
		PlayerBYOKConfig: PlayerBYOKConfig{
			ID:              "cfg-claude-1",
			Label:           "My Claude Seat",
			Provider:        "claude",
			ModelID:         "claude-sonnet-4-5",
			ModelLabel:      "Claude Sonnet 4.5",
			CustomModel:     false,
			CustomValidated: true,
			KeyHint:         MaskAPIKey("sk-ant-secret-abcd"),
		},
		WalletAddress: walletA,
		KeyCiphertext: ct,
	}
	if err := st.UpsertPlayerBYOKConfig(ctx, rec); err != nil {
		t.Fatalf("UpsertPlayerBYOKConfig: %v", err)
	}

	listA, err := st.ListPlayerBYOKConfigs(ctx, walletA)
	if err != nil || len(listA) != 1 || listA[0].ID != "cfg-claude-1" || listA[0].KeyHint != "...abcd" {
		t.Fatalf("ListPlayerBYOKConfigs walletA: %+v err=%v", listA, err)
	}
	listB, err := st.ListPlayerBYOKConfigs(ctx, walletB)
	if err != nil || len(listB) != 0 {
		t.Fatalf("expected walletB to see 0 configs, got %+v err=%v", listB, err)
	}

	// Cross-wallet read and delete must be rejected.
	if _, err := st.GetPlayerBYOKConfig(ctx, walletB, "cfg-claude-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows on cross-wallet read, got %v", err)
	}
	deleted, err := st.DeletePlayerBYOKConfig(ctx, walletB, "cfg-claude-1")
	if err != nil || deleted {
		t.Fatalf("expected cross-wallet delete to affect 0 rows, got deleted=%v err=%v", deleted, err)
	}
	// Cross-wallet ID overwrite must fail.
	hijack := rec
	hijack.WalletAddress = walletB
	if err := st.UpsertPlayerBYOKConfig(ctx, hijack); err == nil {
		t.Fatalf("expected error hijacking another wallet's config id")
	}

	// Seat preferences persist across sessions.
	prefs := []PlayerSeatPref{
		{Source: "byok", BYOKConfigID: "cfg-claude-1"},
		{Source: "house", AgentID: "groq-gpt-oss-120b"},
		{Source: "house", AgentID: "groq-qwen-38-27b"},
		{Source: "house", AgentID: "groq-gpt-oss-20b"},
	}
	if err := st.SetPlayerSeatPrefs(ctx, walletA, prefs); err != nil {
		t.Fatalf("SetPlayerSeatPrefs: %v", err)
	}
	gotPrefs, err := st.GetPlayerSeatPrefs(ctx, walletA)
	if err != nil || len(gotPrefs) != 4 || gotPrefs[0].BYOKConfigID != "cfg-claude-1" {
		t.Fatalf("GetPlayerSeatPrefs mismatch: %+v err=%v", gotPrefs, err)
	}

	// Logout clears wallet session cleanly.
	if err := st.DeleteWalletSession(ctx, "sid-1"); err != nil {
		t.Fatalf("DeleteWalletSession: %v", err)
	}
	if addrAfter, err := st.GetWalletSession(ctx, "sid-1"); err != nil || addrAfter != "" {
		t.Fatalf("expected empty session after delete, got %q err=%v", addrAfter, err)
	}
}
