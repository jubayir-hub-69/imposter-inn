package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

type MatchRecord struct {
	MatchID      string `json:"matchId"`
	TableID      int    `json:"tableId"`
	Mode         string `json:"mode"`
	Detective    bool   `json:"detective"`
	Status       string `json:"status"` // running | settled | aborted
	AbortReason  string `json:"abortReason,omitempty"`
	Winner       string `json:"winner"` // insiders | imposter | ""
	Accused      int    `json:"accused"`
	ImposterSeat int    `json:"imposterSeat"`
	Secret       string `json:"secret"`
	RealmPath    string `json:"realmPath"`
	ChainID      string `json:"chainId"`
	Featured     bool   `json:"featured"`
	CreatedAt    int64  `json:"createdAt"`
	FinishedAt   int64  `json:"finishedAt"`
	VisitorID    string `json:"-"`
}

type StoredEvent struct {
	Seq     int             `json:"seq"`
	T       int64           `json:"t"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// PlayerBYOKConfig is the public, secret-free summary returned to the authenticated wallet.
type PlayerBYOKConfig struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Provider        string `json:"provider"`
	ModelID         string `json:"modelId"`
	ModelLabel      string `json:"modelLabel"`
	CustomModel     bool   `json:"customModel"`
	CustomValidated bool   `json:"customValidated"`
	KeyHint         string `json:"keyHint"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// PlayerBYOKConfigRecord includes the encrypted API key ciphertext for server-side resolution only.
type PlayerBYOKConfigRecord struct {
	PlayerBYOKConfig
	WalletAddress string `json:"-"`
	KeyCiphertext string `json:"-"`
}

// PlayerSeatPref persists one of the 4 table seat selections for an authenticated wallet.
type PlayerSeatPref struct {
	Source       string `json:"source"`                 // "house" | "byok"
	AgentID      string `json:"agentId,omitempty"`      // used when source == "house"
	BYOKConfigID string `json:"byokConfigId,omitempty"` // used when source == "byok"
}

const MaxBYOKConfigsPerWallet = 24

var ErrBYOKConfigLimitReached = errors.New("maximum saved BYOK configurations reached for this wallet")

func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite single-writer safety
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA temp_store=MEMORY;",
		"PRAGMA wal_autocheckpoint=1000;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("pragma %s: %w", p, err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	ddl := `
CREATE TABLE IF NOT EXISTS matches (
	match_id TEXT PRIMARY KEY,
	table_id INTEGER NOT NULL DEFAULT 0,
	mode TEXT NOT NULL,
	detective INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	abort_reason TEXT NOT NULL DEFAULT '',
	winner TEXT NOT NULL DEFAULT '',
	accused INTEGER NOT NULL DEFAULT -1,
	imposter_seat INTEGER NOT NULL DEFAULT -1,
	secret TEXT NOT NULL DEFAULT '',
	realm_path TEXT NOT NULL DEFAULT '',
	chain_id TEXT NOT NULL DEFAULT '',
	featured INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	finished_at INTEGER NOT NULL DEFAULT 0,
	visitor_id TEXT NOT NULL DEFAULT '',
	ip_hash TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_matches_created ON matches(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_matches_status ON matches(status);
CREATE INDEX IF NOT EXISTS idx_matches_status_featured_created ON matches(status, featured DESC, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_matches_visitor_created ON matches(visitor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_matches_iphash_created ON matches(ip_hash, created_at DESC);

CREATE TABLE IF NOT EXISTS events (
	match_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	t_ms INTEGER NOT NULL,
	type TEXT NOT NULL,
	payload_json TEXT NOT NULL,
	PRIMARY KEY (match_id, seq),
	FOREIGN KEY (match_id) REFERENCES matches(match_id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS visitors (
	visitor_id TEXT PRIMARY KEY,
	ip_hash TEXT NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS budget_ledger (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	match_id TEXT NOT NULL,
	model_slug TEXT NOT NULL,
	prompt_tokens INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	cost_usd REAL NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_budget_created ON budget_ledger(created_at DESC);

CREATE TABLE IF NOT EXISTS app_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS wallet_sessions (
	session_id TEXT PRIMARY KEY,
	wallet_address TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_wallet_sessions_wallet ON wallet_sessions(wallet_address);
CREATE INDEX IF NOT EXISTS idx_wallet_sessions_expires ON wallet_sessions(expires_at);

CREATE TABLE IF NOT EXISTS player_byok_configs (
	id TEXT PRIMARY KEY,
	wallet_address TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL,
	model_id TEXT NOT NULL,
	model_label TEXT NOT NULL DEFAULT '',
	custom_model INTEGER NOT NULL DEFAULT 0,
	custom_validated INTEGER NOT NULL DEFAULT 0,
	key_ciphertext TEXT NOT NULL,
	key_hint TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_player_byok_wallet ON player_byok_configs(wallet_address, updated_at DESC);

CREATE TABLE IF NOT EXISTS player_seat_prefs (
	wallet_address TEXT PRIMARY KEY,
	seats_json TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`
	_, err := s.db.Exec(ddl)
	if err != nil {
		return fmt.Errorf("migrate sqlite: %w", err)
	}
	if err := s.ensureColumn("matches", "abort_reason", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("migrate matches.abort_reason: %w", err)
	}
	// Guarantee aborted matches are never marked featured in existing databases.
	if _, err := s.db.Exec(`UPDATE matches SET featured=0 WHERE status='aborted' AND featured!=0`); err != nil {
		return fmt.Errorf("clear featured on aborted matches: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(table, column, colDef string) error {
	rows, err := s.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, colDef))
	return err
}

func (s *Store) MarkInterruptedAborted(ctx context.Context) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE matches SET status='aborted', featured=0, abort_reason='Match was interrupted before finishing.', finished_at=? WHERE status='running'`,
		now,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) CreateMatch(ctx context.Context, m MatchRecord, ipHash string) error {
	det := 0
	if m.Detective {
		det = 1
	}
	feat := 0
	if m.Featured && m.Status != "aborted" {
		feat = 1
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO matches (
	match_id, table_id, mode, detective, status, abort_reason, winner, accused, imposter_seat,
	secret, realm_path, chain_id, featured, created_at, finished_at, visitor_id, ip_hash
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.MatchID, m.TableID, m.Mode, det, m.Status, m.AbortReason, m.Winner, m.Accused, m.ImposterSeat,
		m.Secret, m.RealmPath, m.ChainID, feat, m.CreatedAt, m.FinishedAt, m.VisitorID, ipHash,
	)
	return err
}

func (s *Store) UpdateMatchTableID(ctx context.Context, matchID string, tableID int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE matches SET table_id=? WHERE match_id=?`, tableID, matchID)
	return err
}

func (s *Store) SettleMatch(ctx context.Context, matchID string, winner string, accused int, imposterSeat int, secret string) error {
	var featuredCount int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM matches WHERE status='settled' AND featured=1`).Scan(&featuredCount)
	autoFeature := 0
	if featuredCount < 4 {
		autoFeature = 1
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE matches
SET status='settled', abort_reason='', winner=?, accused=?, imposter_seat=?, secret=?,
    featured=CASE WHEN featured=1 OR ?=1 THEN 1 ELSE 0 END, finished_at=?
WHERE match_id=?`,
		winner, accused, imposterSeat, secret, autoFeature, time.Now().Unix(), matchID,
	)
	return err
}

func (s *Store) AbortMatch(ctx context.Context, matchID string, reason string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE matches SET status='aborted', featured=0, abort_reason=?, finished_at=? WHERE match_id=?`,
		reason, time.Now().Unix(), matchID,
	)
	return err
}

func (s *Store) AppendEvent(ctx context.Context, matchID string, ev StoredEvent) error {
	_, err := s.db.ExecContext(ctx, `
INSERT OR REPLACE INTO events (match_id, seq, t_ms, type, payload_json)
VALUES (?, ?, ?, ?, ?)`,
		matchID, ev.Seq, ev.T, ev.Type, string(ev.Payload),
	)
	return err
}

func (s *Store) GetMatch(ctx context.Context, matchID string) (*MatchRecord, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT match_id, table_id, mode, detective, status, abort_reason, winner, accused, imposter_seat,
       secret, realm_path, chain_id, featured, created_at, finished_at, visitor_id
FROM matches WHERE match_id=?`, matchID)
	var m MatchRecord
	var det, feat int
	err := row.Scan(
		&m.MatchID, &m.TableID, &m.Mode, &det, &m.Status, &m.AbortReason, &m.Winner, &m.Accused, &m.ImposterSeat,
		&m.Secret, &m.RealmPath, &m.ChainID, &feat, &m.CreatedAt, &m.FinishedAt, &m.VisitorID,
	)
	if err != nil {
		return nil, err
	}
	m.Detective = det != 0
	m.Featured = feat != 0 && m.Status == "settled"
	if m.Status == "aborted" && m.AbortReason == "" {
		m.AbortReason = "This match ended early before settling on-chain."
	}
	return &m, nil
}

func (s *Store) GetEvents(ctx context.Context, matchID string, afterSeq int) ([]StoredEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT seq, t_ms, type, payload_json
FROM events WHERE match_id=? AND seq>? ORDER BY seq ASC`, matchID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]StoredEvent, 0)
	for rows.Next() {
		var ev StoredEvent
		var payload string
		if err := rows.Scan(&ev.Seq, &ev.T, &ev.Type, &payload); err != nil {
			return nil, err
		}
		ev.Payload = json.RawMessage(payload)
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) ListReplays(ctx context.Context, mode string, limit int) ([]MatchRecord, error) {
	return s.ListReplaysByStatus(ctx, mode, "all", limit)
}

// ListReplaysByStatus returns archived matches filtered by statusFilter:
// - "settled" / "finished": settled matches only (ordered featured DESC, created_at DESC)
// - "aborted": aborted matches only (ordered created_at DESC)
// - "" / "all": both settled and aborted matches, ordering settled/featured first so
//   aborted archives never crowd out finished matches.
func (s *Store) ListReplaysByStatus(ctx context.Context, mode, statusFilter string, limit int) ([]MatchRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `
SELECT match_id, table_id, mode, detective, status, abort_reason, winner, accused, imposter_seat,
       secret, realm_path, chain_id, featured, created_at, finished_at, visitor_id
FROM matches WHERE `
	switch statusFilter {
	case "settled", "finished":
		query += `status='settled'`
	case "aborted":
		query += `status='aborted'`
	default:
		query += `status IN ('settled', 'aborted')`
	}
	var args []any
	if mode == "knowing" || mode == "chaos" {
		query += ` AND mode=?`
		args = append(args, mode)
	}
	if statusFilter == "aborted" {
		query += ` ORDER BY created_at DESC LIMIT ?`
	} else {
		query += ` ORDER BY CASE WHEN status='settled' THEN 0 ELSE 1 END, featured DESC, created_at DESC LIMIT ?`
	}
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MatchRecord, 0)
	for rows.Next() {
		var m MatchRecord
		var det, feat int
		if err := rows.Scan(
			&m.MatchID, &m.TableID, &m.Mode, &det, &m.Status, &m.AbortReason, &m.Winner, &m.Accused, &m.ImposterSeat,
			&m.Secret, &m.RealmPath, &m.ChainID, &feat, &m.CreatedAt, &m.FinishedAt, &m.VisitorID,
		); err != nil {
			return nil, err
		}
		m.Detective = det != 0
		m.Featured = feat != 0 && m.Status == "settled"
		if m.Status == "aborted" && m.AbortReason == "" {
			m.AbortReason = "This match ended early before settling on-chain."
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) RecordLLMUsage(ctx context.Context, matchID, modelSlug string, promptTok, completionTok int, costUSD float64) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO budget_ledger (match_id, model_slug, prompt_tokens, completion_tokens, cost_usd, created_at)
VALUES (?, ?, ?, ?, ?, ?)`,
		matchID, modelSlug, promptTok, completionTok, costUSD, time.Now().Unix(),
	)
	return err
}

func (s *Store) SpendSince(ctx context.Context, sinceUnix int64) (float64, error) {
	var total sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost_usd), 0) FROM budget_ledger WHERE created_at >= ?`, sinceUnix).Scan(&total)
	if err != nil {
		return 0, err
	}
	return total.Float64, nil
}

func (s *Store) TotalSpend(ctx context.Context) (float64, error) {
	return s.SpendSince(ctx, 0)
}

// CountMatchesSince counts active (running) and finished (settled) matches created since sinceUnix.
// Aborted/failed deals are strictly excluded from daily caps.
func (s *Store) CountMatchesSince(ctx context.Context, sinceUnix int64) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM matches WHERE created_at >= ? AND status IN ('running', 'settled')`,
		sinceUnix,
	).Scan(&cnt)
	return cnt, err
}

// CountVisitorMatchesSince counts ONLY active (running) and finished (settled) matches for a visitor.
// Aborted/failed deals never consume the visitor's hourly match allowance.
func (s *Store) CountVisitorMatchesSince(ctx context.Context, visitorID, ipHash string, sinceUnix int64) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM matches
WHERE created_at >= ?
  AND status IN ('running', 'settled')
  AND ((? != '' AND visitor_id = ?) OR (? != '' AND ip_hash = ?))`,
		sinceUnix, visitorID, visitorID, ipHash, ipHash,
	).Scan(&cnt)
	return cnt, err
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return val, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO app_settings (key, value, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, time.Now().Unix(),
	)
	return err
}

// --- Authenticated Wallet Sessions & Persistent BYOK Configs ---

func (s *Store) UpsertWalletSession(ctx context.Context, sessionID, walletAddress string, ttl time.Duration) error {
	sid := strings.TrimSpace(sessionID)
	addr := strings.TrimSpace(walletAddress)
	if sid == "" || addr == "" {
		return errors.New("session_id and wallet_address are required")
	}
	now := time.Now().Unix()
	exp := now + int64(ttl.Seconds())
	if exp <= now {
		exp = now + 86400*7
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM wallet_sessions WHERE expires_at < ?`, now)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO wallet_sessions (session_id, wallet_address, created_at, last_seen_at, expires_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(session_id) DO UPDATE SET
	wallet_address=excluded.wallet_address,
	last_seen_at=excluded.last_seen_at,
	expires_at=excluded.expires_at`,
		sid, addr, now, now, exp,
	)
	return err
}

func (s *Store) GetWalletSession(ctx context.Context, sessionID string) (string, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", nil
	}
	now := time.Now().Unix()
	var addr string
	var exp int64
	err := s.db.QueryRowContext(ctx,
		`SELECT wallet_address, expires_at FROM wallet_sessions WHERE session_id=?`,
		sid,
	).Scan(&addr, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if exp <= now {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM wallet_sessions WHERE session_id=?`, sid)
		return "", nil
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE wallet_sessions SET last_seen_at=? WHERE session_id=?`, now, sid)
	return addr, nil
}

func (s *Store) DeleteWalletSession(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM wallet_sessions WHERE session_id=?`, sid)
	return err
}

func (s *Store) ListPlayerBYOKConfigs(ctx context.Context, walletAddress string) ([]PlayerBYOKConfig, error) {
	addr := strings.TrimSpace(walletAddress)
	if addr == "" {
		return []PlayerBYOKConfig{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, label, provider, model_id, model_label, custom_model, custom_validated, key_hint, created_at, updated_at
FROM player_byok_configs
WHERE wallet_address=?
ORDER BY updated_at DESC, created_at DESC`, addr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PlayerBYOKConfig, 0)
	for rows.Next() {
		var item PlayerBYOKConfig
		var customMod, customVal int
		if err := rows.Scan(
			&item.ID, &item.Label, &item.Provider, &item.ModelID, &item.ModelLabel,
			&customMod, &customVal, &item.KeyHint, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.CustomModel = customMod != 0
		item.CustomValidated = customVal != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetPlayerBYOKConfig(ctx context.Context, walletAddress, configID string) (*PlayerBYOKConfigRecord, error) {
	addr := strings.TrimSpace(walletAddress)
	id := strings.TrimSpace(configID)
	if addr == "" || id == "" {
		return nil, sql.ErrNoRows
	}
	var rec PlayerBYOKConfigRecord
	var customMod, customVal int
	err := s.db.QueryRowContext(ctx, `
SELECT id, wallet_address, label, provider, model_id, model_label, custom_model, custom_validated,
       key_ciphertext, key_hint, created_at, updated_at
FROM player_byok_configs
WHERE id=? AND wallet_address=?`, id, addr).Scan(
		&rec.ID, &rec.WalletAddress, &rec.Label, &rec.Provider, &rec.ModelID, &rec.ModelLabel,
		&customMod, &customVal, &rec.KeyCiphertext, &rec.KeyHint, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	rec.CustomModel = customMod != 0
	rec.CustomValidated = customVal != 0
	return &rec, nil
}

func (s *Store) UpsertPlayerBYOKConfig(ctx context.Context, rec PlayerBYOKConfigRecord) error {
	addr := strings.TrimSpace(rec.WalletAddress)
	id := strings.TrimSpace(rec.ID)
	if addr == "" || id == "" {
		return errors.New("wallet_address and id are required")
	}
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM player_byok_configs WHERE id=? AND wallet_address=?`, id, addr,
	).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		// Reject ID collisions belonging to another wallet.
		var other int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_byok_configs WHERE id=?`, id).Scan(&other); err != nil {
			return err
		}
		if other > 0 {
			return errors.New("config id already belongs to another wallet")
		}
		var count int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM player_byok_configs WHERE wallet_address=?`, addr,
		).Scan(&count); err != nil {
			return err
		}
		if count >= MaxBYOKConfigsPerWallet {
			return ErrBYOKConfigLimitReached
		}
	}

	now := time.Now().Unix()
	createdAt := rec.CreatedAt
	if createdAt <= 0 {
		createdAt = now
	}
	cm, cv := 0, 0
	if rec.CustomModel {
		cm = 1
	}
	if rec.CustomValidated {
		cv = 1
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO player_byok_configs (
	id, wallet_address, label, provider, model_id, model_label,
	custom_model, custom_validated, key_ciphertext, key_hint, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	label=excluded.label,
	provider=excluded.provider,
	model_id=excluded.model_id,
	model_label=excluded.model_label,
	custom_model=excluded.custom_model,
	custom_validated=excluded.custom_validated,
	key_ciphertext=excluded.key_ciphertext,
	key_hint=excluded.key_hint,
	updated_at=excluded.updated_at
WHERE player_byok_configs.wallet_address=excluded.wallet_address`,
		id, addr, strings.TrimSpace(rec.Label), strings.ToLower(strings.TrimSpace(rec.Provider)),
		strings.TrimSpace(rec.ModelID), strings.TrimSpace(rec.ModelLabel),
		cm, cv, rec.KeyCiphertext, rec.KeyHint, createdAt, now,
	)
	return err
}

func (s *Store) DeletePlayerBYOKConfig(ctx context.Context, walletAddress, configID string) (bool, error) {
	addr := strings.TrimSpace(walletAddress)
	id := strings.TrimSpace(configID)
	if addr == "" || id == "" {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM player_byok_configs WHERE id=? AND wallet_address=?`, id, addr,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) GetPlayerSeatPrefs(ctx context.Context, walletAddress string) ([]PlayerSeatPref, error) {
	addr := strings.TrimSpace(walletAddress)
	if addr == "" {
		return []PlayerSeatPref{}, nil
	}
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT seats_json FROM player_seat_prefs WHERE wallet_address=?`, addr,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []PlayerSeatPref{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []PlayerSeatPref
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []PlayerSeatPref{}, nil
	}
	if out == nil {
		out = []PlayerSeatPref{}
	}
	return out, nil
}

func (s *Store) SetPlayerSeatPrefs(ctx context.Context, walletAddress string, prefs []PlayerSeatPref) error {
	addr := strings.TrimSpace(walletAddress)
	if addr == "" {
		return errors.New("wallet_address is required")
	}
	if prefs == nil {
		prefs = []PlayerSeatPref{}
	}
	raw, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO player_seat_prefs (wallet_address, seats_json, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(wallet_address) DO UPDATE SET seats_json=excluded.seats_json, updated_at=excluded.updated_at`,
		addr, string(raw), time.Now().Unix(),
	)
	return err
}
