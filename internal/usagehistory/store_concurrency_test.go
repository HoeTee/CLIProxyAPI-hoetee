package usagehistory

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func requireHistoryWAL(t *testing.T, s *Store) {
	t.Helper()
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Skipf("WAL capability unavailable (journal_mode=%s); writer-isolation acceptance is not verified here", mode)
	}
	if s.readDB() == s.db {
		t.Fatal("WAL reader shares the writer connection pool")
	}
}

func TestHistoryWALSnapshotDoesNotBlockRequestStart(t *testing.T) {
	s, _, at := openIdentityTestStore(t)
	requireHistoryWAL(t, s)
	startIdentity(s, "before-snapshot", "alice", "a", "Alice", at)
	tx, err := s.readDB().BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackQuery(tx)
	var before int
	if err := tx.QueryRow("SELECT COUNT(*) FROM history_identity").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != 1 {
		t.Fatalf("initial identities: %d", before)
	}

	// The held read transaction, rather than a sleep or timing race, is the gate.
	committed := make(chan error, 1)
	go func() {
		startIdentity(s, "during-snapshot", "alice", "b", "Alice", at.Add(time.Second))
		var count int
		err := s.db.QueryRow("SELECT COUNT(*) FROM history_identity").Scan(&count)
		if err == nil && count != 2 {
			err = fmt.Errorf("writer identity commit missing: got %d", count)
		}
		committed <- err
	}()
	select {
	case err := <-committed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("request-start commit cannot finish while the read snapshot remains open")
	}
	if s.identityIncompleteSince.Load() != 0 {
		t.Fatal("request-start write was lost during the read snapshot")
	}
	var oldView int
	if err := tx.QueryRow("SELECT COUNT(*) FROM history_identity").Scan(&oldView); err != nil {
		t.Fatal(err)
	}
	if oldView != before {
		t.Fatalf("open read snapshot changed: got %d want %d", oldView, before)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var newView int
	if err := s.readDB().QueryRow("SELECT COUNT(*) FROM history_identity").Scan(&newView); err != nil {
		t.Fatal(err)
	}
	if newView != 2 {
		t.Fatalf("fresh snapshot did not see committed identity: %d", newView)
	}
}

func TestHistoryReaderConnectionPolicySurvivesReconnect(t *testing.T) {
	s, _, _ := openIdentityTestStore(t)
	requireHistoryWAL(t, s)
	for i := 0; i < 3; i++ {
		conn, err := s.readDB().Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var queryOnly, busy int
		if err := conn.QueryRowContext(context.Background(), "PRAGMA query_only").Scan(&queryOnly); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&busy); err != nil {
			t.Fatal(err)
		}
		if queryOnly != 1 || busy != 5000 {
			t.Fatalf("reconnected reader policy: query_only=%d busy_timeout=%d", queryOnly, busy)
		}
		if _, err := conn.ExecContext(context.Background(), "INSERT INTO history_meta VALUES ('reader-must-not-write',1)"); err == nil {
			t.Fatal("query-only reader accepted a write")
		}
		// Even removal of the SQL-level guard must not make the file-mode reader writable.
		if _, err := conn.ExecContext(context.Background(), "PRAGMA query_only=OFF"); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(context.Background(), "INSERT INTO history_meta VALUES ('reader-must-not-write',1)"); err == nil {
			t.Fatal("read-only connection accepted a write after disabling query_only")
		}
		err = conn.Raw(func(any) error { return driver.ErrBadConn })
		if !errors.Is(err, driver.ErrBadConn) {
			t.Fatalf("could not force replacement of reader connection: %v", err)
		}
		if err := conn.Close(); err != nil && !errors.Is(err, sql.ErrConnDone) {
			t.Fatal(err)
		}
	}
	var writes int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM history_meta WHERE key='reader-must-not-write'").Scan(&writes); err != nil || writes != 0 {
		t.Fatalf("reader mutated the database: count=%d error=%v", writes, err)
	}
	if _, err := s.db.Exec("INSERT INTO history_meta VALUES ('writer-still-writable',1)"); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryDELETEUpgradeAndCloseColdBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.sqlite")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema + billingSchema); err != nil {
		t.Fatal(err)
	}
	var oldMode string
	if err := db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&oldMode); err != nil {
		t.Fatal(err)
	}
	if oldMode != "delete" {
		t.Fatalf("legacy fixture mode: %q", oldMode)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := db.Exec("INSERT INTO history_request VALUES ('live:legacy',?,'legacy','codex','','succeeded',200)", at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	requireHistoryWAL(t, s)
	startIdentity(s, "captured", "alice", "a", "Alice", at.Add(time.Millisecond))
	finishIdentity(s, "captured", "alice", "codex", at.Add(time.Millisecond))
	s.RecordTokens("captured", at, usage.Record{Provider: "codex", Detail: usage.Detail{InputTokens: 0, OutputTokens: 4, TokenFields: usage.ReportedInput | usage.ReportedOutput}})
	journalOnly := usage.BillingSnapshot{ContractVersion: quotameter.ContractVersion, Sequence: 1,
		AttemptID: "journal-only", ExecutionID: "journal", ClientID: "journal-client", Provider: "codex",
		AccountID: "account", PoolID: "pool", Unit: "credits", State: "settled", Charged: 3, AdmittedAt: at}
	if err := s.RecordBilling(journalOnly); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A clean close must make the main database file a complete cold backup.
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(dir, "cold-copy.sqlite")
	if err := os.WriteFile(copyPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := restored.Close(); err != nil {
			t.Error(err)
		}
	}()
	summary, err := restored.Summary(context.Background(), identityFilter(at))
	if err != nil || summary.Totals.Calls != 3 || summary.IdentityCoverage.CapturedCalls != 1 || summary.IdentityCoverage.UnknownCalls != 2 {
		t.Fatalf("cold backup changed identity coverage: %+v error=%v", summary, err)
	}
	if len(summary.Billing) != 1 || summary.Billing[0].Charged != 3 {
		t.Fatalf("cold backup lost journal projection: %+v", summary.Billing)
	}
	rows, err := restored.Requests(context.Background(), identityFilter(at))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.Rows {
		if row.RequestID == "captured" {
			if row.TenantID == nil || *row.TenantID != "a" || row.UserName != "Alice" || row.InputTokens == nil || *row.InputTokens != 0 {
				t.Fatalf("cold backup lost captured identity or reported zero: %+v", row)
			}
		} else if row.TenantID != nil || row.Attribution != "unknown" {
			t.Fatalf("cold backup invented legacy/journal attribution: %+v", row)
		}
	}
	assertHistoryIntegrity(t, restored)
}

func assertHistoryIntegrity(t *testing.T, s *Store) {
	t.Helper()
	var integrity string
	if err := s.db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		t.Fatal(err)
	}
	if integrity != "ok" {
		t.Fatalf("SQLite integrity failure: %s", integrity)
	}
}

func TestHistoryLargeWALWithLongReadSnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip("large WAL fixture omitted by -short")
	}
	s, path, at := openIdentityTestStore(t)
	requireHistoryWAL(t, s)
	startIdentity(s, "baseline", "alice", "a", "Alice", at)
	finishIdentity(s, "baseline", "alice", "codex", at)
	read, err := s.readDB().BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackQuery(read)
	var original int
	if err := read.QueryRow("SELECT COUNT(*) FROM history_request").Scan(&original); err != nil {
		t.Fatal(err)
	}
	if original != 1 {
		t.Fatalf("initial requests: %d", original)
	}

	// More than 20 MiB grows the WAL index past its first shared-memory page.
	const bulk = 25_000
	largeModel := strings.Repeat("model-data-", 104)
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i+1<?)
INSERT INTO history_request SELECT 'live:bulk-'||i, ?, 'bulk-client-'||(i%32),'codex',?,'succeeded',200 FROM n`,
		bulk, at.UnixMilli(), largeModel); err != nil {
		t.Fatalf("large WAL insert: %v", err)
	}
	stat, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if stat.Size() <= 20<<20 {
		t.Fatalf("fixture did not exercise WAL-index growth: %d bytes", stat.Size())
	}
	t.Logf("held-snapshot WAL size: %d bytes", stat.Size())
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("after-large-wal-%d", i)
		startIdentity(s, id, "alice", "a", "Alice", at)
		finishIdentity(s, id, "alice", "codex", at)
	}
	if s.identityIncompleteSince.Load() != 0 || s.incompleteSince.Load() != 0 {
		t.Fatal("writes failed after WAL-index growth")
	}
	var oldView, newView int
	if err := read.QueryRow("SELECT COUNT(*) FROM history_request").Scan(&oldView); err != nil {
		t.Fatal(err)
	}
	if oldView != original {
		t.Fatalf("long snapshot changed: %d", oldView)
	}
	if err := s.db.QueryRow("SELECT COUNT(*) FROM history_request").Scan(&newView); err != nil {
		t.Fatal(err)
	}
	if newView != bulk+41 {
		t.Fatalf("writer lost large-WAL requests: %d", newView)
	}
	if err := read.Commit(); err != nil {
		t.Fatal(err)
	}
	var fresh int
	if err := s.readDB().QueryRow("SELECT COUNT(*) FROM history_request").Scan(&fresh); err != nil {
		t.Fatal(err)
	}
	if fresh != newView {
		t.Fatalf("reader lost post-snapshot writes: %d", fresh)
	}
	assertHistoryIntegrity(t, s)
}

func TestHistoryURIPathRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "# history % 中文.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	requireHistoryWAL(t, s)
	at := time.Now().UTC().Truncate(time.Millisecond)
	startIdentity(s, "encoded-path", "alice", "a", "Alice", at)
	finishIdentity(s, "encoded-path", "alice", "codex", at)
	rows, err := s.Requests(context.Background(), identityFilter(at))
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0].RequestID != "encoded-path" ||
		rows.Rows[0].TenantID == nil || *rows.Rows[0].TenantID != "a" {
		t.Fatalf("reader and writer did not use the same literal path: %+v error=%v", rows, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(body), "SQLite format 3\x00") {
		t.Fatal("the literal filename did not contain the committed SQLite database")
	}
}

func TestHistoryDSNQuestionMarkIsFilenameData(t *testing.T) {
	// A question mark cannot be created in a Windows filename; validate the URI without opening it.
	path := filepath.Join(t.TempDir(), "name?part.sqlite")
	dsn, err := historyDSN(path, true)
	if err != nil {
		t.Fatal(err)
	}
	filename, rawQuery, ok := strings.Cut(dsn, "?")
	if !ok || !strings.HasSuffix(filename, "name%3Fpart.sqlite") {
		t.Fatalf("question mark became a URI parameter: %q", dsn)
	}
	decoded, err := url.PathUnescape(strings.TrimPrefix(filename, "file:"))
	if err != nil || decoded != filepath.ToSlash(path) {
		t.Fatalf("filename did not round-trip: got %q want %q error=%v", decoded, filepath.ToSlash(path), err)
	}
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	if len(params) != 3 || params.Get("mode") != "ro" || params.Get("_txlock") != "deferred" {
		t.Fatalf("unexpected reader URI parameters: %+v", params)
	}
	pragmas := params["_pragma"]
	if len(pragmas) != 2 || !((pragmas[0] == "busy_timeout(5000)" && pragmas[1] == "query_only(1)") ||
		(pragmas[1] == "busy_timeout(5000)" && pragmas[0] == "query_only(1)")) {
		t.Fatalf("connection policies lost during URI encoding: %+v", pragmas)
	}
}

func coldWALWriterFixture(t *testing.T) (*sql.DB, time.Time) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cold-wal.sqlite")
	dsn, err := historyDSN(path, false)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatal(err)
	}
	seed.SetMaxOpenConns(1)
	// Exclusive WAL can create the cold input even when the host cannot map shared memory.
	if _, err := seed.Exec("PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := seed.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		if err := seed.Close(); err != nil {
			t.Fatal(err)
		}
		t.Skipf("cold WAL fixture unavailable: journal_mode=%s", mode)
	}
	if _, err := seed.Exec(schema + billingSchema + identitySchema); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := seed.Exec("INSERT INTO history_request VALUES ('live:retained',?,'alice','codex','retained-model','succeeded',200)", at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Exec("INSERT INTO history_identity VALUES ('live:retained','alice',?,'a','Tenant a','Alice','captured')", at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db, at
}

func checkHistoryDeleteInitialization(t *testing.T, db *sql.DB) {
	t.Helper()
	var mode, lock string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA locking_mode").Scan(&lock); err != nil {
		t.Fatal(err)
	}
	if mode != "delete" || lock != "normal" {
		t.Fatalf("initializer observed unsafe fallback state: journal=%s lock=%s", mode, lock)
	}
}

func checkRetainedFallbackStore(t *testing.T, s *Store, at time.Time) {
	t.Helper()
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if s.reader != nil || s.readDB() != s.db {
		t.Fatal("fallback opened an isolated WAL reader")
	}
	rows, err := s.Requests(context.Background(), identityFilter(at))
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0].RequestID != "retained" || rows.Rows[0].TenantID == nil ||
		*rows.Rows[0].TenantID != "a" || rows.Rows[0].UserName != "Alice" {
		t.Fatalf("fallback lost the cold WAL database contents: %+v error=%v", rows, err)
	}
	assertHistoryIntegrity(t, s)
}

func TestHistoryWriterInitializationDowngradesColdWALBeforeSchema(t *testing.T) {
	db, at := coldWALWriterFixture(t)
	attempts := 0
	s, supported, err := initializeHistoryWriter(db, false, func(db *sql.DB) (*Store, error) {
		attempts++
		checkHistoryDeleteInitialization(t, db)
		return openStore(db)
	})
	if err != nil || s == nil || supported || attempts != 1 {
		t.Fatalf("unsupported WAL initialization: store=%v supported=%t attempts=%d error=%v", s != nil, supported, attempts, err)
	}
	checkRetainedFallbackStore(t, s, at)
}

func TestHistoryWriterInitializationRetriesEarlyMappingFailureOnce(t *testing.T) {
	db, at := coldWALWriterFixture(t)
	attempts := 0
	s, supported, err := initializeHistoryWriter(db, true, func(db *sql.DB) (*Store, error) {
		attempts++
		if attempts == 1 {
			return nil, fmt.Errorf("initial schema access: %w", sqlite3.IOERR_SHMMAP)
		}
		checkHistoryDeleteInitialization(t, db)
		return openStore(db)
	})
	if err != nil || s == nil || supported || attempts != 2 {
		t.Fatalf("early mapping recovery: store=%v supported=%t attempts=%d error=%v", s != nil, supported, attempts, err)
	}
	checkRetainedFallbackStore(t, s, at)
}

func TestHistoryWriterInitializationPreservesOtherIOError(t *testing.T) {
	db, _ := coldWALWriterFixture(t)
	attempts := 0
	s, _, err := initializeHistoryWriter(db, true, func(*sql.DB) (*Store, error) {
		attempts++
		return nil, fmt.Errorf("write failure: %w", sqlite3.IOERR_WRITE)
	})
	if s != nil || attempts != 1 || !errors.Is(err, sqlite3.IOERR_WRITE) {
		t.Fatalf("unrelated I/O failure was swallowed or retried: store=%v attempts=%d error=%v", s != nil, attempts, err)
	}
}

func TestHistoryWriterInitializationDoesNotLoopMappingFailures(t *testing.T) {
	db, _ := coldWALWriterFixture(t)
	attempts := 0
	s, _, err := initializeHistoryWriter(db, true, func(*sql.DB) (*Store, error) {
		attempts++
		return nil, fmt.Errorf("repeated mapping failure: %w", sqlite3.IOERR_SHMMAP)
	})
	if s != nil || attempts != 2 || !errors.Is(err, sqlite3.IOERR_SHMMAP) {
		t.Fatalf("mapping failure retry was not bounded: store=%v attempts=%d error=%v", s != nil, attempts, err)
	}
	checkHistoryDeleteInitialization(t, db)
}
