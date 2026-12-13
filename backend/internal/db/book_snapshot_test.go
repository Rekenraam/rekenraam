package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openBookSnapshotPools is a writer with a probe table and the read-only pool
// over the same WAL file.
func openBookSnapshotPools(t *testing.T) (writer, reader *sql.DB) {
	t.Helper()
	url := SQLiteFileURL(filepath.Join(t.TempDir(), "rekenraam.sqlite"))
	writer, err := Open(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	_, err = writer.Exec(`CREATE TABLE snapshot_probe (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)
	reader, err = OpenReadOnly(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reader.Close()) })
	return writer, reader
}

func countProbeRows(t *testing.T, source interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) int {
	t.Helper()
	var count int
	require.NoError(t, source.QueryRowContext(context.Background(), `SELECT count(*) FROM snapshot_probe`).Scan(&count))
	return count
}

func insertProbeRow(t *testing.T, writer *sql.DB) {
	t.Helper()
	_, err := writer.Exec(`INSERT INTO snapshot_probe DEFAULT VALUES`)
	require.NoError(t, err)
}

// Every read through the handle, including a reader's own transaction and one
// left open beside another query, sees the state the snapshot started on while
// the single writer commits. A fresh read after it sees the commit.
func TestBookSnapshotReadsOneStateWhileTheWriterCommits(t *testing.T) {
	t.Parallel()
	writer, reader := openBookSnapshotPools(t)
	insertProbeRow(t, writer)

	err := withBookSnapshot(context.Background(), reader, func(ctx context.Context, snapshot *sql.DB) error {
		assert.Equal(t, 1, countProbeRows(t, snapshot))
		insertProbeRow(t, writer)
		assert.Equal(t, 1, countProbeRows(t, snapshot), "a commit after the snapshot started is not seen")
		assert.Equal(t, 2, countProbeRows(t, reader), "another reader sees the commit")

		nested, err := snapshot.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		require.NoError(t, err)
		assert.Equal(t, 1, countProbeRows(t, nested), "a reader's own transaction keeps the snapshot")
		assert.Equal(t, 1, countProbeRows(t, snapshot), "beside it, the handle reads the same state")
		require.NoError(t, nested.Commit())
		assert.Equal(t, 1, countProbeRows(t, snapshot), "ending the nested transaction keeps the snapshot")
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, 2, countProbeRows(t, reader))
}

// The handle refuses writes even when the pinned connection is the writer's,
// and the writer's connection is writable again afterwards.
func TestBookSnapshotRefusesWritesOnAnyPool(t *testing.T) {
	t.Parallel()
	writer, reader := openBookSnapshotPools(t)
	for name, pool := range map[string]*sql.DB{"reader": reader, "writer": writer} {
		err := withBookSnapshot(context.Background(), pool, func(_ context.Context, snapshot *sql.DB) error {
			_, err := snapshot.Exec(`INSERT INTO snapshot_probe DEFAULT VALUES`)
			require.Error(t, err, name)
			assert.Contains(t, err.Error(), "readonly", name)
			return nil
		})
		require.NoError(t, err, name)
	}
	insertProbeRow(t, writer)
	assert.Equal(t, 1, countProbeRows(t, writer), "the writer's own connection writes after its snapshot")
	var queryOnly int
	require.NoError(t, writer.QueryRow(`PRAGMA query_only`).Scan(&queryOnly))
	assert.Zero(t, queryOnly)
}

// A cancelled read returns its connection to the pool outside any
// transaction, so the next snapshot is a new state.
func TestBookSnapshotReleasesItsConnectionOnCancellation(t *testing.T) {
	t.Parallel()
	writer, reader := openBookSnapshotPools(t)
	reader.SetMaxOpenConns(1)

	ctx, cancel := context.WithCancel(context.Background())
	err := withBookSnapshot(ctx, reader, func(_ context.Context, snapshot *sql.DB) error {
		assert.Equal(t, 1, reader.Stats().InUse)
		cancel()
		var count int
		return snapshot.QueryRowContext(ctx, `SELECT count(*) FROM snapshot_probe`).Scan(&count)
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, reader.Stats().InUse)
	insertProbeRow(t, writer)
	err = withBookSnapshot(context.Background(), reader, func(_ context.Context, snapshot *sql.DB) error {
		assert.Equal(t, 1, countProbeRows(t, snapshot), "the connection left no transaction behind")
		return nil
	})
	require.NoError(t, err)
}

// A reader that leaves rows, a prepared statement or its own transaction
// open does not pin the WAL after the snapshot returns: a running statement
// keeps SQLite's read mark even after ROLLBACK, and on a discarded connection
// it could never be finalized. The writer can truncate the WAL afterwards and
// the abandoned objects close cleanly.
func TestBookSnapshotReleasesTheWALWhenAReaderLeavesStatementsOpen(t *testing.T) {
	t.Parallel()
	for _, leak := range []string{"rows", "prepared statement", "nested transaction"} {
		t.Run(leak, func(t *testing.T) {
			t.Parallel()
			writer, reader := openBookSnapshotPools(t)
			insertProbeRow(t, writer)
			insertProbeRow(t, writer)

			var leaked interface{ Close() error }
			var keptTx *sql.Tx
			err := withBookSnapshot(context.Background(), reader, func(ctx context.Context, snapshot *sql.DB) error {
				var rows *sql.Rows
				var err error
				switch leak {
				case "rows":
					rows, err = snapshot.Query(`SELECT id FROM snapshot_probe`)
				case "prepared statement":
					var statement *sql.Stmt
					statement, err = snapshot.Prepare(`SELECT id FROM snapshot_probe`)
					require.NoError(t, err)
					rows, err = statement.Query()
				case "nested transaction":
					var tx *sql.Tx
					tx, err = snapshot.BeginTx(ctx, nil)
					require.NoError(t, err)
					keptTx = tx
					rows, err = tx.Query(`SELECT id FROM snapshot_probe`)
				}
				require.NoError(t, err)
				require.True(t, rows.Next(), "the reader stops after one row")
				leaked = rows
				return nil
			})
			require.NoError(t, err)

			insertProbeRow(t, writer)
			var busy, logFrames, checkpointed int
			require.NoError(t, writer.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed))
			assert.Zero(t, busy, "no reader still holds the snapshot's WAL read mark")
			assert.Zero(t, logFrames, "the WAL was truncated")
			assert.NoError(t, leaked.Close(), "closing the abandoned rows later is harmless")
			assert.Equal(t, 3, countProbeRows(t, reader), "the pool reads the current state")
			if keptTx != nil {
				// The snapshot's end rolls the kept transaction back.
				require.Eventually(t, func() bool {
					_, err := keptTx.Query(`SELECT id FROM snapshot_probe`)
					return errors.Is(err, sql.ErrTxDone)
				}, 5*time.Second, time.Millisecond, "a transaction kept past the read cannot reach the pooled connection")
			}
		})
	}
}

// A statement kept past the read is refused with an error: its native
// statement was finalized when the snapshot ended, and running it would crash
// the process. database/sql closes a statement itself once it has rolled
// back the transaction it was prepared on, but that rollback runs
// asynchronously; the driver statement, kept here directly, is the guard that
// holds either way.
func TestBookSnapshotRefusesAStatementKeptPastTheRead(t *testing.T) {
	t.Parallel()
	_, reader := openBookSnapshotPools(t)
	var keptDriver driver.Stmt
	var keptDriverTx driver.Tx
	var keptTx *sql.Stmt
	err := withBookSnapshot(context.Background(), reader, func(ctx context.Context, snapshot *sql.DB) error {
		conn, err := snapshot.Conn(ctx)
		require.NoError(t, err)
		require.NoError(t, conn.Raw(func(raw any) error {
			keptDriver, err = raw.(driver.ConnPrepareContext).PrepareContext(ctx, `SELECT count(*) FROM snapshot_probe`)
			if err != nil {
				return err
			}
			keptDriverTx, err = raw.(driver.ConnBeginTx).BeginTx(ctx, driver.TxOptions{})
			return err
		}))
		require.NoError(t, conn.Close())
		tx, err := snapshot.BeginTx(ctx, nil)
		require.NoError(t, err)
		keptTx, err = tx.Prepare(`SELECT count(*) FROM snapshot_probe`)
		require.NoError(t, err)
		var count int
		require.NoError(t, keptTx.QueryRow().Scan(&count), "the statement works inside the read")
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, -1, keptDriver.NumInput())
	_, err = keptDriver.(driver.StmtQueryContext).QueryContext(context.Background(), nil)
	require.ErrorIs(t, err, errBookSnapshotFinished)
	_, err = keptDriver.(driver.StmtExecContext).ExecContext(context.Background(), nil)
	require.ErrorIs(t, err, errBookSnapshotFinished)
	assert.NoError(t, keptDriver.Close())
	require.ErrorIs(t, keptDriverTx.Commit(), errBookSnapshotFinished, "a late commit is not reported as done")
	assert.NoError(t, keptDriverTx.Rollback())

	// database/sql or the driver refuses, depending on whether the rollback
	// has run yet; either way the call errors instead of crashing.
	_, err = keptTx.Query()
	assert.Error(t, err)
	_, err = keptTx.Exec()
	assert.Error(t, err)
	assert.NoError(t, keptTx.Close())
}

// A reader that panics with rows open still releases the WAL: the cleanup
// runs while the panic unwinds, before the pool discards the connection.
func TestBookSnapshotReleasesTheWALWhenAReaderPanics(t *testing.T) {
	t.Parallel()
	writer, reader := openBookSnapshotPools(t)
	insertProbeRow(t, writer)
	insertProbeRow(t, writer)

	var leaked *sql.Rows
	recovered := func() (value any) {
		defer func() { value = recover() }()
		_ = withBookSnapshot(context.Background(), reader, func(_ context.Context, snapshot *sql.DB) error {
			rows, err := snapshot.Query(`SELECT id FROM snapshot_probe`)
			require.NoError(t, err)
			require.True(t, rows.Next())
			leaked = rows
			panic("reader failed mid-row")
		})
		return nil
	}()
	require.Equal(t, "reader failed mid-row", recovered, "the panic still reaches the caller")

	insertProbeRow(t, writer)
	var busy, logFrames, checkpointed int
	require.NoError(t, writer.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed))
	assert.Zero(t, busy, "no reader still holds the snapshot's WAL read mark")
	assert.Zero(t, logFrames, "the WAL was truncated")
	assert.NoError(t, leaked.Close())
	assert.Equal(t, 3, countProbeRows(t, reader))
}

// Rows kept past the read answer their column metadata without touching the
// finalized native statement, whether they came from the handle or from a
// prepared statement.
func TestBookSnapshotKeptRowsAnswerColumnTypes(t *testing.T) {
	t.Parallel()
	writer, reader := openBookSnapshotPools(t)
	insertProbeRow(t, writer)
	insertProbeRow(t, writer)
	var kept []*sql.Rows
	err := withBookSnapshot(context.Background(), reader, func(_ context.Context, snapshot *sql.DB) error {
		rows, err := snapshot.Query(`SELECT id FROM snapshot_probe`)
		require.NoError(t, err)
		statement, err := snapshot.Prepare(`SELECT id FROM snapshot_probe`)
		require.NoError(t, err)
		prepared, err := statement.Query()
		require.NoError(t, err)
		for _, open := range []*sql.Rows{rows, prepared} {
			require.True(t, open.Next())
			kept = append(kept, open)
		}
		return nil
	})
	require.NoError(t, err)
	for _, rows := range kept {
		types, err := rows.ColumnTypes()
		require.NoError(t, err)
		require.Len(t, types, 1)
		assert.Equal(t, "id", types[0].Name())
		assert.False(t, rows.Next(), "the finalized statement has no more rows")
		assert.NoError(t, rows.Close())
	}
}

// A nested transaction must begin with a context sharing read's Done channel,
// the only proof that it ends with the snapshot. Anything else is refused,
// because database/sql would keep its waiter running past the snapshot: Begin,
// a foreign context, a detached one, and a child with its own cancellation,
// which Go cannot tell apart from a detached cancel.
func TestBookSnapshotRefusesTransactionsOutsideItsContext(t *testing.T) {
	t.Parallel()
	_, reader := openBookSnapshotPools(t)
	foreign, cancelForeign := context.WithCancel(context.Background())
	defer cancelForeign()
	err := withBookSnapshot(context.Background(), reader, func(ctx context.Context, snapshot *sql.DB) error {
		detached, cancelDetached := context.WithCancel(context.WithoutCancel(ctx))
		defer cancelDetached()
		timed, cancelTimed := context.WithTimeout(ctx, time.Minute)
		defer cancelTimed()
		for name, begin := range map[string]func() (*sql.Tx, error){
			"Begin":                     snapshot.Begin,
			"a foreign context":         func() (*sql.Tx, error) { return snapshot.BeginTx(foreign, nil) },
			"read's context, detached":  func() (*sql.Tx, error) { return snapshot.BeginTx(context.WithoutCancel(ctx), nil) },
			"a detached cancel":         func() (*sql.Tx, error) { return snapshot.BeginTx(detached, nil) },
			"a child with its own time": func() (*sql.Tx, error) { return snapshot.BeginTx(timed, nil) },
		} {
			tx, err := begin()
			if tx != nil {
				require.NoError(t, tx.Rollback(), name)
			}
			require.ErrorIs(t, err, errBookSnapshotForeignContext, name)
		}
		type traceKey struct{}
		tx, err := snapshot.BeginTx(context.WithValue(ctx, traceKey{}, "home"), nil)
		require.NoError(t, err, "a context that only adds values to read's is accepted")
		return tx.Commit()
	})
	require.NoError(t, err)
}

// A nested transaction a reader forgets to end is rolled back when the
// snapshot ends, so database/sql's transaction waiter does not outlive it.
func TestBookSnapshotEndsForgottenNestedTransactions(t *testing.T) {
	t.Parallel()
	_, reader := openBookSnapshotPools(t)
	var forgotten *sql.Tx
	err := withBookSnapshot(context.Background(), reader, func(ctx context.Context, snapshot *sql.DB) error {
		var err error
		forgotten, err = snapshot.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		require.NoError(t, err)
		assert.Equal(t, 0, countProbeRows(t, forgotten))
		return nil
	})
	require.NoError(t, err)
	// A query probes without ending the transaction: database/sql answers
	// ErrTxDone only once its waiter has rolled the transaction back.
	require.Eventually(t, func() bool {
		_, err := forgotten.Query(`SELECT 1`)
		return errors.Is(err, sql.ErrTxDone)
	}, 5*time.Second, time.Millisecond, "the snapshot's end rolls the transaction back")
}
