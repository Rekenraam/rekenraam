package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"sync"

	sqlite "github.com/mattn/go-sqlite3"
)

// WithBookSnapshot runs read with a database handle pinned to one read
// transaction on one connection of the repository's pool. Every repository
// built over the handle reads the same committed state of the book, however
// many services and queries a composed page spans, while the single writer
// keeps committing (https://github.com/Rekenraam/rekenraam/issues/162).
//
// The handle is a *sql.DB so existing repositories can read through it
// unchanged:
//   - Every connection it hands out is the pinned connection, inside the one
//     transaction. Nothing a repository does on it starts or ends that
//     transaction: a BeginTx on the handle is a nested scope whose Commit and
//     Rollback do nothing, so a reader that takes its own snapshot keeps the
//     outer one.
//   - The connection is query_only while pinned, so a write through the handle
//     fails instead of joining a transaction that is rolled back.
//   - The handle is valid only inside read. When read returns, every rows,
//     statement or transaction it left open is closed natively before the
//     rollback: a running statement keeps its WAL read mark after ROLLBACK,
//     and on a discarded connection it could never be finalized, so the WAL
//     could not be checkpointed. This also runs while a panic in read
//     unwinds. Anything kept past read, including a prepared statement, is
//     refused with an error, and kept rows answer their column types without
//     the finalized statement.
//   - read gets a context that ends with the snapshot. A transaction it
//     begins with that context and forgets to end is then rolled back by
//     database/sql, whose waiter would otherwise run until the caller's
//     context ends. A nested transaction must begin with that context or one
//     that only adds values to it (sharing its Done channel); any other,
//     including Begin's background one or a child with its own timeout, is
//     refused.
//
// read runs on the calling goroutine and must not share the handle with
// another goroutine: the pinned connection is one SQLite connection.
func (r *TransactionRepository) WithBookSnapshot(ctx context.Context, read func(ctx context.Context, snapshot *sql.DB) error) error {
	return withBookSnapshot(ctx, r.database, read)
}

func withBookSnapshot(ctx context.Context, pool *sql.DB, read func(context.Context, *sql.DB) error) error {
	conn, err := pool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open book snapshot connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	var readErr error
	err = conn.Raw(func(raw any) (cleanupErr error) {
		native, ok := raw.(*sqlite.SQLiteConn)
		if !ok {
			return fmt.Errorf("book snapshot needs a native SQLite connection, got %T", raw)
		}
		restore, err := pinQueryOnly(ctx, native)
		if err != nil {
			return err
		}
		// Deferred whatever the pool's _txlock says: a snapshot takes no lock.
		if _, err := native.ExecContext(ctx, `BEGIN DEFERRED`, nil); err != nil {
			return errors.Join(fmt.Errorf("begin book snapshot: %w", err), discardOnFailure(restore()))
		}
		pinned := &pinnedSnapshot{native: native}
		snapshot := sql.OpenDB(snapshotConnector{conn: snapshotConn{pinned: pinned}})
		// read's context ends with the snapshot, so database/sql rolls back
		// any transaction read began with it and forgot to end, instead of
		// leaving its waiter running until the caller's context ends.
		readCtx, endRead := context.WithCancel(ctx)
		pinned.readDone = readCtx.Done()
		// Deferred so it also runs while a panic in read unwinds, before Raw
		// discards the connection: a statement left running on a discarded
		// connection could never be finalized and would pin the WAL.
		defer func() {
			cleanupErr = releaseBookSnapshot(ctx, native, pinned, snapshot, restore)
			// Last, once nothing native is left: the rollbacks this starts
			// reach only the finished handle's no-op transactions.
			endRead()
		}()
		// A deferred transaction takes its WAL snapshot at its first read; take
		// it here so the state read sees is the state when read starts.
		var tables int
		readErr = snapshot.QueryRowContext(readCtx, `SELECT count(*) FROM sqlite_schema`).Scan(&tables)
		if readErr != nil {
			readErr = fmt.Errorf("establish book snapshot: %w", readErr)
		} else {
			readErr = read(readCtx, snapshot)
		}
		return nil
	})
	return errors.Join(readErr, err)
}

// releaseBookSnapshot ends a snapshot. Closing the handle finalizes what
// database/sql still owns. Rows, a prepared statement or a transaction a
// reader left open keep their statement running, and a running statement holds
// the WAL read mark even after ROLLBACK; on a closed connection it could never
// be finalized. finish closes them natively first. A connection still inside
// the transaction, still query_only or with a statement it could not finalize
// must not return to its pool.
func releaseBookSnapshot(ctx context.Context, native *sqlite.SQLiteConn, pinned *pinnedSnapshot, snapshot *sql.DB, restore func() error) error {
	closeErr := snapshot.Close()
	leaked := snapshot.Stats().OpenConnections > 0
	finishErr := pinned.finish()
	if leaked {
		slog.Default().ErrorContext(ctx, "db: book snapshot reader left rows, a statement or a transaction open; closed them")
	}
	_, rollbackErr := native.ExecContext(context.Background(), `ROLLBACK`, nil)
	return errors.Join(closeErr, discardOnFailure(finishErr), discardOnFailure(rollbackErr), discardOnFailure(restore()))
}

// pinQueryOnly makes the connection refuse writes and returns how to restore
// its earlier setting. The read-only pool is already query_only; the writer
// is not, and a test or fallback may pin its connection.
func pinQueryOnly(ctx context.Context, native *sqlite.SQLiteConn) (func() error, error) {
	rows, err := native.QueryContext(ctx, `PRAGMA query_only`, nil)
	if err != nil {
		return nil, fmt.Errorf("read book snapshot query_only: %w", err)
	}
	values := []driver.Value{nil}
	err = rows.Next(values)
	closeErr := rows.Close()
	if err != nil || closeErr != nil {
		return nil, fmt.Errorf("read book snapshot query_only: %w", errors.Join(err, closeErr))
	}
	previous, ok := values[0].(int64)
	if !ok {
		return nil, fmt.Errorf("read book snapshot query_only: unexpected %T", values[0])
	}
	if previous != 0 {
		return func() error { return nil }, nil
	}
	if _, err := native.ExecContext(ctx, `PRAGMA query_only = 1`, nil); err != nil {
		return nil, fmt.Errorf("pin book snapshot query_only: %w", err)
	}
	return func() error {
		// The request may be cancelled by now; the reset must still run.
		_, err := native.ExecContext(context.Background(), `PRAGMA query_only = 0`, nil)
		return err
	}, nil
}

// discardOnFailure reports a failed cleanup as a bad connection, so the pool
// closes the connection instead of reusing it in an unknown state.
func discardOnFailure(err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(driver.ErrBadConn, err)
}

type snapshotConnector struct{ conn snapshotConn }

func (c snapshotConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c snapshotConnector) Driver() driver.Driver                        { return snapshotDriver{} }

type snapshotDriver struct{}

func (snapshotDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("a book snapshot handle opens no connections of its own")
}

// pinnedSnapshot is the pinned connection and every native statement the
// handle has handed out on it, so none outlives the snapshot.
type pinnedSnapshot struct {
	native *sqlite.SQLiteConn
	// readDone is the Done channel of read's context, which teardown closes.
	readDone <-chan struct{}

	mu       sync.Mutex
	finished bool
	open     []io.Closer
}

var errBookSnapshotFinished = errors.New("book snapshot handle used after its read returned")

// use runs open on the native connection while the snapshot is live and
// remembers what it returns. Closing it twice is harmless: the native rows
// and statement ignore a second Close.
func use[T io.Closer](p *pinnedSnapshot, open func(*sqlite.SQLiteConn) (T, error)) (T, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var zero T
	if p.finished {
		return zero, errors.Join(driver.ErrBadConn, errBookSnapshotFinished)
	}
	opened, err := open(p.native)
	if err != nil {
		return zero, err
	}
	p.open = append(p.open, opened)
	return opened, nil
}

// finish closes every rows and statement still open, newest first, and
// refuses any later use of the handle.
func (p *pinnedSnapshot) finish() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.finished = true
	var errs []error
	for index := len(p.open) - 1; index >= 0; index-- {
		errs = append(errs, p.open[index].Close())
	}
	p.open = nil
	return errors.Join(errs...)
}

func (p *pinnedSnapshot) live() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return errors.Join(driver.ErrBadConn, errBookSnapshotFinished)
	}
	return nil
}

// snapshotConn is the pinned connection as the snapshot handle sees it. The
// handle may hold several of these at once (a reader's nested transaction
// beside another query); they are the same SQLite connection, used in turn by
// the one goroutine that reads.
type snapshotConn struct{ pinned *pinnedSnapshot }

var (
	_ driver.Conn               = snapshotConn{}
	_ driver.ConnBeginTx        = snapshotConn{}
	_ driver.ConnPrepareContext = snapshotConn{}
	_ driver.QueryerContext     = snapshotConn{}
	_ driver.ExecerContext      = snapshotConn{}
	_ driver.Pinger             = snapshotConn{}
	_ driver.SessionResetter    = snapshotConn{}
	_ driver.Validator          = snapshotConn{}
)

func (c snapshotConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}
func (c snapshotConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	statement, err := use(c.pinned, func(native *sqlite.SQLiteConn) (driver.Stmt, error) { return native.PrepareContext(ctx, query) })
	if err != nil {
		return nil, err
	}
	return snapshotStmt{pinned: c.pinned, native: statement}, nil
}
func (c snapshotConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := use(c.pinned, func(native *sqlite.SQLiteConn) (driver.Rows, error) { return native.QueryContext(ctx, query, args) })
	if err != nil {
		return nil, err
	}
	return snapshotRows{pinned: c.pinned, native: rows}, nil
}
func (c snapshotConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.pinned.live(); err != nil {
		return nil, err
	}
	return c.pinned.native.ExecContext(ctx, query, args)
}
func (c snapshotConn) Ping(ctx context.Context) error {
	if err := c.pinned.live(); err != nil {
		return err
	}
	return c.pinned.native.Ping(ctx)
}

// Close leaves the pinned connection to withBookSnapshot.
func (snapshotConn) Close() error                       { return nil }
func (snapshotConn) ResetSession(context.Context) error { return nil }
func (c snapshotConn) IsValid() bool                    { return c.pinned.live() == nil }
func (c snapshotConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c snapshotConn) BeginTx(ctx context.Context, _ driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.pinned.live(); err != nil {
		return nil, err
	}
	// database/sql watches a transaction until its context ends, and only a
	// context that shares read's Done channel provably ends with the snapshot:
	// read's own, or one that only adds values. A child with its own
	// cancellation may have been detached first (WithCancel over
	// WithoutCancel), which Go gives no way to tell apart, so it is refused
	// too. Otherwise the watcher would outlive the snapshot.
	if ctx.Done() != c.pinned.readDone {
		return nil, errBookSnapshotForeignContext
	}
	return nestedSnapshotTx{pinned: c.pinned}, nil
}

// snapshotStmt is a statement prepared on the pinned connection. database/sql
// keeps a statement prepared inside a reader's transaction for as long as the
// reader holds it, but finish finalizes the native statement when the
// snapshot ends, and running a finalized native statement crashes the process.
// Each run therefore checks, under the lock finish takes, that the snapshot is
// still live.
type snapshotStmt struct {
	pinned *pinnedSnapshot
	native driver.Stmt
}

var (
	_ driver.StmtExecContext  = snapshotStmt{}
	_ driver.StmtQueryContext = snapshotStmt{}
)

func (s snapshotStmt) Close() error { return s.native.Close() }
func (s snapshotStmt) NumInput() int {
	if s.pinned.live() != nil {
		// Unknown: database/sql leaves the count to the run, which refuses.
		return -1
	}
	return s.native.NumInput()
}
func (s snapshotStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), valuesToNamed(args))
}
func (s snapshotStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), valuesToNamed(args))
}
func (s snapshotStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return whileLive(s.pinned, func() (driver.Result, error) {
		return s.native.(driver.StmtExecContext).ExecContext(ctx, args)
	})
}
func (s snapshotStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := whileLive(s.pinned, func() (driver.Rows, error) {
		return s.native.(driver.StmtQueryContext).QueryContext(ctx, args)
	})
	if err != nil {
		return nil, err
	}
	return snapshotRows{pinned: s.pinned, native: rows}, nil
}

// snapshotRows are rows read on the pinned connection. database/sql keeps
// rows a reader did not close open after the read, but finish closes their
// native rows, and the native column metadata reads the finalized statement.
// Columns, Next and Close are safe on closed native rows; the column types
// answer from the live statement only.
type snapshotRows struct {
	pinned *pinnedSnapshot
	native driver.Rows
}

type nativeColumnTypes interface {
	driver.RowsColumnTypeDatabaseTypeName
	driver.RowsColumnTypeNullable
	driver.RowsColumnTypeScanType
}

var _ nativeColumnTypes = snapshotRows{}

func (r snapshotRows) Columns() []string              { return r.native.Columns() }
func (r snapshotRows) Close() error                   { return r.native.Close() }
func (r snapshotRows) Next(dest []driver.Value) error { return r.native.Next(dest) }
func (r snapshotRows) ColumnTypeDatabaseTypeName(index int) string {
	name, _ := whileLive(r.pinned, func() (string, error) {
		return r.native.(nativeColumnTypes).ColumnTypeDatabaseTypeName(index), nil
	})
	return name
}
func (r snapshotRows) ColumnTypeNullable(index int) (nullable, ok bool) {
	_, _ = whileLive(r.pinned, func() (struct{}, error) {
		nullable, ok = r.native.(nativeColumnTypes).ColumnTypeNullable(index)
		return struct{}{}, nil
	})
	return nullable, ok
}
func (r snapshotRows) ColumnTypeScanType(index int) reflect.Type {
	scanType, err := whileLive(r.pinned, func() (reflect.Type, error) {
		return r.native.(nativeColumnTypes).ColumnTypeScanType(index), nil
	})
	if err != nil {
		return reflect.TypeFor[any]()
	}
	return scanType
}

// whileLive runs fn only while the snapshot is live, holding the lock finish
// takes, so the native statement cannot be finalized mid-call.
func whileLive[T any](p *pinnedSnapshot, fn func() (T, error)) (T, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		var zero T
		return zero, errors.Join(driver.ErrBadConn, errBookSnapshotFinished)
	}
	return fn()
}

func valuesToNamed(args []driver.Value) []driver.NamedValue {
	named := make([]driver.NamedValue, len(args))
	for index, value := range args {
		named[index] = driver.NamedValue{Ordinal: index + 1, Value: value}
	}
	return named
}

// nestedSnapshotTx is a reader's own transaction inside the book snapshot: it
// already reads one state, so there is nothing to begin, commit or roll back.
// A commit after the snapshot ended is refused rather than reported as done.
type nestedSnapshotTx struct{ pinned *pinnedSnapshot }

func (t nestedSnapshotTx) Commit() error { return t.pinned.live() }
func (nestedSnapshotTx) Rollback() error { return nil }

var errBookSnapshotForeignContext = errors.New("a book snapshot transaction must begin with the context read received, or one that only adds values to it")
