package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"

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
//   - The handle is valid only inside read; it is closed when read returns.
//
// read runs on the calling goroutine and must not share the handle with
// another goroutine: the pinned connection is one SQLite connection.
func (r *TransactionRepository) WithBookSnapshot(ctx context.Context, read func(snapshot *sql.DB) error) error {
	return withBookSnapshot(ctx, r.database, read)
}

func withBookSnapshot(ctx context.Context, pool *sql.DB, read func(*sql.DB) error) error {
	conn, err := pool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open book snapshot connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	var readErr error
	leaked := false
	err = conn.Raw(func(raw any) error {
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
		snapshot := sql.OpenDB(snapshotConnector{conn: snapshotConn{native: native}})
		// A deferred transaction takes its WAL snapshot at its first read; take
		// it here so the state read sees is the state when read starts.
		var tables int
		readErr = snapshot.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema`).Scan(&tables)
		if readErr != nil {
			readErr = fmt.Errorf("establish book snapshot: %w", readErr)
		} else {
			readErr = read(snapshot)
		}
		// Closing the handle finalizes every statement it prepared. Rows or a
		// transaction a reader left open keep their statement running, and a
		// running statement holds the WAL snapshot even after ROLLBACK.
		closeErr := snapshot.Close()
		leaked = snapshot.Stats().OpenConnections > 0
		// A connection still inside the transaction or still query_only must
		// not return to its pool.
		_, rollbackErr := native.ExecContext(context.Background(), `ROLLBACK`, nil)
		err = errors.Join(closeErr, discardOnFailure(rollbackErr), discardOnFailure(restore()))
		if err == nil && leaked {
			return driver.ErrBadConn
		}
		return err
	})
	if leaked && err == driver.ErrBadConn {
		// The read itself finished; only its connection is retired.
		slog.Default().ErrorContext(ctx, "db: book snapshot reader left rows or a transaction open; connection discarded")
		err = nil
	}
	return errors.Join(readErr, err)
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

// snapshotConn is the pinned connection as the snapshot handle sees it. The
// handle may hold several of these at once (a reader's nested transaction
// beside another query); they are the same SQLite connection, used in turn by
// the one goroutine that reads.
type snapshotConn struct{ native *sqlite.SQLiteConn }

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

func (c snapshotConn) Prepare(query string) (driver.Stmt, error) { return c.native.Prepare(query) }
func (c snapshotConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	return c.native.PrepareContext(ctx, query)
}
func (c snapshotConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.native.QueryContext(ctx, query, args)
}
func (c snapshotConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.native.ExecContext(ctx, query, args)
}
func (c snapshotConn) Ping(ctx context.Context) error { return c.native.Ping(ctx) }

// Close leaves the pinned connection to withBookSnapshot.
func (snapshotConn) Close() error                       { return nil }
func (snapshotConn) ResetSession(context.Context) error { return nil }
func (snapshotConn) IsValid() bool                      { return true }
func (snapshotConn) Begin() (driver.Tx, error)          { return nestedSnapshotTx{}, nil }
func (snapshotConn) BeginTx(ctx context.Context, _ driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nestedSnapshotTx{}, nil
}

// nestedSnapshotTx is a reader's own transaction inside the book snapshot: it
// already reads one state, so there is nothing to begin, commit or roll back.
type nestedSnapshotTx struct{}

func (nestedSnapshotTx) Commit() error   { return nil }
func (nestedSnapshotTx) Rollback() error { return nil }
