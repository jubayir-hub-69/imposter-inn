package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
