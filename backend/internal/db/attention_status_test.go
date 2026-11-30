package db_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/testdb"
)

func TestAttentionStatusReadsLatestOutcomesPerKindOfWork(t *testing.T) {
	t.Parallel()
	database, _ := testdb.Open(t)
	_, err := database.Exec(`INSERT INTO users(id,username,password_hash,is_owner,created_at,updated_at) VALUES(1,'owner','hash',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
 INSERT INTO books(id,code,name,owner_user_id,created_at,updated_at,updated_by_user_id) VALUES(1,'personal','Personal',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',1);
 INSERT INTO commodities(id,book_id,code,kind,is_builtin,created_at,created_by_user_id) VALUES
 (10,1,'EUR','currency',1,'2026-01-01T00:00:00Z',1),(11,1,'USD','currency',1,'2026-01-01T00:00:00Z',1),(12,1,'GBP','currency',1,'2026-01-01T00:00:00Z',1);`)
	require.NoError(t, err)
	repository := db.NewAttentionRepository(database)
	ctx := context.Background()
	// 2026-02-08 23:30 UTC is already 2026-02-09 in Amsterdam.
	now := time.Date(2026, 2, 8, 23, 30, 0, 0, time.UTC)

	fresh, err := repository.Status(ctx, 1, now)
	require.NoError(t, err)
	assert.Equal(t, "UTC", fresh.TimeZone, "an owner without preferences reads UTC")
	assert.Nil(t, fresh.BackupPolicy)
	assert.False(t, fresh.Backups.LastSuccessAt.Valid)
	assert.Empty(t, fresh.Backups.LatestStatus)
	assert.Empty(t, fresh.MarketSources, "seeded providers a book never used are not listed")
	assert.Empty(t, fresh.Connections)

	_, err = database.Exec(`INSERT INTO user_preferences(user_id,time_zone,created_at,created_by_user_id,updated_at,updated_by_user_id) VALUES(1,'Europe/Amsterdam','2026-01-01T00:00:00Z',1,'2026-01-01T00:00:00Z',1);
 INSERT INTO backup_policies(book_id,enabled,retention_count,retention_max_age_days,created_at,updated_at) VALUES(1,1,7,30,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
 -- A failure before the last success is retired; one after it is shown.
 INSERT INTO backup_runs(book_id,trigger,occurrence_key,status,target_path,finished_at,created_at,updated_at) VALUES
 (1,'scheduled','a','failed','a','2026-02-01T03:15:00Z','2026-02-01T03:15:00Z','2026-02-01T03:15:00Z'),
 (1,'scheduled','b','completed','b','2026-02-02T03:15:00Z','2026-02-02T03:15:00Z','2026-02-02T03:15:00Z');
 INSERT INTO self_check_runs(book_id,trigger,status,warning_check_count,started_at,finished_at,created_at) VALUES
 (1,'manual','warning',1,'2026-02-01T08:00:00Z','2026-02-01T08:01:00Z','2026-02-01T08:00:00Z');
 INSERT INTO self_check_runs(book_id,trigger,status,started_at,finished_at,created_at) VALUES
 (1,'manual','errored','2026-02-03T08:00:00Z','2026-02-03T08:00:30Z','2026-02-03T08:00:00Z');
 -- ECB: its last run succeeded, but a pair's latest attempt there failed.
 -- Frankfurter: a failed run then a newer success (recovered).
 -- Yahoo: only an assignment in effect on the owner's day, never run.
 -- Twelve Data: only an assignment that ended the owner's yesterday.
 INSERT INTO market_data_ingest_runs(book_id,source_id,trigger,status,started_at,finished_at) VALUES
 (1,2,'manual','succeeded','2026-02-04T16:00:00Z','2026-02-04T16:01:00Z'),
 (1,3,'manual','failed','2026-02-04T09:00:00Z','2026-02-04T09:00:10Z'),
 (1,3,'manual','succeeded','2026-02-05T09:00:00Z','2026-02-05T09:00:10Z');
 INSERT INTO pricing_refresh_state(book_id,base_commodity_id,quote_commodity_id,source_id,last_attempt_at,last_error,updated_at,last_success_at) VALUES
 (1,11,10,2,'2026-02-04T16:00:30Z','provider timeout','2026-02-04T16:00:30Z','2026-02-03T16:00:30Z'),
 (1,12,10,2,'2026-02-04T16:00:40Z',NULL,'2026-02-04T16:00:40Z','2026-02-04T16:00:40Z'),
 (1,11,10,3,'2026-02-05T09:00:05Z',NULL,'2026-02-05T09:00:05Z','2026-02-05T09:00:05Z');
 INSERT INTO pricing_source_assignments(book_id,base_commodity_id,quote_commodity_id,source_id,priority,status,effective_from,effective_to,created_at,created_by_user_id) VALUES
 (1,11,10,8,1,'active','2026-02-09','2026-03-31','2026-01-01T00:00:00Z',1);
 INSERT INTO pricing_source_assignments(book_id,base_commodity_id,quote_commodity_id,source_id,priority,status,effective_from,effective_to,created_at,created_by_user_id) VALUES
 (1,12,10,7,1,'active','2026-01-01','2026-02-08','2026-01-01T00:00:00Z',1);
 INSERT INTO import_connections(id,book_id,source_kind,display_name,secret_ciphertext,last_fetch_status,last_fetched_at,created_at,updated_at) VALUES
 (21,1,'trading212','Failed broker','test-only','failed','2026-02-06T10:00:00Z','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z'),
 (22,1,'trading212','Ready broker','test-only','ready','2026-02-06T11:00:00Z','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
 INSERT INTO import_batches(book_id,source_kind,status,source_meta_json,created_at,connection_id) VALUES
 (1,'trading212','committed','{"fetch_status":"ready"}','2026-02-05T10:00:00Z',21),
 (1,'trading212','previewing','{"fetch_status":"failed"}','2026-02-06T10:00:00Z',21);`)
	require.NoError(t, err)

	status, err := repository.Status(ctx, 1, now)
	require.NoError(t, err)
	assert.Equal(t, "Europe/Amsterdam", status.TimeZone)
	require.NotNil(t, status.BackupPolicy)
	assert.Equal(t, 7, status.BackupPolicy.RetentionCount)
	assert.Equal(t, int64(30), status.BackupPolicy.RetentionMaxAgeDays.Int64)
	assert.Equal(t, "2026-02-02T03:15:00Z", status.Backups.LastSuccessAt.String)
	assert.False(t, status.Backups.LastFailureAt.Valid, "an older failure is retired by a newer success")
	assert.Equal(t, "completed", status.Backups.LatestStatus)

	assert.Equal(t, "2026-02-01T08:01:00Z", status.SelfCheck.LastSuccessAt.String, "a warning run finished its checks")
	assert.Equal(t, "2026-02-03T08:00:30Z", status.SelfCheck.LastFailureAt.String)

	assert.Equal(t, "2026-02-05T09:00:10Z", status.Refresh.LastSuccessAt.String)
	assert.False(t, status.Refresh.LastFailureAt.Valid)

	require.Len(t, status.MarketSources, 3)
	byCode := map[string]db.AttentionMarketSource{}
	for _, source := range status.MarketSources {
		byCode[source.Code] = source
	}
	assert.NotContains(t, byCode, "twelve_data", "an assignment that has ended is not in use")
	ecb := byCode["ecb_euro_reference_rates"]
	assert.Equal(t, "2026-02-04T16:00:40Z", ecb.State.LastSuccessAt.String, "success is the last pair ECB itself served, not its run")
	assert.Equal(t, "2026-02-04T16:00:30Z", ecb.State.LastFailureAt.String, "a pair still failing there is a failure, as the refresh count says")
	frankfurter := byCode["frankfurter"]
	assert.Equal(t, "2026-02-05T09:00:05Z", frankfurter.State.LastSuccessAt.String)
	assert.False(t, frankfurter.State.LastFailureAt.Valid, "a recovered source shows its success alone")
	yahoo := byCode["yahoo_finance"]
	assert.Equal(t, "yahoo_finance", yahoo.ProviderKey)
	assert.False(t, yahoo.State.LastSuccessAt.Valid)
	assert.Empty(t, yahoo.State.LatestStatus)

	require.Len(t, status.Connections, 2)
	failed, ready := status.Connections[0], status.Connections[1]
	assert.Equal(t, "Failed broker", failed.Name)
	assert.Equal(t, "2026-02-05T10:00:00Z", failed.State.LastSuccessAt.String, "the last download that finished")
	assert.Equal(t, "2026-02-06T10:00:00Z", failed.State.LastFailureAt.String)
	assert.Equal(t, "2026-02-06T11:00:00Z", ready.State.LastSuccessAt.String)
	assert.False(t, ready.State.LastFailureAt.Valid)

	assert.Zero(t, status.StagedFileBatches, "a committed broker download is not staged")

	// A refresh records its download on a batch, never on the connection.
	_, err = database.Exec(`INSERT INTO market_data_ingest_runs(book_id,source_id,trigger,status,started_at) VALUES (1,3,'manual','running','2026-02-07T09:00:00Z');
 INSERT INTO import_batches(id,book_id,source_kind,status,source_meta_json,created_at,connection_id) VALUES
 (31,1,'trading212','previewing','{"fetch_status":"fetching"}','2026-02-07T10:00:00Z',22),
 (32,1,'csv','previewing','{}','2026-02-07T10:00:00Z',NULL);
 INSERT INTO import_staged_rows(batch_id,book_id,row_index,dedupe_fingerprint,dedupe_status) VALUES
 (31,1,0,'online','new'),(32,1,0,'file','new');`)
	require.NoError(t, err)
	status, err = repository.Status(ctx, 1, now)
	require.NoError(t, err)
	assert.True(t, status.Refresh.Running)
	for _, source := range status.MarketSources {
		assert.Equal(t, source.Code == "frankfurter", source.State.Running, source.Code)
	}
	assert.True(t, status.Connections[1].State.Running)
	assert.Equal(t, "ready", status.Connections[1].State.LatestStatus, "the connection row itself is untouched")
	assert.Equal(t, 1, status.StagedFileBatches, "the staged broker download is not a file import")

	// The shared count sees the same download in flight.
	record, err := repository.Read(ctx, 1, "connections")
	require.NoError(t, err)
	assert.Equal(t, "running", record.Status)

	// Deleting a connection unlinks its batches; a staged download stays a
	// download, never a file import (Rekenraam/rekenraam#22 review).
	_, err = database.Exec(`DELETE FROM import_connections WHERE id=22`)
	require.NoError(t, err)
	status, err = repository.Status(ctx, 1, now)
	require.NoError(t, err)
	assert.Equal(t, 1, status.StagedFileBatches, "an unlinked broker download is not a file import")
}

// A failed attempt keeps the provider's last success: Review shows when it
// last served and that it now fails (Rekenraam/rekenraam#22 review).
func TestAttentionStatusKeepsAProviderSuccessAfterAFailure(t *testing.T) {
	t.Parallel()
	database, _ := testdb.Open(t)
	_, err := database.Exec(`INSERT INTO users(id,username,password_hash,is_owner,created_at,updated_at) VALUES(1,'owner','hash',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
 INSERT INTO books(id,code,name,owner_user_id,created_at,updated_at,updated_by_user_id) VALUES(1,'personal','Personal',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',1);
 INSERT INTO commodities(id,book_id,code,kind,is_builtin,created_at,created_by_user_id) VALUES
 (10,1,'EUR','currency',1,'2026-01-01T00:00:00Z',1),(11,1,'USD','currency',1,'2026-01-01T00:00:00Z',1);`)
	require.NoError(t, err)
	ctx := context.Background()
	pricing := db.NewPricingRepository(database)
	// Each attempt belongs to a refresh run; run ids follow the order in
	// which the runs started.
	run := func(startedAt string) int64 {
		t.Helper()
		record, err := pricing.RecordRefreshRun(ctx, 1, 3, "manual", "running", startedAt, "", 0, 0, 0, "")
		require.NoError(t, err)
		return record.ID
	}
	attemptIn := func(runID int64, at, failure, servedDate string) {
		t.Helper()
		require.NoError(t, pricing.UpsertRefreshState(ctx, db.PricingRefreshStateSpec{BookID: 1, BaseCommodityID: 11, QuoteCommodityID: 10, SourceID: 3,
			RunID: runID, LastAttemptAt: at, LastError: failure, UpdatedAt: at,
			LastSuccessDate: sql.NullString{String: servedDate, Valid: servedDate != ""}}))
	}
	attempt := func(at, failure string) { t.Helper(); attemptIn(run(at), at, failure, "") }
	attempt("2026-02-04T09:00:00Z", "")
	attempt("2026-02-05T09:00:00Z", "provider timeout")

	status, err := db.NewAttentionRepository(database).Status(ctx, 1, time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, status.MarketSources, 1)
	frankfurter := status.MarketSources[0].State
	assert.Equal(t, "2026-02-04T09:00:00Z", frankfurter.LastSuccessAt.String)
	assert.Equal(t, "2026-02-05T09:00:00Z", frankfurter.LastFailureAt.String)

	attempt("2026-02-06T09:00:00Z", "")
	status, err = db.NewAttentionRepository(database).Status(ctx, 1, time.Date(2026, 2, 6, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, "2026-02-06T09:00:00Z", status.MarketSources[0].State.LastSuccessAt.String)
	assert.False(t, status.MarketSources[0].State.LastFailureAt.Valid)

	// Overlapping refreshes: an older attempt written after a newer one
	// moves nothing backwards.
	older11, older12 := run("2026-02-07T11:00:00Z"), run("2026-02-07T12:00:00Z")
	attempt("2026-02-07T13:00:00Z", "")
	attemptIn(older12, "2026-02-07T12:00:00Z", "", "")
	attemptIn(older11, "2026-02-07T11:00:00Z", "provider timeout", "")
	status, err = db.NewAttentionRepository(database).Status(ctx, 1, time.Date(2026, 2, 7, 14, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, "2026-02-07T13:00:00Z", status.MarketSources[0].State.LastSuccessAt.String, "a late older success is not the last one")
	assert.False(t, status.MarketSources[0].State.LastFailureAt.Valid, "a late older failure is not the latest attempt")
	// A late older success still counts when the newer attempt failed.
	older12 = run("2026-02-08T12:00:00Z")
	attempt("2026-02-08T13:00:00Z", "provider timeout")
	attemptIn(older12, "2026-02-08T12:00:00Z", "", "")
	status, err = db.NewAttentionRepository(database).Status(ctx, 1, time.Date(2026, 2, 8, 14, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, "2026-02-08T12:00:00Z", status.MarketSources[0].State.LastSuccessAt.String)
	assert.Equal(t, "2026-02-08T13:00:00Z", status.MarketSources[0].State.LastFailureAt.String)
	var attemptAt, lastError string
	require.NoError(t, database.QueryRow(`SELECT last_attempt_at, coalesce(last_error,'') FROM pricing_refresh_state`).Scan(&attemptAt, &lastError))
	assert.Equal(t, "2026-02-08T13:00:00Z", attemptAt)
	assert.Equal(t, "provider timeout", lastError)

	// Two refreshes started in the same second: the one started first fails
	// after the later one succeeded. Whole-second times tie, so the run
	// order decides.
	first, second := run("2026-02-09T09:00:00Z"), run("2026-02-09T09:00:00Z")
	attemptIn(second, "2026-02-09T09:00:00Z", "", "2026-02-09")
	attemptIn(first, "2026-02-09T09:00:00Z", "provider timeout", "")
	status, err = db.NewAttentionRepository(database).Status(ctx, 1, time.Date(2026, 2, 9, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.False(t, status.MarketSources[0].State.LastFailureAt.Valid, "the earlier run's late failure is not the latest attempt")
	refresh, err := db.NewAttentionRepository(database).Read(ctx, 1, "refresh")
	require.NoError(t, err)
	assert.Zero(t, refresh.Count, "the shared attention count stays clear")

	// One backfill run serves several days of a pair, all at its start
	// time; each later day it serves is the latest.
	backfill := run("2026-02-10T09:00:00Z")
	for _, day := range []string{"2026-02-08", "2026-02-09", "2026-02-10"} {
		attemptIn(backfill, "2026-02-10T09:00:00Z", "", day)
	}
	states, err := pricing.ListRefreshState(ctx, 1)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "2026-02-10", states[0].LastSuccessDate.String)
}
