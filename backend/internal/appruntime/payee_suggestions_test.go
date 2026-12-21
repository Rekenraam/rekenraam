package appruntime

import (
	"context"
	"database/sql"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	sqlite "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

// A payee lookup reads the book's whole payee history to rank by use
// (https://github.com/Rekenraam/rekenraam/issues/182), so it reads from the WAL reader: a save made meanwhile never waits for it.
// The writer-pool control proves the pause would hold a save back if the
// lookup ran on the writer.
func TestPayeeSuggestionsAllowConcurrentTransactionSave(t *testing.T) {
	for _, writerControl := range []bool{false, true} {
		name := "runtime"
		if writerControl {
			name = "writer_pool_control"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			r := openLedgerSnapshotTestRuntime(t, ctx, writerControl)
			client, saveBody, wantPostings := seedLedgerOverlapBook(t, ctx, r.Handler())

			for _, lookup := range []string{"/api/v1/payees/suggestions", "/api/v1/payees/suggestions?q=shop"} {
				barrier := watchPayeeUsageReads(t, ctx, r.readOnly)
				suggestions := client.startRequest(ctx, http.MethodGet, lookup, "")
				release := barrier.await(t, ctx, suggestions)
				// Check the writer before the save starts: once it has, the
				// save itself may hold the connection.
				if !writerControl {
					require.Zero(t, r.database.Stats().InUse, "the lookup should leave the writer free")
				}
				waits := r.database.Stats().WaitCount

				save := client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", saveBody)
				if writerControl {
					require.Eventually(t, func() bool {
						return r.database.Stats().WaitCount > waits
					}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
					require.Empty(t, save, "the save cannot respond while the lookup holds the writer")
					close(release)
					saved := awaitRuntimeResponse(t, ctx, save)
					require.Equal(t, http.StatusCreated, saved.Code, saved.Body.String())
				} else {
					checkRuntimeSavedJournal(t, ctx, client, awaitRuntimeResponse(t, ctx, save), wantPostings)
					require.Empty(t, suggestions, "the save and read-back must finish while the lookup is paused")
					close(release)
				}
				finished := awaitRuntimeResponse(t, ctx, suggestions)
				require.Equal(t, http.StatusOK, finished.Code, finished.Body.String())
			}
		})
	}
}

// watchPayeeUsageReads pauses the first statement that reads transactions'
// payees while SQLite prepares it on pool: the payee usage read. The pool's
// sole connection is checked out until the test releases it.
func watchPayeeUsageReads(t *testing.T, ctx context.Context, pool *sql.DB) *snapshotBarrier {
	t.Helper()
	b := &snapshotBarrier{paused: make(chan chan struct{})}
	conn, err := pool.Conn(ctx)
	require.NoError(t, err)
	var armed atomic.Bool
	armed.Store(true)
	err = conn.Raw(func(raw any) error {
		raw.(*sqlite.SQLiteConn).RegisterAuthorizer(func(op int, table, column, _ string) int {
			if op != sqlite.SQLITE_READ || table != "transaction_versions" || column != "payee_id" || !armed.CompareAndSwap(true, false) {
				return sqlite.SQLITE_OK
			}
			release := make(chan struct{})
			select {
			case b.paused <- release:
			case <-ctx.Done():
				return sqlite.SQLITE_DENY
			}
			select {
			case <-release:
			case <-ctx.Done():
				return sqlite.SQLITE_DENY
			}
			return sqlite.SQLITE_OK
		})
		return nil
	})
	require.NoError(t, conn.Close())
	require.NoError(t, err)
	require.Equal(t, 1, pool.Stats().OpenConnections)
	return b
}
