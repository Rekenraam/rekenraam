package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// Import commits run as durable background work (#154). These tests drive
// the real worker over an isolated database.

func newImportCommitWorkerFixture(t *testing.T) *plainImportTestFixture {
	t.Helper()
	f := newPlainImportTestFixture(t)
	f.importService.backgroundWork = db.NewBackgroundWorkRepository(f.database)
	return f
}

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// stageQIFRows stages count bank rows with distinct amounts and resolves
// them all, returning the batch.
func (f *plainImportTestFixture) stageQIFRows(t *testing.T, count int) int64 {
	t.Helper()
	ctx := context.Background()
	var qif strings.Builder
	for index := range count {
		qif.WriteString(qifBankRow("06/01/26", fmt.Sprintf("-%d.%02d", 1+index/100, index%100), "Shop "+strconv.Itoa(index)))
	}
	started, err := f.importService.StartImport(ctx, StartImportInput{
		OwnerUserID: f.ownerUserID,
		Input:       RawInput{Filename: "many.qif", Bytes: []byte(qif.String())},
	})
	require.NoError(t, err)
	rows, err := f.importRepo.ListAllImportStagedRows(ctx, started.Batch.ID)
	require.NoError(t, err)
	require.Len(t, rows, count)
	resolution := `{"account_id":` + strconv.FormatInt(f.checkingAccountID, 10) +
		`,"commodity_id":` + strconv.FormatInt(f.eurCommodityID, 10) +
		`,"category_id":` + strconv.FormatInt(f.categoryAccountID, 10) + `}`
	patches := make([]RowResolutionPatch, 0, count)
	for _, row := range rows {
		patches = append(patches, RowResolutionPatch{RowID: row.ID, DedupeStatus: "new", ResolutionJSON: resolution})
	}
	require.NoError(t, f.importService.PatchImportBatch(ctx, PatchImportBatchInput{
		OwnerUserID: f.ownerUserID, BatchID: started.Batch.ID, RowResolutions: patches,
	}))
	return started.Batch.ID
}

func (f *plainImportTestFixture) startCommit(t *testing.T, batchID int64) ImportCommitRun {
	t.Helper()
	run, err := f.importService.StartImportCommit(context.Background(), CommitImportBatchInput{
		OwnerUserID: f.ownerUserID, BatchID: batchID, RequestID: "request-1",
	})
	require.NoError(t, err)
	return run
}

func (f *plainImportTestFixture) latestRun(t *testing.T, batchID int64) ImportCommitRun {
	t.Helper()
	run, err := f.importService.latestImportCommitRun(context.Background(), batchID)
	require.NoError(t, err)
	require.NotNil(t, run)
	return *run
}

func (f *plainImportTestFixture) commitStatusCounts(t *testing.T, batchID int64) map[string]int {
	t.Helper()
	rows, err := f.importRepo.ListAllImportStagedRows(context.Background(), batchID)
	require.NoError(t, err)
	counts := map[string]int{}
	for _, row := range rows {
		counts[row.CommitStatus]++
	}
	return counts
}

func TestImportCommitStartQueuesARunAndTheWorkerCommitsEveryRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 12)
	before := plainImportTransactionCount(t, f)

	run := f.startCommit(t, batchID)
	assert.Equal(t, ImportCommitRunQueued, run.Status)
	assert.Equal(t, 12, run.TotalRows)
	assert.Nil(t, run.Result)
	assert.Equal(t, map[string]int{"pending": 12}, f.commitStatusCounts(t, batchID), "the start request commits nothing itself")
	assert.Equal(t, 1, countRows(t, f.database, `SELECT COUNT(*) FROM audit_events WHERE operation = 'import.batch.commit_started' AND request_id = 'request-1'`))

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")

	read, err := f.importService.GetImportBatch(ctx, GetImportBatchInput{BatchID: batchID, Limit: 1})
	require.NoError(t, err)
	require.NotNil(t, read.CommitRun, "the batch read carries the run")
	finished := *read.CommitRun
	assert.Equal(t, run.ID, finished.ID)
	assert.Equal(t, ImportCommitRunFinished, finished.Status)
	assert.Equal(t, 12, finished.ProcessedRows)
	assert.NotEmpty(t, finished.StartedAt)
	assert.NotEmpty(t, finished.FinishedAt)
	require.NotNil(t, finished.Result)
	assert.Equal(t, "committed", finished.Result.Status)
	assert.Equal(t, 12, finished.Result.CommittedCount)
	assert.Equal(t, 12, finished.Result.TotalRows)
	assert.Equal(t, "committed", read.Batch.Status)
	assert.Equal(t, map[string]int{"committed": 12}, f.commitStatusCounts(t, batchID))
	assert.Equal(t, before+12, plainImportTransactionCount(t, f))
	status, attempts := lastBackgroundWorkStatus(t, f.database, importCommitWorkKind)
	assert.Equal(t, "completed", status)
	assert.Equal(t, 1, attempts)
}

func TestImportCommitStartRefusesASecondRunWhileOneIsActive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 3)

	// Two tabs, a double click or a retry after a lost 202, all at once.
	const starters = 6
	var wg sync.WaitGroup
	errs := make(chan error, starters)
	for range starters {
		wg.Go(func() {
			_, err := f.importService.StartImportCommit(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: batchID})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	started := 0
	for err := range errs {
		if err == nil {
			started++
			continue
		}
		assert.ErrorIs(t, err, ErrImportCommitInProgress)
	}
	assert.Equal(t, 1, started, "exactly one start wins")
	assert.Equal(t, 1, countRows(t, f.database, `SELECT COUNT(*) FROM import_commit_runs WHERE batch_id = ?`, batchID))
	assert.Equal(t, 1, countRows(t, f.database, `SELECT COUNT(*) FROM background_work_items WHERE kind = ?`, importCommitWorkKind))

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	assert.Equal(t, 3, countRows(t, f.database, `SELECT COUNT(*) FROM import_commit_identities`), "one identity per row")
	_, err := f.importService.StartImportCommit(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: batchID})
	assert.ErrorIs(t, err, ErrImportBatchNotOpen, "a committed batch has nothing left to commit")
}

func TestImportCommitRunRefusesReviewEditsUntilItFinishes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 2)
	rows, err := f.importRepo.ListAllImportStagedRows(ctx, batchID)
	require.NoError(t, err)
	f.startCommit(t, batchID)

	err = f.importService.PatchImportBatch(ctx, PatchImportBatchInput{
		OwnerUserID: f.ownerUserID, BatchID: batchID,
		RowResolutions: []RowResolutionPatch{{RowID: rows[0].ID, DedupeStatus: "excluded", ResolutionJSON: rows[0].ResolutionJSON}},
	})
	require.ErrorIs(t, err, ErrImportCommitInProgress, "an edit would change what the owner approved")
	unchanged, err := f.importRepo.ImportStagedRowByID(ctx, rows[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "new", unchanged.DedupeStatus)

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	assert.Equal(t, map[string]int{"committed": 2}, f.commitStatusCounts(t, batchID), "the excluded edit never applied")
}

// A discard during a run still wins (T-139): the worker stops at the next
// row and the run ends failed, with nothing written after the discard.
func TestImportCommitRunEndsWhenTheBatchIsDiscarded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 5)
	before := plainImportTransactionCount(t, f)
	f.startCommit(t, batchID)

	rowsSeen := 0
	f.importService.beforeImportRowCommitForTest = func() {
		rowsSeen++
		if rowsSeen == 3 {
			require.NoError(t, f.importService.DiscardImportBatch(ctx, DiscardImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: batchID}))
		}
	}
	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")

	run := f.latestRun(t, batchID)
	assert.Equal(t, ImportCommitRunFailed, run.Status)
	assert.Equal(t, importCommitErrorBatchNotOpen, run.ErrorCode)
	assert.Equal(t, before+2, plainImportTransactionCount(t, f), "only the rows before the discard were posted")
	status, _ := lastBackgroundWorkStatus(t, f.database, importCommitWorkKind)
	assert.Equal(t, "failed", status)
}

// A worker that dies mid-batch leaves its lease to expire; the next worker
// resumes the run and commits only the rows not yet committed.
func TestImportCommitRunResumesAfterAWorkerCrash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 20)
	before := plainImportTransactionCount(t, f)
	run := f.startCommit(t, batchID)

	// The crashed worker: it claims the run, commits 7 rows, then its process
	// is gone — no release, no outcome.
	start := time.Now().UTC()
	item, err := f.importService.backgroundWork.ClaimBackgroundWork(ctx, importCommitWorkKind, "crashed-worker",
		start.Format(time.RFC3339), start.Add(importCommitLease).Format(time.RFC3339))
	require.NoError(t, err)
	record, err := f.importRepo.ImportCommitRunByID(ctx, run.ID)
	require.NoError(t, err)
	require.NoError(t, f.importRepo.MarkImportCommitRunRunning(ctx, run.ID, start.Format(time.RFC3339)))
	input, err := importCommitInput(record)
	require.NoError(t, err)
	crashCtx, crash := context.WithCancel(ctx)
	rowsSeen := 0
	f.importService.beforeImportRowCommitForTest = func() {
		rowsSeen++
		if rowsSeen == 8 {
			crash()
		}
	}
	_, err = f.importService.CommitImportBatch(crashCtx, input)
	require.Error(t, err)
	f.importService.beforeImportRowCommitForTest = nil
	require.Equal(t, map[string]int{"committed": 7, "pending": 13}, f.commitStatusCounts(t, batchID))

	// Before the lease expires nobody else may take the run.
	f.importService.runDueImportCommits(ctx, discardLogger, "worker-2")
	assert.Equal(t, ImportCommitRunRunning, f.latestRun(t, batchID).Status)

	f.importService.now = func() time.Time { return start.Add(importCommitLease + time.Minute) }
	f.importService.runDueImportCommits(ctx, discardLogger, "worker-2")

	resumed := f.latestRun(t, batchID)
	assert.Equal(t, ImportCommitRunFinished, resumed.Status)
	require.NotNil(t, resumed.Result)
	assert.Equal(t, 20, resumed.Result.CommittedCount, "rows committed before the crash count as committed")
	assert.Equal(t, map[string]int{"committed": 20}, f.commitStatusCounts(t, batchID))
	assert.Equal(t, before+20, plainImportTransactionCount(t, f), "no row posted twice")
	assert.Equal(t, 20, countRows(t, f.database, `SELECT COUNT(*) FROM import_commit_identities`))
	reclaimed, err := f.importService.backgroundWork.BackgroundWorkByID(ctx, item.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", reclaimed.Status)
	assert.Equal(t, 2, reclaimed.Attempts)
}

// An interruption at the run's final write never leaves a committed batch
// behind an open run (#154 review): the batch transition commits with the
// run's result, so the next attempt finds the batch still open, has no row
// left to post, and records the outcome instead of failing the run.
func TestImportCommitRunInterruptedAtItsFinalWriteKeepsTheOutcome(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 4)
	before := plainImportTransactionCount(t, f)
	run := f.startCommit(t, batchID)

	workerCtx, interrupt := context.WithCancel(ctx)
	f.importService.beforeImportCommitFinishForTest = interrupt
	f.importService.runDueImportCommits(workerCtx, discardLogger, "worker-1")
	f.importService.beforeImportCommitFinishForTest = nil

	require.Equal(t, map[string]int{"committed": 4}, f.commitStatusCounts(t, batchID), "every row posted before the interruption")
	read, err := f.importService.GetImportBatch(ctx, GetImportBatchInput{BatchID: batchID, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, "previewing", read.Batch.Status, "the batch transition rolled back with the run's result")
	require.NotNil(t, read.CommitRun)
	assert.True(t, read.CommitRun.Active(), "the run is open for the next attempt")

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-2")

	finished := f.latestRun(t, batchID)
	assert.Equal(t, run.ID, finished.ID)
	assert.Equal(t, ImportCommitRunFinished, finished.Status)
	require.NotNil(t, finished.Result)
	assert.Equal(t, "committed", finished.Result.Status)
	assert.Equal(t, 4, finished.Result.CommittedCount)
	read, err = f.importService.GetImportBatch(ctx, GetImportBatchInput{BatchID: batchID, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, "committed", read.Batch.Status)
	assert.Equal(t, before+4, plainImportTransactionCount(t, f), "no row posted twice")
	assert.Equal(t, 1, countRows(t, f.database, `SELECT COUNT(*) FROM import_batch_events WHERE batch_id = ? AND event_kind = 'committed'`, batchID),
		"one committed transition")
	status, _ := lastBackgroundWorkStatus(t, f.database, importCommitWorkKind)
	assert.Equal(t, "completed", status)
}

// A worker whose lease was taken over stops at its next progress write and
// never settles the run; the owner of the lease finishes it.
func TestImportCommitRunStopsWhenItsLeaseIsLost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	f.importService.commitProgressInterval = 0
	batchID := f.stageQIFRows(t, 10)
	before := plainImportTransactionCount(t, f)
	run := f.startCommit(t, batchID)

	rowsSeen := 0
	f.importService.beforeImportRowCommitForTest = func() {
		rowsSeen++
		if rowsSeen == 4 {
			_, err := f.database.ExecContext(ctx, `UPDATE background_work_items SET lease_owner = 'worker-2' WHERE kind = ?`, importCommitWorkKind)
			require.NoError(t, err)
		}
	}
	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	f.importService.beforeImportRowCommitForTest = nil

	stopped := f.latestRun(t, batchID)
	assert.Equal(t, ImportCommitRunRunning, stopped.Status, "the worker without the lease settles nothing")
	assert.Equal(t, 3, stopped.ProcessedRows, "progress was recorded while the lease was held")
	assert.Equal(t, map[string]int{"committed": 4, "pending": 6}, f.commitStatusCounts(t, batchID))

	// worker-2's lease expires in turn; the next claim finishes the run.
	_, err := f.database.ExecContext(ctx, `UPDATE background_work_items SET lease_expires_at = '2000-01-01T00:00:00Z' WHERE kind = ?`, importCommitWorkKind)
	require.NoError(t, err)
	f.importService.runDueImportCommits(ctx, discardLogger, "worker-3")
	finished := f.latestRun(t, batchID)
	assert.Equal(t, run.ID, finished.ID)
	assert.Equal(t, ImportCommitRunFinished, finished.Status)
	assert.Equal(t, before+10, plainImportTransactionCount(t, f))
	assert.Equal(t, 10, countRows(t, f.database, `SELECT COUNT(*) FROM import_commit_identities`))
}

// Stopping the worker hands its run back at once, so the next start resumes
// it without waiting for the lease to expire.
func TestImportCommitWorkerShutdownReleasesTheRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportCommitWorkerFixture(t)
	batchID := f.stageQIFRows(t, 6)
	f.startCommit(t, batchID)

	workerCtx, stop := context.WithCancel(ctx)
	rowsSeen := 0
	f.importService.beforeImportRowCommitForTest = func() {
		rowsSeen++
		if rowsSeen == 3 {
			stop()
		}
	}
	f.importService.runDueImportCommits(workerCtx, discardLogger, "worker-1")
	f.importService.beforeImportRowCommitForTest = nil
	status, _ := lastBackgroundWorkStatus(t, f.database, importCommitWorkKind)
	assert.Equal(t, "pending", status, "the stopped worker released its lease")

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-2")
	assert.Equal(t, ImportCommitRunFinished, f.latestRun(t, batchID).Status)
	assert.Equal(t, map[string]int{"committed": 6}, f.commitStatusCounts(t, batchID))
}

// The run stores exactly what the owner reviewed and the worker rebuilds the
// same commit from it: an unbound override, an override bound to no
// checkpoint and one bound to a set are three different reviews (#305).
func TestImportCommitRunRebuildsTheReviewedInputsExactly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, override := range map[string]CheckpointOverride{
		"no override":         {},
		"bound to nothing":    {Allowed: true, Reviewed: []int64{}},
		"bound to a set":      {Allowed: true, Reviewed: []int64{7, 3}},
		"unbound but allowed": {Allowed: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newImportCommitWorkerFixture(t)
			batchID := f.stageQIFRows(t, 1)
			want := CommitImportBatchInput{
				OwnerUserID: f.ownerUserID, AuthSessionID: 42, RequestID: "request-7", BatchID: batchID,
				ReconciliationOverride:     override,
				GainImpactAcknowledgements: map[int64]string{11: "ack-a", 12: "ack-b"},
			}
			run, err := f.importService.StartImportCommit(ctx, want)
			require.NoError(t, err)
			record, err := f.importRepo.ImportCommitRunByID(ctx, run.ID)
			require.NoError(t, err)
			got, err := importCommitInput(record)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

// An acquisition's gain impact that changes after the owner started the
// commit is held for review, never committed under the stale
// acknowledgement; a fresh review commits it once (T-126).
func TestImportCommitRunHoldsAnAcquisitionWhoseGainChangedAfterTheStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newInvestTestFixture(t)
	conn := f.createConnection(t, &f.cashAccountID)
	fill := func(id, side, quantity, net, filledAt string) trading212OrderFill {
		return trading212OrderFill{FillType: "TRADE", FillID: id, OrderID: "order-" + id, Ticker: "AAPL_US_EQ",
			ISIN: "US0378331005", Side: side, Quantity: quantity, Price: "1.00", Currency: "EUR",
			FilledAt: filledAt, NetValue: net, NetValueCurrency: "EUR"}
	}
	commitNow := func(batchID int64) {
		t.Helper()
		_, err := f.importService.CommitImportBatch(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: batchID})
		require.NoError(t, err)
	}
	commitNow(must(f.stageOrderFillRow(t, conn.ID, fill("feb-buy", "BUY", "10", "-200.00", "2026-02-01T10:00:00Z"))))
	commitNow(must(f.stageOrderFillRow(t, conn.ID, fill("mar-sell", "SELL", "5", "150.00", "2026-03-01T10:00:00Z"))))

	january, rowID := f.stageOrderFillRow(t, conn.ID, fill("jan-buy", "BUY", "10", "-20.00", "2026-01-01T10:00:00Z"))
	reviewed, err := f.importService.PreviewCommit(ctx, PreviewCommitInput{OwnerUserID: f.ownerUserID, BatchID: january})
	require.NoError(t, err)
	require.Len(t, reviewed.GainImpacts, 1)
	_, err = f.importService.StartImportCommit(ctx, CommitImportBatchInput{
		OwnerUserID: f.ownerUserID, BatchID: january,
		GainImpactAcknowledgements: map[int64]string{rowID: reviewed.GainImpacts[0].GainImpact.Acknowledgement},
	})
	require.NoError(t, err)

	// Another sale posts before the worker runs: the January buy now changes
	// two sales' gains, not the one the owner acknowledged.
	commitNow(must(f.stageOrderFillRow(t, conn.ID, fill("apr-sell", "SELL", "2", "60.00", "2026-04-01T10:00:00Z"))))

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	held, err := f.importService.latestImportCommitRun(ctx, january)
	require.NoError(t, err)
	require.Equal(t, ImportCommitRunFinished, held.Status)
	require.NotNil(t, held.Result)
	assert.Equal(t, []int64{rowID}, held.Result.GainReviewRowIDs)
	assert.Zero(t, held.Result.CommittedCount)
	row, err := f.importRepo.ImportStagedRowByID(ctx, rowID)
	require.NoError(t, err)
	assert.Equal(t, "pending", row.CommitStatus)

	fresh, err := f.importService.PreviewCommit(ctx, PreviewCommitInput{OwnerUserID: f.ownerUserID, BatchID: january})
	require.NoError(t, err)
	require.Len(t, fresh.GainImpacts, 1)
	require.NotEqual(t, reviewed.GainImpacts[0].GainImpact.Acknowledgement, fresh.GainImpacts[0].GainImpact.Acknowledgement)
	_, err = f.importService.StartImportCommit(ctx, CommitImportBatchInput{
		OwnerUserID: f.ownerUserID, BatchID: january,
		GainImpactAcknowledgements: map[int64]string{rowID: fresh.GainImpacts[0].GainImpact.Acknowledgement},
	})
	require.NoError(t, err)
	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	committed, err := f.importService.latestImportCommitRun(ctx, january)
	require.NoError(t, err)
	require.NotNil(t, committed.Result)
	assert.Equal(t, 1, committed.Result.CommittedCount)
	assert.Equal(t, "committed", committed.Result.Status)
}

// A statement reconciled after the start covers one queued CSV dividend but
// not the other: the covered row waits for review and the other posts, as
// the per-row guard holds any row, instead of the whole run failing
// (#154 review).
func TestImportCommitRunHoldsOnlyTheCSVDividendACheckpointCoversAfterTheStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, _, _, profile := csvIncomeFixture(t)
	staged := stageCSVIncome(t, f, profile, "2026-02-01;DIV;PAYER;85,00;100,00;15,00;feb\n2026-04-01;DIV;PAYER;85,00;100,00;15,00;apr\n")
	_, err := f.importService.StartImportCommit(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: staged.Batch.ID})
	require.NoError(t, err, "no checkpoint covers either row at the start")

	fixture := &investmentsTestFixture{database: f.database, ownerUserID: f.ownerUserID, cashAccountID: f.cashAccountID, eurCommodityID: f.eurCommodityID, transactionService: f.importService.transactionService}
	reconcileCash(t, fixture, "2026-03-01", 0)

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	run, err := f.importService.latestImportCommitRun(ctx, staged.Batch.ID)
	require.NoError(t, err)
	require.Equal(t, ImportCommitRunFinished, run.Status, "error code %q", run.ErrorCode)
	require.NotNil(t, run.Result)
	february, april := staged.Rows[0].ID, staged.Rows[1].ID
	assert.Equal(t, []int64{february}, run.Result.ReconciliationHoldRowIDs)
	assert.Equal(t, 1, run.Result.CommittedCount)
	assert.Equal(t, "partially_committed", run.Result.Status)
	held, err := f.importRepo.ImportStagedRowByID(ctx, february)
	require.NoError(t, err)
	assert.Equal(t, "pending", held.CommitStatus)
	posted, err := f.importRepo.ImportStagedRowByID(ctx, april)
	require.NoError(t, err)
	assert.Equal(t, "committed", posted.CommitStatus)
	batch, err := f.importRepo.ImportBatchByID(ctx, BookID, staged.Batch.ID)
	require.NoError(t, err)
	assert.Equal(t, run.Result.Status, batch.Status)
}

// A payee renamed after the start no longer resolves one queued CSV
// dividend: that row fails on its own and the other posts, instead of the
// whole run failing VALIDATION_FAILED (#154 review).
func TestImportCommitRunFailsOnlyTheCSVDividendWhosePayeeChangedAfterTheStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, _, _, profile := csvIncomeFixture(t)
	var config map[string]any
	require.NoError(t, json.Unmarshal([]byte(profile.ConfigJSON), &config))
	config["payee_column"] = "Payee"
	encoded, err := json.Marshal(config)
	require.NoError(t, err)
	mapped := string(encoded)
	profile, err = f.importService.UpdateImportProfile(ctx, UpdateImportProfileInput{OwnerUserID: f.ownerUserID, ProfileID: profile.ID, ConfigJSON: &mapped})
	require.NoError(t, err)
	payees := NewPayeeService(db.NewPayeeRepository(f.database), db.NewAccountRepository(f.database))
	for _, name := range []string{"First broker", "Second broker"} {
		_, err = payees.CreatePayee(ctx, CreatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.create", Name: name, EffectiveFrom: "2026-01-01", ChangeReason: "fixture"})
		require.NoError(t, err)
	}
	staged, err := f.importService.StartImport(ctx, StartImportInput{OwnerUserID: f.ownerUserID, ProfileID: &profile.ID, Input: RawInput{Filename: "income.csv", Bytes: []byte(
		"Date;Type;Code;Cash;Gross;Tax;Ref;Payee\n2026-03-01;DIV;PAYER;85,00;100,00;15,00;one;First broker\n2026-03-02;DIV;PAYER;85,00;100,00;15,00;two;Second broker\n")}})
	require.NoError(t, err)
	_, err = f.importService.StartImportCommit(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: staged.Batch.ID})
	require.NoError(t, err, "both payees resolve at the start")

	first, _, err := db.NewPayeeRepository(f.database).PayeeByNormalizedName(ctx, BookID, normalizePayeeNameForMatch("First broker"))
	require.NoError(t, err)
	renamed := "First broker plc"
	_, err = payees.UpdatePayee(ctx, UpdatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.update", PayeeID: first, Name: &renamed})
	require.NoError(t, err)

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	run, err := f.importService.latestImportCommitRun(ctx, staged.Batch.ID)
	require.NoError(t, err)
	require.Equal(t, ImportCommitRunFinished, run.Status, "error code %q", run.ErrorCode)
	require.NotNil(t, run.Result)
	assert.Equal(t, 1, run.Result.CommittedCount)
	assert.Equal(t, 1, run.Result.FailedCount)
	assert.Equal(t, "partially_committed", run.Result.Status)
	rows, err := f.importRepo.ListAllImportStagedRows(ctx, staged.Batch.ID)
	require.NoError(t, err)
	statuses := map[string]string{}
	for _, row := range rows {
		statuses[gjsonDate(t, row.NormalizedJSON)] = row.CommitStatus
	}
	assert.Equal(t, map[string]string{"2026-03-01": "failed", "2026-03-02": "committed"}, statuses, "the renamed payee's row fails, the other posts")
	batch, err := f.importRepo.ImportBatchByID(ctx, BookID, staged.Batch.ID)
	require.NoError(t, err)
	assert.Equal(t, run.Result.Status, batch.Status)
}

// The Dividends workflow cannot post a row a queued or running commit will
// apply: a review that settled the batch under the run made the run fail
// with a batch that had committed (#154 review).
func TestImportCommitRunRefusesADividendReviewUntilItFinishes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newInvestTestFixture(t)
	conn := f.createConnection(t, &f.cashAccountID)
	batchID, rowID := f.stageDividendRow(t, conn.ID, trading212Dividend{Reference: "in-flight", Ticker: "PAYER", Amount: "85.00", Currency: "EUR", PaidOn: "2026-03-01", Type: "DIVIDEND"})
	_, err := f.importService.StartImportCommit(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: batchID})
	require.NoError(t, err)

	review := ReviewImportDividendInput{OwnerUserID: f.ownerUserID, BatchID: batchID, RowID: rowID, Resolution: reviewedDividendResolution(f, "85.00", "0")}
	before := csvIncomeDurableCount(t, f)
	_, err = f.importService.ReviewImportDividend(ctx, review)
	require.ErrorIs(t, err, ErrImportCommitInProgress)
	require.Equal(t, before, csvIncomeDurableCount(t, f), "a refused review writes nothing")

	// A review whose run check passed before the start still refuses in its
	// write transaction.
	c, err := f.importService.importDividendContext(ctx, f.ownerUserID, batchID, rowID)
	require.NoError(t, err)
	dividend, res, err := f.importService.reviewedDividendInput(ctx, c, review.Resolution, dividendDefaultFill{}, f.ownerUserID, 0, "")
	require.NoError(t, err)
	_, err = f.importService.writeReviewedPendingDividend(ctx, c, dividend, res, f.importService.now().UTC().Format(time.RFC3339), true)
	require.ErrorIs(t, err, db.ErrImportCommitRunActive)
	require.Zero(t, transactionCount(t, f), "the refused write rolled back")

	f.importService.runDueImportCommits(ctx, discardLogger, "worker-1")
	run, err := f.importService.latestImportCommitRun(ctx, batchID)
	require.NoError(t, err)
	require.Equal(t, ImportCommitRunFinished, run.Status, "error code %q", run.ErrorCode)
	require.NotNil(t, run.Result)
	batch, err := f.importRepo.ImportBatchByID(ctx, BookID, batchID)
	require.NoError(t, err)
	assert.Equal(t, []int64{rowID}, run.Result.DividendReviewRowIDs, "the run holds the row for the review it refused")
	assert.Equal(t, "partially_committed", run.Result.Status)
	assert.Equal(t, run.Result.Status, batch.Status, "the batch and the run report one outcome")

	_, err = f.importService.ReviewImportDividend(ctx, review)
	require.NoError(t, err, "the review is open again once the run finished")
	batch, err = f.importRepo.ImportBatchByID(ctx, BookID, batchID)
	require.NoError(t, err)
	assert.Equal(t, "committed", batch.Status)
}

func must[T any](value T, _ int64) T { return value }

// gjsonDate reads a staged row's normalized date.
func gjsonDate(t *testing.T, normalized string) string {
	t.Helper()
	var row struct {
		Date string `json:"date"`
	}
	require.NoError(t, json.Unmarshal([]byte(normalized), &row))
	return row.Date
}
