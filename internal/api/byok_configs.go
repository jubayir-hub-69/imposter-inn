package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"imposter-inn/internal/store"
)

// requireWalletAuth enforces cryptographic Adena wallet authentication bound to the signed
// imposter_inn_sid session cookie plus anti-CSRF validation.
func (s *Server) requireWalletAuth(w http.ResponseWriter, r *http.Request, checkCSRF bool) (string, bool) {
	sid := s.readVisitorID(r)
	if checkCSRF && !s.verifyCSRF(r, sid) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "invalid session token; refresh and retry"})
		return "", false
	}
	if s.store == nil || s.byokCipher == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "BYOK profile storage is unavailable"})
		return "", false
	}
	if sid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Connect and sign in with your Adena wallet first."})
		return "", false
	}
	addr, err := s.store.GetWalletSession(r.Context(), sid)
	if err != nil || addr == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Connect and sign in with your Adena wallet first."})
		return "", false
	}
	return addr, true
}

// GET /api/byok/configs
func (s *Server) handleListBYOKConfigs(w http.ResponseWriter, r *http.Request) {
	walletAddr, ok := s.requireWalletAuth(w, r, false)
	if !ok {
		return
	}
	configs, err := s.store.ListPlayerBYOKConfigs(r.Context(), walletAddr)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load saved BYOK configurations"})
		return
	}
	seatPrefs, err := s.store.GetPlayerSeatPrefs(r.Context(), walletAddr)
	if err != nil {
		seatPrefs = []store.PlayerSeatPref{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"walletAddress": walletAddr,
		"configs":       configs,
		"seatPrefs":     seatPrefs,
	})
}

// POST /api/byok/configs
func (s *Server) handleSaveBYOKConfig(w http.ResponseWriter, r *http.Request) {
	walletAddr, ok := s.requireWalletAuth(w, r, true)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var body struct {
		ID              string `json:"id"`
		Label           string `json:"label"`
		Provider        string `json:"provider"`
		ModelID         string `json:"modelId"`
		ModelLabel      string `json:"modelLabel"`
		APIKey          string `json:"apiKey"`
		CustomModel     bool   `json:"customModel"`
		CustomValidated bool   `json:"customValidated"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	defer func() { body.APIKey = "" }()

	prov, provOK := s.bundle.BYOKProvider(body.Provider)
	if !provOK {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Unsupported BYOK provider."})
		return
	}

	modelID := strings.TrimSpace(body.ModelID)
	if modelID == "" || len(modelID) > 128 || strings.ContainsAny(modelID, " \t\r\n") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid model ID."})
		return
	}

	isPreset := false
	presetLabel := ""
	for _, m := range prov.Models {
		if m.ID == modelID {
			isPreset = true
			presetLabel = m.Label
			break
		}
	}
	customModel := body.CustomModel || !isPreset
	if customModel && !body.CustomValidated {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Run Test Connection on custom models before saving."})
		return
	}

	modelLabel := strings.TrimSpace(body.ModelLabel)
	if modelLabel == "" {
		if presetLabel != "" {
			modelLabel = presetLabel
		} else {
			modelLabel = modelID
		}
	}
	if len(modelLabel) > 96 {
		modelLabel = modelLabel[:96]
	}

	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = fmt.Sprintf("%s - %s", prov.Name, modelLabel)
	}
	if len(label) > 96 {
		label = label[:96]
	}

	configID := strings.TrimSpace(body.ID)
	var existing *store.PlayerBYOKConfigRecord
	if configID != "" {
		if len(configID) > 64 || strings.ContainsAny(configID, " \t\r\n/\\") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid configuration ID."})
			return
		}
		rec, err := s.store.GetPlayerBYOKConfig(r.Context(), walletAddr, configID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": "Saved BYOK configuration not found."})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load existing configuration"})
			return
		}
		existing = rec
	} else {
		configID = "byok_" + randomHex128()[:20]
	}

	rawKey := strings.TrimSpace(body.APIKey)
	var ciphertext, keyHint string
	if rawKey != "" {
		if len(rawKey) > 512 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "API key is unexpectedly long."})
			return
		}
		ct, err := s.byokCipher.Encrypt(walletAddr, prov.ID, configID, rawKey)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to encrypt API key"})
			return
		}
		ciphertext = ct
		keyHint = store.MaskAPIKey(rawKey)
	} else if existing != nil && existing.Provider == prov.ID {
		ciphertext = existing.KeyCiphertext
		keyHint = existing.KeyHint
	} else {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "API key is required."})
		return
	}

	rec := store.PlayerBYOKConfigRecord{
		PlayerBYOKConfig: store.PlayerBYOKConfig{
			ID:              configID,
			Label:           label,
			Provider:        prov.ID,
			ModelID:         modelID,
			ModelLabel:      modelLabel,
			CustomModel:     customModel,
			CustomValidated: !customModel || body.CustomValidated,
			KeyHint:         keyHint,
		},
		WalletAddress: walletAddr,
		KeyCiphertext: ciphertext,
	}
	if existing != nil {
		rec.CreatedAt = existing.CreatedAt
	}

	if err := s.store.UpsertPlayerBYOKConfig(r.Context(), rec); err != nil {
		if errors.Is(err, store.ErrBYOKConfigLimitReached) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to save BYOK configuration"})
		return
	}

	saved, err := s.store.GetPlayerBYOKConfig(r.Context(), walletAddr, configID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to reload saved configuration"})
		return
	}
	status := http.StatusCreated
	if existing != nil {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"config": saved.PlayerBYOKConfig,
	})
}

// DELETE /api/byok/configs/{id}
func (s *Server) handleDeleteBYOKConfig(w http.ResponseWriter, r *http.Request) {
	walletAddr, ok := s.requireWalletAuth(w, r, true)
	if !ok {
		return
	}
	configID := strings.TrimSpace(r.PathValue("id"))
	if configID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing configuration id"})
		return
	}
	deleted, err := s.store.DeletePlayerBYOKConfig(r.Context(), walletAddr, configID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to delete configuration"})
		return
	}
	if !deleted {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Saved BYOK configuration not found."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      configID,
	})
}

// PUT /api/byok/seats
func (s *Server) handleSaveSeatPrefs(w http.ResponseWriter, r *http.Request) {
	walletAddr, ok := s.requireWalletAuth(w, r, true)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var body struct {
		Seats []store.PlayerSeatPref `json:"seats"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return
	}
	if len(body.Seats) != 4 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "seats must contain exactly 4 entries"})
		return
	}

	cleaned := make([]store.PlayerSeatPref, 4)
	for i, sp := range body.Seats {
		src := strings.ToLower(strings.TrimSpace(sp.Source))
		if src == "byok" {
			cid := strings.TrimSpace(sp.BYOKConfigID)
			if cid != "" {
				if _, err := s.store.GetPlayerBYOKConfig(r.Context(), walletAddr, cid); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("seat %d references an unknown saved BYOK config", i+1)})
					return
				}
			}
			cleaned[i] = store.PlayerSeatPref{
				Source:       "byok",
				BYOKConfigID: cid,
			}
		} else {
			cleaned[i] = store.PlayerSeatPref{
				Source:  "house",
				AgentID: strings.TrimSpace(sp.AgentID),
			}
		}
	}

	if err := s.store.SetPlayerSeatPrefs(r.Context(), walletAddr, cleaned); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to save seat layout"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"seatPrefs": cleaned,
	})
}

// resolvePlayerBYOKKey verifies ownership of configID by walletAddr and decrypts its stored API key in memory.
func (s *Server) resolvePlayerBYOKKey(r *http.Request, walletAddr, configID string) (*store.PlayerBYOKConfigRecord, string, error) {
	if s.store == nil || s.byokCipher == nil {
		return nil, "", errors.New("BYOK storage unavailable")
	}
	if walletAddr == "" {
		return nil, "", errors.New("connect and sign in with your Adena wallet to use saved BYOK configurations")
	}
	rec, err := s.store.GetPlayerBYOKConfig(r.Context(), walletAddr, configID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", errors.New("saved BYOK configuration not found for this wallet")
		}
		return nil, "", errors.New("failed to read saved BYOK configuration")
	}
	plain, err := s.byokCipher.Decrypt(walletAddr, rec.Provider, rec.ID, rec.KeyCiphertext)
	if err != nil {
		return nil, "", errors.New("saved BYOK key could not be decrypted; please re-save your key")
	}
	return rec, plain, nil
}
