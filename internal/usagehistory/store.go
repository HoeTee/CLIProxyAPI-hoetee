package usagehistory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/vfs"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

const schema = `
PRAGMA busy_timeout = 5000;
CREATE TABLE IF NOT EXISTS history_meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS history_removed_client (client_id TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS history_request (
  id TEXT PRIMARY KEY,
  at INTEGER NOT NULL,
  client_id TEXT NOT NULL,
  provider TEXT NOT NULL,
  model TEXT NOT NULL,
  outcome TEXT NOT NULL,
  status_code INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS history_request_at ON history_request (at DESC, id DESC);
CREATE INDEX IF NOT EXISTS history_request_client ON history_request (client_id, at DESC);
CREATE TABLE IF NOT EXISTS history_tokens (
  request_id TEXT NOT NULL,
  at INTEGER NOT NULL,
  provider TEXT NOT NULL,
  input_tokens INTEGER,
  output_tokens INTEGER,
  cached_tokens INTEGER
);
CREATE INDEX IF NOT EXISTS history_tokens_request ON history_tokens (request_id);
CREATE INDEX IF NOT EXISTS history_tokens_at ON history_tokens (at);
`

const (
	readerMaxOpenConns = 4
	readerMaxIdleConns = 2
)

type Store struct {
	db                      *sql.DB
	readerMu                sync.RWMutex
	readerDSN               string
	reader                  *sql.DB
	closed                  bool
	rollupMu                sync.Mutex
	coverageStart           time.Time
	incompleteSince         atomic.Int64
	identityIncompleteSince atomic.Int64
	billingIncompleteSince  atomic.Int64
	billingSequence         atomic.Uint64
	stop                    chan struct{}
	done                    chan struct{}
	closeOnce               sync.Once
	closeErr                error
}

type ImportedUsage struct {
	ID                                      string
	At                                      time.Time
	ClientID, Provider, Model               string
	InputTokens, OutputTokens, CachedTokens *int64
}

// MarkClientRemoved retains the historical facts while removing a client from reports.
// Reports show the client's history whenever the ID has a current registration.
func (s *Store) MarkClientRemoved(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO history_removed_client (client_id) VALUES (?)`, id)
	return err
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	dsn, err := historyDSN(path, false)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store, walSupported, err := initializeHistoryWriter(db, vfs.SupportsFileLocking && vfs.SupportsSharedMemory, openStore)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if walSupported {
		if err = store.openReader(path); err != nil {
			return nil, errors.Join(err, store.Close())
		}
	}
	return store, nil
}

func initializeHistoryWriter(db *sql.DB, walSupported bool, initialize func(*sql.DB) (*Store, error)) (*Store, bool, error) {
	if !walSupported {
		if err := useDeleteJournal(db, "shared-memory WAL is unsupported by this build"); err != nil {
			return nil, false, err
		}
	}
	store, err := initialize(db)
	if err != nil && walSupported && errors.Is(err, sqlite3.IOERR_SHMMAP) {
		// A restored WAL database can require mapping before schema initialization.
		// Retry only this capability failure; other I/O errors retain their cause.
		if fallbackErr := useDeleteJournal(db, "shared-memory WAL mapping is unavailable during startup"); fallbackErr != nil {
			return nil, false, errors.Join(err, fallbackErr)
		}
		walSupported = false
		store, err = initialize(db)
	}
	return store, walSupported, err
}

// historyDSN applies connection-local settings again whenever the pool reconnects.
func historyDSN(path string, readOnly bool) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	filename := (&url.URL{Path: filepath.ToSlash(absolute)}).EscapedPath()
	params := url.Values{"_pragma": {"busy_timeout(5000)"}, "_txlock": {"deferred"}}
	if readOnly {
		params.Set("mode", "ro")
		params.Add("_pragma", "query_only(1)")
	}
	return "file:" + filename + "?" + params.Encode(), nil
}

func (s *Store) openReader(path string) error {
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return fmt.Errorf("enable usage history WAL: %w", err)
	}
	if !strings.EqualFold(mode, "wal") {
		return useDeleteJournal(s.db, "WAL journal mode was not accepted")
	}
	// The capability constants do not reflect older Windows kernels lacking
	// memory placeholders. A committed page write verifies real WAL mapping.
	if _, err := s.db.Exec("UPDATE history_meta SET value=value WHERE key='coverage_start'"); err != nil {
		if errors.Is(err, sqlite3.IOERR_SHMMAP) {
			return useDeleteJournal(s.db, "shared-memory WAL mapping is unavailable")
		}
		return fmt.Errorf("verify usage history WAL write: %w", err)
	}
	dsn, err := historyDSN(path, true)
	if err != nil {
		return err
	}
	reader, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return err
	}
	reader.SetMaxOpenConns(readerMaxOpenConns)
	reader.SetMaxIdleConns(readerMaxIdleConns)
	if err := reader.Ping(); err != nil {
		return errors.Join(fmt.Errorf("open usage history reader: %w", err), reader.Close())
	}
	s.readerMu.Lock()
	s.readerDSN = dsn
	s.reader = reader
	s.readerMu.Unlock()
	return nil
}

func useDeleteJournal(db *sql.DB, reason string) error {
	// Startup only: discard any failed WAL state before changing locking mode.
	db.SetMaxIdleConns(0)
	db.SetMaxIdleConns(1)
	// EXCLUSIVE can read a cold WAL database without shared-memory mapping.
	if _, err := db.Exec("PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		return fmt.Errorf("prepare usage history fallback lock: %w", err)
	}
	var mode string
	modeErr := db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode)
	_, unlockErr := db.Exec("PRAGMA locking_mode=NORMAL")
	if err := errors.Join(modeErr, unlockErr); err != nil {
		return fmt.Errorf("restore usage history DELETE journal: %w", err)
	}
	if !strings.EqualFold(mode, "delete") {
		return fmt.Errorf("usage history fallback requires DELETE journal, got %q", mode)
	}
	log.WithField("reason", reason).Warn("usage history: WAL unavailable; management reads share the writer connection and can delay request recording")
	return nil
}

func (s *Store) readDB() *sql.DB {
	s.readerMu.RLock()
	reader := s.reader
	s.readerMu.RUnlock()
	if reader != nil {
		return reader
	}
	return s.db
}

// resetReader replaces a reader pool after a driver panic (such as SQLite WASM OOM)
// because a panic inside rows.Close/stmt.Reset can leak the pooled connection.
func (s *Store) resetReader(bad *sql.DB, cause any) {
	if bad == nil || bad == s.db {
		return
	}
	s.readerMu.Lock()
	if s.closed || s.reader != bad || s.readerDSN == "" {
		s.readerMu.Unlock()
		return
	}
	fresh, err := sql.Open("sqlite3", s.readerDSN)
	if err != nil {
		s.readerMu.Unlock()
		log.WithError(err).WithField("panic", cause).Error("usage history: failed to replace reader pool after panic")
		return
	}
	fresh.SetMaxOpenConns(readerMaxOpenConns)
	fresh.SetMaxIdleConns(readerMaxIdleConns)
	s.reader = fresh
	s.readerMu.Unlock()
	log.WithField("panic", cause).Warn("usage history: recovered from reader panic and replaced reader pool")
	go func() {
		if errClose := bad.Close(); errClose != nil {
			log.WithError(errClose).Debug("usage history: close replaced reader pool")
		}
	}()
}

func (s *Store) withReadDB(fn func(*sql.DB) error) (err error) {
	db := s.readDB()
	defer func() {
		if r := recover(); r != nil {
			s.resetReader(db, r)
			err = fmt.Errorf("usage history read recovered from panic: %v", r)
		}
	}()
	return fn(db)
}

func (s *Store) withReadTx(ctx context.Context, fn func(*sql.Tx) error) (err error) {
	db := s.readDB()
	var tx *sql.Tx
	defer func() {
		if r := recover(); r != nil {
			// Do not call tx.Rollback() after a driver panic: if rows.Close() panicked
			// inside database/sql before releasing tx.closemu.RLock, tx.Rollback() would
			// self-deadlock acquiring tx.closemu.Lock. Replacing the reader pool drops it.
			s.resetReader(db, r)
			err = fmt.Errorf("usage history read recovered from panic: %v", r)
			return
		}
		if tx != nil {
			if rbPanic := safeRollback(tx); rbPanic != nil {
				s.resetReader(db, rbPanic)
				if err == nil {
					err = fmt.Errorf("usage history read rollback recovered from panic: %v", rbPanic)
				}
			}
		}
	}()
	tx, err = db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	tx = nil
	return nil
}

func openStore(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(schema + billingSchema + identitySchema + arkSchema + arkVideoSchema); err != nil {
		return nil, fmt.Errorf("initialize usage history: %w", err)
	}
	if err := migrateBillingColumns(db); err != nil {
		return nil, err
	}
	if err := initRollup(db); err != nil {
		return nil, err
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO history_meta VALUES ('coverage_start', ?)`, time.Now().UnixMilli()); err != nil {
		return nil, err
	}
	var started, incomplete int64
	if err := db.QueryRow(`SELECT value FROM history_meta WHERE key = 'coverage_start'`).Scan(&started); err != nil {
		return nil, err
	}
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM history_meta WHERE key = 'incomplete_since'), 0)`).Scan(&incomplete); err != nil {
		return nil, err
	}
	s := &Store{db: db, coverageStart: time.UnixMilli(started).UTC(), stop: make(chan struct{}), done: make(chan struct{})}
	s.incompleteSince.Store(incomplete)
	var identityIncomplete int64
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM history_meta WHERE key = 'identity_incomplete_since'), 0)`).Scan(&identityIncomplete); err != nil {
		return nil, err
	}
	s.identityIncompleteSince.Store(identityIncomplete)
	var billingSequence uint64
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM history_meta WHERE key = 'billing_sequence'), 0)`).Scan(&billingSequence); err != nil {
		return nil, err
	}
	s.billingSequence.Store(billingSequence)
	if err := s.prune(time.Now()); err != nil {
		return nil, err
	}
	go s.retention()
	return s, nil
}

func (s *Store) BillingSequence() uint64 {
	if s == nil {
		return 0
	}
	return s.billingSequence.Load()
}

func (s *Store) BillingIncomplete() bool {
	if s == nil {
		return false
	}
	return s.billingIncompleteSince.Load() != 0
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		close(s.stop)
		<-s.done
		s.persistIdentityHealth()
		s.readerMu.Lock()
		s.closed = true
		reader := s.reader
		s.reader = nil
		s.readerMu.Unlock()
		if reader != nil {
			s.closeErr = reader.Close()
		}
		s.closeErr = errors.Join(s.closeErr, s.db.Close())
	})
	return s.closeErr
}

func (s *Store) retention() {
	defer close(s.done)
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case now := <-ticker.C:
			if err := s.prune(now); err != nil {
				log.WithError(err).Warn("usage history: retention cleanup failed")
			}
		}
	}
}

func (s *Store) prune(now time.Time) error {
	cutoff := now.UTC().AddDate(0, -13, 0).UnixMilli()
	cutoffHour := floorHourMillis(cutoff)
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer rollbackQuery(tx)
	for _, table := range []string{"history_tokens", "history_request", "history_identity"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE at < ?", cutoff); err != nil {
			return err
		}
	}
	for _, table := range []string{"history_rollup_hour", "history_rollup_billing_hour", "history_rollup_dirty"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE hour_at < ?", cutoffHour); err != nil {
			return err
		}
	}
	if cutoff != cutoffHour {
		if _, err := tx.Exec(`INSERT INTO history_rollup_dirty (hour_at)
SELECT ? WHERE EXISTS (SELECT 1 FROM history_rollup_hour WHERE hour_at = ?)
ON CONFLICT(hour_at) DO NOTHING`, cutoffHour, cutoffHour); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func providerID(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	provider = strings.TrimPrefix(provider, "openai-compatible-")
	if provider == "glm-coding-plan" {
		return "glm"
	}
	return provider
}

func (s *Store) RecordRequest(result usage.HistoryResult) {
	_, err := s.db.Exec(`INSERT INTO history_request VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET outcome=excluded.outcome, status_code=excluded.status_code, model=excluded.model, provider=excluded.provider WHERE history_request.outcome='pending' AND history_request.client_id=excluded.client_id`,
		"live:"+result.ID, result.At.UnixMilli(), result.ClientID, providerID(result.Provider), result.Model, result.Outcome, result.StatusCode)
	if err == nil && result.TraceID != "" {
		_, err = s.db.Exec(`INSERT INTO history_execution VALUES (?, ?) ON CONFLICT(request_id) DO UPDATE SET trace_id=excluded.trace_id`, "live:"+result.ID, result.TraceID)
	}
	s.recordHealth(result.At, err)
}

func (s *Store) RecordTokens(id string, at time.Time, record usage.Record) {
	detail := record.Detail
	input := reported(detail.InputTokens, detail.TokenFields, usage.ReportedInput)
	output := reported(detail.OutputTokens, detail.TokenFields, usage.ReportedOutput)
	cached := reported(max(detail.CacheReadTokens, detail.CachedTokens), detail.TokenFields, usage.ReportedCacheRead)
	if input == nil && output == nil && cached == nil {
		return
	}
	_, err := s.db.Exec(`INSERT INTO history_tokens VALUES (?, ?, ?, ?, ?, ?)`,
		"live:"+id, at.UnixMilli(), providerID(record.Provider), input, output, cached)
	s.recordHealth(at, err)
}

func reported(n int64, fields usage.ReportedTokenFields, flag usage.ReportedTokenFields) *int64 {
	if n > 0 || (n == 0 && fields&flag != 0) {
		return &n
	}
	return nil
}

func (s *Store) recordHealth(at time.Time, err error) {
	if err != nil {
		if s.incompleteSince.CompareAndSwap(0, at.UnixMilli()) {
			log.WithError(err).Error("usage history: recording incomplete")
		}
		return
	}
	s.persistIdentityHealth()
	if since := s.incompleteSince.Load(); since != 0 {
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO history_meta VALUES ('incomplete_since', ?)`, since); err != nil {
			log.WithError(err).Debug("usage history: could not save coverage status")
		}
	}
}

func (s *Store) Import(ctx context.Context, entries []ImportedUsage) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			log.WithError(err).Warn("usage history: rollback failed")
		}
	}()
	cutoff := time.Now().UTC().AddDate(0, -13, 0)
	for _, entry := range entries {
		if entry.ID == "" || entry.ClientID == "" || entry.Provider == "" || entry.At.Before(cutoff) || !entry.At.Before(s.coverageStart) ||
			(entry.InputTokens == nil && entry.OutputTokens == nil && entry.CachedTokens == nil) {
			continue
		}
		provider := providerID(entry.Provider)
		id := "import:" + provider + ":" + entry.ID
		result, err := tx.ExecContext(ctx, `INSERT INTO history_request VALUES (?, ?, ?, ?, ?, 'imported', 0) ON CONFLICT(id) DO NOTHING`,
			id, entry.At.UnixMilli(), entry.ClientID, provider, entry.Model)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if inserted != 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO history_tokens VALUES (?, ?, ?, ?, ?, ?)`, id, entry.At.UnixMilli(), provider,
				entry.InputTokens, entry.OutputTokens, entry.CachedTokens); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
