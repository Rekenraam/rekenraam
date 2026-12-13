package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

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

	err := withBookSnapshot(context.Background(), reader, func(snapshot *sql.DB) error {
		assert.Equal(t, 1, countProbeRows(t, snapshot))
		insertProbeRow(t, writer)
		assert.Equal(t, 1, countProbeRows(t, snapshot), "a commit after the snapshot started is not seen")
		assert.Equal(t, 2, countProbeRows(t, reader), "another reader sees the commit")

		nested, err := snapshot.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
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
		err := withBookSnapshot(context.Background(), pool, func(snapshot *sql.DB) error {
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

// A cancelled read or one that leaves rows open returns its connection to the
// pool outside any transaction, so the next snapshot is a new state.
func TestBookSnapshotReleasesItsConnectionOnCancellationAndOpenRows(t *testing.T) {
	t.Parallel()
	writer, reader := openBookSnapshotPools(t)
	reader.SetMaxOpenConns(1)

	ctx, cancel := context.WithCancel(context.Background())
	err := withBookSnapshot(ctx, reader, func(snapshot *sql.DB) error {
		assert.Equal(t, 1, reader.Stats().InUse)
		cancel()
		var count int
		return snapshot.QueryRowContext(ctx, `SELECT count(*) FROM snapshot_probe`).Scan(&count)
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, reader.Stats().InUse)
	insertProbeRow(t, writer)

	err = withBookSnapshot(context.Background(), reader, func(snapshot *sql.DB) error {
		assert.Equal(t, 1, countProbeRows(t, snapshot), "the connection left no transaction behind")
		rows, err := snapshot.Query(`SELECT id FROM snapshot_probe`)
		require.NoError(t, err)
		require.True(t, rows.Next())
		return nil // rows left open
	})
	require.NoError(t, err)
	insertProbeRow(t, writer)
	assert.Equal(t, 2, countProbeRows(t, reader), "open rows did not keep the snapshot alive")
	err = withBookSnapshot(context.Background(), reader, func(snapshot *sql.DB) error {
		assert.Equal(t, 2, countProbeRows(t, snapshot))
		return nil
	})
	require.NoError(t, err)
}
