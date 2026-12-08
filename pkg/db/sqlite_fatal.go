package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime/debug"
	"time"

	sqlite "modernc.org/sqlite"
)

// OpenSQLite opens a SQLite database through Pulse's shared fatal-panic driver
// boundary. Any panic escaping modernc.org/sqlite (including runtime.sigpanic)
// terminates the process immediately with diagnostic stderr output instead of
// unwinding through database/sql with tx.closemu.RLock() held, which would
// self-deadlock deferred tx.Rollback() forever while retaining SQLite's WAL
// write lock, or letting an outer recover() resume on an indeterminate SQLite
// VM state.
func OpenSQLite(dsn string) (*sql.DB, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("sqlite.NewConnector", r, debug.Stack())
		}
	}()

	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(NewFatalConnector(base)), nil
}

// NewFatalConnector wraps a database/sql/driver.Connector so that any panic
// escaping the underlying driver across connect, conn, tx, stmt, rows, or
// result calls logs diagnostics to stderr and terminates the process nonzero
// before database/sql cleanup can deadlock or an outer recover can swallow it.
func NewFatalConnector(base driver.Connector) driver.Connector {
	if base == nil {
		return nil
	}
	if existing, ok := base.(*fatalConnector); ok {
		return existing
	}
	return &fatalConnector{base: base}
}

var (
	fatalStoragePanicExitTimeout           = 2 * time.Second
	fatalStoragePanicWriter      io.Writer = os.Stderr
)

func fatalStoragePanic(op string, recovered any, stack []byte) {
	// Ensure termination cannot block indefinitely if stderr is backed by a
	// stalled or full logging pipe while SQLite locks remain held.
	time.AfterFunc(fatalStoragePanicExitTimeout, func() {
		os.Exit(2)
	})
	_, _ = fmt.Fprintf(
		fatalStoragePanicWriter,
		"FATAL: sqlite driver panic during %s: %v\n%s\n",
		op,
		recovered,
		stack,
	)
	os.Exit(2)
}

type fatalConnector struct {
	base driver.Connector
}

func (c *fatalConnector) Connect(ctx context.Context) (driver.Conn, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("connector.Connect", r, debug.Stack())
		}
	}()
	conn, err := c.base.Connect(ctx)
	if err != nil || conn == nil {
		return nil, err
	}
	return &fatalConn{base: conn}, nil
}

func (c *fatalConnector) Driver() driver.Driver {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("connector.Driver", r, debug.Stack())
		}
	}()
	return &fatalDriver{base: c.base.Driver()}
}

type fatalDriver struct {
	base driver.Driver
}

func (d *fatalDriver) Open(name string) (driver.Conn, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("driver.Open", r, debug.Stack())
		}
	}()
	conn, err := d.base.Open(name)
	if err != nil || conn == nil {
		return nil, err
	}
	return &fatalConn{base: conn}, nil
}

type fatalConn struct {
	base driver.Conn
}

var (
	_ driver.Conn               = (*fatalConn)(nil)
	_ driver.ConnPrepareContext = (*fatalConn)(nil)
	_ driver.ConnBeginTx        = (*fatalConn)(nil)
	_ driver.ExecerContext      = (*fatalConn)(nil)
	_ driver.QueryerContext     = (*fatalConn)(nil)
	_ driver.Pinger             = (*fatalConn)(nil)
	_ driver.SessionResetter    = (*fatalConn)(nil)
	_ driver.Validator          = (*fatalConn)(nil)
	_ sqlite.DBStatus           = (*fatalConn)(nil)
)

func (c *fatalConn) Unwrap() driver.Conn {
	return c.base
}

func (c *fatalConn) Status(op sqlite.DBStatusOp, reset bool) (current, high int, err error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Status", r, debug.Stack())
		}
	}()
	st, ok := c.base.(sqlite.DBStatus)
	if !ok {
		return 0, 0, fmt.Errorf("sqlite driver does not support DBStatus")
	}
	return st.Status(op, reset)
}

func (c *fatalConn) Deserialize(buf []byte) error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Deserialize", r, debug.Stack())
		}
	}()
	d, ok := c.base.(interface{ Deserialize([]byte) error })
	if !ok {
		return fmt.Errorf("sqlite driver does not support Deserialize")
	}
	return d.Deserialize(buf)
}

func (c *fatalConn) Serialize() ([]byte, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Serialize", r, debug.Stack())
		}
	}()
	s, ok := c.base.(interface{ Serialize() ([]byte, error) })
	if !ok {
		return nil, fmt.Errorf("sqlite driver does not support Serialize")
	}
	return s.Serialize()
}

func (c *fatalConn) Prepare(query string) (driver.Stmt, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Prepare", r, debug.Stack())
		}
	}()
	stmt, err := c.base.Prepare(query)
	if err != nil || stmt == nil {
		return nil, err
	}
	return &fatalStmt{base: stmt}, nil
}

func (c *fatalConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.PrepareContext", r, debug.Stack())
		}
	}()
	if pc, ok := c.base.(driver.ConnPrepareContext); ok {
		stmt, err := pc.PrepareContext(ctx, query)
		if err != nil || stmt == nil {
			return nil, err
		}
		return &fatalStmt{base: stmt}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stmt, err := c.base.Prepare(query)
	if err != nil || stmt == nil {
		return nil, err
	}
	return &fatalStmt{base: stmt}, nil
}

func (c *fatalConn) Close() error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Close", r, debug.Stack())
		}
	}()
	return c.base.Close()
}

func (c *fatalConn) Begin() (driver.Tx, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Begin", r, debug.Stack())
		}
	}()
	tx, err := c.base.Begin()
	if err != nil || tx == nil {
		return nil, err
	}
	return &fatalTx{base: tx}, nil
}

func (c *fatalConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.BeginTx", r, debug.Stack())
		}
	}()
	if bt, ok := c.base.(driver.ConnBeginTx); ok {
		tx, err := bt.BeginTx(ctx, opts)
		if err != nil || tx == nil {
			return nil, err
		}
		return &fatalTx{base: tx}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tx, err := c.base.Begin()
	if err != nil || tx == nil {
		return nil, err
	}
	return &fatalTx{base: tx}, nil
}

func (c *fatalConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.ExecContext", r, debug.Stack())
		}
	}()
	ec, ok := c.base.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	res, err := ec.ExecContext(ctx, query, args)
	if err != nil || res == nil {
		return nil, err
	}
	return &fatalResult{base: res}, nil
}

func (c *fatalConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.QueryContext", r, debug.Stack())
		}
	}()
	qc, ok := c.base.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	rows, err := qc.QueryContext(ctx, query, args)
	if err != nil || rows == nil {
		return nil, err
	}
	return &fatalRows{base: rows}, nil
}

func (c *fatalConn) Ping(ctx context.Context) error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.Ping", r, debug.Stack())
		}
	}()
	if p, ok := c.base.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *fatalConn) ResetSession(ctx context.Context) error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.ResetSession", r, debug.Stack())
		}
	}()
	if sr, ok := c.base.(driver.SessionResetter); ok {
		return sr.ResetSession(ctx)
	}
	return nil
}

func (c *fatalConn) IsValid() bool {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("conn.IsValid", r, debug.Stack())
		}
	}()
	if v, ok := c.base.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

type fatalTx struct {
	base driver.Tx
}

func (t *fatalTx) Commit() error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("tx.Commit", r, debug.Stack())
		}
	}()
	return t.base.Commit()
}

func (t *fatalTx) Rollback() error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("tx.Rollback", r, debug.Stack())
		}
	}()
	return t.base.Rollback()
}

type fatalStmt struct {
	base driver.Stmt
}

var (
	_ driver.Stmt             = (*fatalStmt)(nil)
	_ driver.StmtExecContext  = (*fatalStmt)(nil)
	_ driver.StmtQueryContext = (*fatalStmt)(nil)
)

func (s *fatalStmt) Close() error {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("stmt.Close", r, debug.Stack())
		}
	}()
	return s.base.Close()
}

func (s *fatalStmt) NumInput() int {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("stmt.NumInput", r, debug.Stack())
		}
	}()
	return s.base.NumInput()
}

func (s *fatalStmt) Exec(args []driver.Value) (driver.Result, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("stmt.Exec", r, debug.Stack())
		}
	}()
	res, err := s.base.Exec(args)
	if err != nil || res == nil {
		return nil, err
	}
	return &fatalResult{base: res}, nil
}

func (s *fatalStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("stmt.ExecContext", r, debug.Stack())
		}
	}()
	if ec, ok := s.base.(driver.StmtExecContext); ok {
		res, err := ec.ExecContext(ctx, args)
		if err != nil || res == nil {
			return nil, err
		}
		return &fatalResult{base: res}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res, err := s.base.Exec(namedValuesToValues(args))
	if err != nil || res == nil {
		return nil, err
	}
	return &fatalResult{base: res}, nil
}

func (s *fatalStmt) Query(args []driver.Value) (driver.Rows, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("stmt.Query", r, debug.Stack())
		}
	}()
	rows, err := s.base.Query(args)
	if err != nil || rows == nil {
		return nil, err
	}
	return &fatalRows{base: rows}, nil
}

func (s *fatalStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	defer func() {
		if r := recover(); r != nil {
			fatalStoragePanic("stmt.QueryContext", r, debug.Stack())
		}
	}()
	if qc, ok := s.base.(driver.StmtQueryContext); ok {
		rows, err := qc.QueryContext(ctx, args)
		if err != nil || rows == nil {
			return nil, err
		}
		return &fatalRows{base: rows}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := s.base.Query(namedValuesToValues(args))
	if err != nil || rows == nil {
		return nil, err
	}
	return &fatalRows{base: rows}, nil
}

func namedValuesToValues(named []driver.NamedValue) []driver.Value {
	if len(named) == 0 {
		return nil
	}
	vals := make([]driver.Value, len(named))
	for i, nv := range named {
		vals[i] = nv.Value
	}
	return vals
}

type fatalResult struct {
	base driver.Result
}

func (r *fatalResult) LastInsertId() (int64, error) {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("result.LastInsertId", rec, debug.Stack())
		}
	}()
	return r.base.LastInsertId()
}

func (r *fatalResult) RowsAffected() (int64, error) {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("result.RowsAffected", rec, debug.Stack())
		}
	}()
	return r.base.RowsAffected()
}

type fatalRows struct {
	base driver.Rows
}

var (
	_ driver.Rows                           = (*fatalRows)(nil)
	_ driver.RowsColumnTypeDatabaseTypeName = (*fatalRows)(nil)
	_ driver.RowsColumnTypeLength           = (*fatalRows)(nil)
	_ driver.RowsColumnTypeNullable         = (*fatalRows)(nil)
	_ driver.RowsColumnTypePrecisionScale   = (*fatalRows)(nil)
	_ driver.RowsColumnTypeScanType         = (*fatalRows)(nil)
)

var anyReflectType = reflect.TypeOf((*any)(nil)).Elem()

func (r *fatalRows) Columns() []string {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.Columns", rec, debug.Stack())
		}
	}()
	return r.base.Columns()
}

func (r *fatalRows) Close() error {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.Close", rec, debug.Stack())
		}
	}()
	return r.base.Close()
}

func (r *fatalRows) Next(dest []driver.Value) error {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.Next", rec, debug.Stack())
		}
	}()
	return r.base.Next(dest)
}

func (r *fatalRows) ColumnTypeDatabaseTypeName(index int) string {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.ColumnTypeDatabaseTypeName", rec, debug.Stack())
		}
	}()
	if c, ok := r.base.(driver.RowsColumnTypeDatabaseTypeName); ok {
		return c.ColumnTypeDatabaseTypeName(index)
	}
	return ""
}

func (r *fatalRows) ColumnTypeLength(index int) (int64, bool) {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.ColumnTypeLength", rec, debug.Stack())
		}
	}()
	if c, ok := r.base.(driver.RowsColumnTypeLength); ok {
		return c.ColumnTypeLength(index)
	}
	return 0, false
}

func (r *fatalRows) ColumnTypeNullable(index int) (bool, bool) {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.ColumnTypeNullable", rec, debug.Stack())
		}
	}()
	if c, ok := r.base.(driver.RowsColumnTypeNullable); ok {
		return c.ColumnTypeNullable(index)
	}
	return false, false
}

func (r *fatalRows) ColumnTypePrecisionScale(index int) (int64, int64, bool) {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.ColumnTypePrecisionScale", rec, debug.Stack())
		}
	}()
	if c, ok := r.base.(driver.RowsColumnTypePrecisionScale); ok {
		return c.ColumnTypePrecisionScale(index)
	}
	return 0, 0, false
}

func (r *fatalRows) ColumnTypeScanType(index int) reflect.Type {
	defer func() {
		if rec := recover(); rec != nil {
			fatalStoragePanic("rows.ColumnTypeScanType", rec, debug.Stack())
		}
	}()
	if c, ok := r.base.(driver.RowsColumnTypeScanType); ok {
		return c.ColumnTypeScanType(index)
	}
	return anyReflectType
}
