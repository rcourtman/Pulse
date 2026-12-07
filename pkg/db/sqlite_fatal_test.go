package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sqlite "modernc.org/sqlite"
)

type panicMode string

const (
	panicOnQuerySetup  panicMode = "query_setup"
	panicOnRowsNext    panicMode = "rows_next"
	panicBlockedStderr panicMode = "blocked_stderr"
)

type blockingWriter struct{}

func (blockingWriter) Write([]byte) (int, error) {
	select {}
}

type panickingConnector struct {
	mode panicMode
}

func (c *panickingConnector) Connect(context.Context) (driver.Conn, error) {
	return &panickingConn{mode: c.mode}, nil
}

func (c *panickingConnector) Driver() driver.Driver {
	return &panickingDriver{mode: c.mode}
}

type panickingDriver struct {
	mode panicMode
}

func (d *panickingDriver) Open(string) (driver.Conn, error) {
	return &panickingConn{mode: d.mode}, nil
}

type panickingConn struct {
	mode panicMode
}

func (c *panickingConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *panickingConn) Close() error                        { return nil }
func (c *panickingConn) Begin() (driver.Tx, error)           { return &noopTx{}, nil }
func (c *panickingConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &noopTx{}, nil
}
func (c *panickingConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	if c.mode == panicOnQuerySetup || c.mode == panicBlockedStderr {
		panic("injected sqlite query setup panic")
	}
	return &panickingRows{}, nil
}

type noopTx struct{}

func (noopTx) Commit() error   { return nil }
func (noopTx) Rollback() error { return nil }

type panickingRows struct{}

func (*panickingRows) Columns() []string { return []string{"v"} }
func (*panickingRows) Close() error      { return nil }
func (*panickingRows) Next([]driver.Value) error {
	panic("injected sqlite rows.Next panic")
}

func TestFatalConnectorHelperProcess(t *testing.T) {
	mode := panicMode(os.Getenv("PULSE_TEST_SQLITE_FATAL_MODE"))
	if mode == "" {
		return
	}
	if mode == panicBlockedStderr {
		fatalStoragePanicExitTimeout = 100 * time.Millisecond
		fatalStoragePanicWriter = blockingWriter{}
	}

	db := sql.OpenDB(NewFatalConnector(&panickingConnector{mode: mode}))
	defer db.Close()

	// Wrap in an outer recover() (matching background workers like
	// active_persistence.go) AND a deferred tx.Rollback() (the exact pattern
	// that deadlocks on database/sql's tx.closemu.Lock when a driver panics).
	func() {
		defer func() {
			if r := recover(); r != nil {
				_, _ = os.Stderr.WriteString("UNEXPECTED: outer recover caught driver panic\n")
				os.Exit(99)
			}
		}()

		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			_, _ = os.Stderr.WriteString("begin failed: " + err.Error() + "\n")
			os.Exit(98)
		}
		defer func() { _ = tx.Rollback() }()

		rows, err := tx.QueryContext(context.Background(), "SELECT 1")
		if err != nil {
			_, _ = os.Stderr.WriteString("query failed: " + err.Error() + "\n")
			os.Exit(97)
		}
		defer rows.Close()

		for rows.Next() {
			var v int
			_ = rows.Scan(&v)
		}
		if err := rows.Err(); err != nil && !errors.Is(err, io.EOF) {
			_, _ = os.Stderr.WriteString("rows err: " + err.Error() + "\n")
			os.Exit(96)
		}
	}()

	_, _ = os.Stderr.WriteString("UNEXPECTED: helper exited normally without fatal termination\n")
	os.Exit(95)
}

func runFatalSubprocess(t *testing.T, mode panicMode) (int, string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFatalConnectorHelperProcess$")
	cmd.Env = append(os.Environ(), "PULSE_TEST_SQLITE_FATAL_MODE="+string(mode))
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("subprocess timed out (likely deadlocked on tx.closemu): output=%s", string(out))
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected nonzero exit from fatal driver panic, got err=%v output=%s", err, string(out))
	}
	return exitErr.ExitCode(), string(out)
}

func TestFatalConnectorTerminatesProcessOnQuerySetupPanic(t *testing.T) {
	t.Parallel()

	code, output := runFatalSubprocess(t, panicOnQuerySetup)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; output:\n%s", code, output)
	}
	if !strings.Contains(output, "FATAL: sqlite driver panic during conn.QueryContext") {
		t.Fatalf("expected fatal query-setup header in stderr, got:\n%s", output)
	}
	if !strings.Contains(output, "injected sqlite query setup panic") {
		t.Fatalf("expected panic value in stderr, got:\n%s", output)
	}
	if strings.Contains(output, "UNEXPECTED:") {
		t.Fatalf("driver panic escaped fatal boundary:\n%s", output)
	}
}

func TestFatalConnectorTerminatesProcessOnRowsNextPanic(t *testing.T) {
	t.Parallel()

	code, output := runFatalSubprocess(t, panicOnRowsNext)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; output:\n%s", code, output)
	}
	if !strings.Contains(output, "FATAL: sqlite driver panic during rows.Next") {
		t.Fatalf("expected fatal rows.Next header in stderr, got:\n%s", output)
	}
	if !strings.Contains(output, "injected sqlite rows.Next panic") {
		t.Fatalf("expected panic value in stderr, got:\n%s", output)
	}
	if strings.Contains(output, "UNEXPECTED:") {
		t.Fatalf("driver panic escaped fatal boundary:\n%s", output)
	}
}

func TestFatalConnectorTerminatesEvenWhenStderrBlocks(t *testing.T) {
	t.Parallel()

	code, output := runFatalSubprocess(t, panicBlockedStderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; output:\n%s", code, output)
	}
	if strings.Contains(output, "UNEXPECTED:") {
		t.Fatalf("driver panic escaped fatal boundary:\n%s", output)
	}
}

func TestOpenSQLiteSupportsTransactionsRollbackAndDeserialize(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "fatal_wrapper.db")
	db, err := OpenSQLite(dbPath + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	// Normal commit persists.
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTx commit: %v", err)
	}
	if _, err := tx.ExecContext(context.Background(), `INSERT INTO kv (k, v) VALUES ('a', '1')`); err != nil {
		_ = tx.Rollback()
		t.Fatalf("insert a: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// Normal rollback discards uncommitted rows.
	tx2, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTx rollback: %v", err)
	}
	if _, err := tx2.ExecContext(context.Background(), `INSERT INTO kv (k, v) VALUES ('b', '2')`); err != nil {
		_ = tx2.Rollback()
		t.Fatalf("insert b: %v", err)
	}
	if err := tx2.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	var count int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM kv`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("count after rollback = %d, want 1", count)
	}

	// Verify Serialize/Deserialize and sqlite.DBStatus forwarding through
	// conn.Raw (used by unifiedresources read-only snapshot loader and
	// pkg/metrics diagnostics).
	var rawBytes []byte
	srcConn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("src db.Conn: %v", err)
	}
	if err := srcConn.Raw(func(driverConn any) error {
		st, ok := driverConn.(sqlite.DBStatus)
		if !ok {
			return errors.New("missing sqlite.DBStatus on fatalConn")
		}
		if _, _, statusErr := st.Status(sqlite.DBStatusCacheUsed, false); statusErr != nil {
			return statusErr
		}
		s, ok := driverConn.(interface{ Serialize() ([]byte, error) })
		if !ok {
			return errors.New("missing Serialize on fatalConn")
		}
		var serErr error
		rawBytes, serErr = s.Serialize()
		return serErr
	}); err != nil {
		_ = srcConn.Close()
		t.Fatalf("Serialize/Status: %v", err)
	}
	_ = srcConn.Close()

	if len(rawBytes) >= 20 && rawBytes[18] == 2 && rawBytes[19] == 2 {
		rawBytes[18] = 1
		rawBytes[19] = 1
	}

	memDB, err := OpenSQLite(":memory:?_pragma=query_only(1)")
	if err != nil {
		t.Fatalf("OpenSQLite :memory:: %v", err)
	}
	defer memDB.Close()
	memDB.SetMaxOpenConns(1)

	memConn, err := memDB.Conn(context.Background())
	if err != nil {
		t.Fatalf("memDB.Conn: %v", err)
	}
	if err := memConn.Raw(func(driverConn any) error {
		d, ok := driverConn.(interface{ Deserialize([]byte) error })
		if !ok {
			return errors.New("missing Deserialize on fatalConn")
		}
		return d.Deserialize(rawBytes)
	}); err != nil {
		_ = memConn.Close()
		t.Fatalf("Deserialize: %v", err)
	}
	_ = memConn.Close()

	var val string
	if err := memDB.QueryRowContext(context.Background(), `SELECT v FROM kv WHERE k = 'a'`).Scan(&val); err != nil {
		t.Fatalf("query deserialized db: %v", err)
	}
	if val != "1" {
		t.Fatalf("deserialized value = %q, want %q", val, "1")
	}
}
