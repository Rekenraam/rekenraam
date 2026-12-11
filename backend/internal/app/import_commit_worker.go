package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"rekenraam/backend/internal/db"
)

// Import commits run as durable background work (#154, ADR 0010). The commit
// request records what the owner reviewed and enqueues one run; the worker
// commits the rows, so neither a client that goes away nor a passed response
// deadline stops the commit or loses its outcome. Any tab reads the outcome
// from the batch read.
const importCommitWorkKind = "import.commit"

// maxImportCommitAttempts bounds retries of a run that keeps failing for an
// unexpected reason before it is given up as failed, like the other workers.
const maxImportCommitAttempts = 8

// importCommitLease is how long a worker holds a run between progress writes.
// Each progress write renews it, so it bounds how long a crashed worker's run
// waits before another worker resumes it.
const importCommitLease = 5 * time.Minute

// ErrImportCommitInProgress refuses a second commit start, or a review patch,
// while a commit of the batch is queued or running.
var ErrImportCommitInProgress = errors.New("an import commit is already running for this batch")

// errImportCommitNotConfigured reports a service built without the work queue.
var errImportCommitNotConfigured = errors.New("import commit worker is not configured")

// Run states as stored and returned.
const (
	ImportCommitRunQueued   = "queued"
	ImportCommitRunRunning  = "running"
	ImportCommitRunFinished = "finished"
	ImportCommitRunFailed   = "failed"
)

// Stable codes a failed run carries for the screen to translate.
const (
	importCommitErrorBatchNotOpen            = "IMPORT_BATCH_NOT_OPEN"
	importCommitErrorOverrideRequired        = "RECONCILIATION_OVERRIDE_REQUIRED"
	importCommitErrorValidation              = "VALIDATION_FAILED"
	importCommitErrorInternal                = "INTERNAL"
	importCommitWorkErrorInvalidPayload      = "invalid import commit work payload"
	importCommitWorkErrorRunUnavailable      = "import commit run is not active"
	importCommitWorkErrorWorkerStopped       = "worker stopped"
	importCommitWorkErrorRetryBudgetExceeded = "retry budget exhausted"
)

// ImportCommitRun is one commit of a batch and its outcome.
type ImportCommitRun struct {
	ID            int64
	BatchID       int64
	Status        string
	TotalRows     int
	ProcessedRows int
	// Result is set once the run finished.
	Result *CommitImportBatchResult
	// ErrorCode is set once the run failed.
	ErrorCode  string
	CreatedAt  string
	StartedAt  string
	FinishedAt string
}

// Active reports whether the run is queued or running.
func (r ImportCommitRun) Active() bool {
	return r.Status == ImportCommitRunQueued || r.Status == ImportCommitRunRunning
}

type importCommitWorkPayload struct {
	RunID int64 `json:"run_id"`
}

// importCommitRunResult is the stored form of a finished run's outcome.
type importCommitRunResult struct {
	Status                    string  `json:"status"`
	TotalRows                 int     `json:"total_rows"`
	CommittedCount            int     `json:"committed_count"`
	SkippedCount              int     `json:"skipped_count"`
	FailedCount               int     `json:"failed_count"`
	LinkedCount               int     `json:"linked_count"`
	GainReviewRowIDs          []int64 `json:"gain_review_row_ids"`
	DividendReviewRowIDs      []int64 `json:"dividend_review_row_ids"`
	ReconciliationHoldRowIDs  []int64 `json:"reconciliation_hold_row_ids"`
	ReconciliationStaleRowIDs []int64 `json:"reconciliation_stale_row_ids"`
	MatchReviewRowIDs         []int64 `json:"match_review_row_ids"`
}

// StartImportCommit validates a commit, records the owner's reviewed inputs
// and enqueues one run for the worker, in one transaction with the audit
// event that stores the request's Idempotency-Key. It returns the queued run;
// the batch read reports its progress and outcome. A second start while a
// run is queued or running is refused with ErrImportCommitInProgress, so a
// double click, a second tab or a retry never starts a second commit.
func (s *ImportService) StartImportCommit(ctx context.Context, input CommitImportBatchInput) (ImportCommitRun, error) {
	if input.OwnerUserID <= 0 {
		return ImportCommitRun{}, ValidationError{Message: "owner user is required"}
	}
	if s.backgroundWork == nil {
		return ImportCommitRun{}, errImportCommitNotConfigured
	}

	batch, err := s.repository.ImportBatchByID(ctx, BookID, input.BatchID)
	if err != nil {
		if errors.Is(err, db.ErrImportBatchNotFound) {
			return ImportCommitRun{}, ErrImportBatchNotFound
		}
		return ImportCommitRun{}, fmt.Errorf("get import batch for commit: %w", err)
	}
	if !importBatchReviewable(batch.Status) {
		return ImportCommitRun{}, ErrImportBatchNotOpen
	}
	rows, err := s.repository.ListAllImportStagedRows(ctx, input.BatchID)
	if err != nil {
		return ImportCommitRun{}, fmt.Errorf("list rows for commit: %w", err)
	}
	// What can refuse the whole commit up front still refuses the request,
	// with nothing enqueued. The worker checks again at commit.
	if err := s.checkCSVInvestmentDividends(ctx, batch, rows, input, true); err != nil {
		return ImportCommitRun{}, err
	}

	var checkpointIDs sql.NullString
	if input.ReconciliationOverride.Allowed && input.ReconciliationOverride.Reviewed != nil {
		encoded, err := json.Marshal(input.ReconciliationOverride.Reviewed)
		if err != nil {
			return ImportCommitRun{}, fmt.Errorf("encode reviewed checkpoints: %w", err)
		}
		checkpointIDs = sql.NullString{String: string(encoded), Valid: true}
	}
	acknowledgements := input.GainImpactAcknowledgements
	if acknowledgements == nil {
		acknowledgements = map[int64]string{}
	}
	encodedAcknowledgements, err := json.Marshal(acknowledgements)
	if err != nil {
		return ImportCommitRun{}, fmt.Errorf("encode gain acknowledgements: %w", err)
	}

	record, err := s.repository.StartImportCommitRun(ctx, db.StartImportCommitRunParams{
		BookID:                          BookID,
		BatchID:                         input.BatchID,
		ReconciliationOverride:          input.ReconciliationOverride.Allowed,
		ReconciliationCheckpointIDsJSON: checkpointIDs,
		GainAcknowledgementsJSON:        string(encodedAcknowledgements),
		ActorUserID:                     input.OwnerUserID,
		AuthSessionID:                   input.AuthSessionID,
		RequestID:                       input.RequestID,
		WorkKind:                        importCommitWorkKind,
		Now:                             s.now().UTC().Format(time.RFC3339),
	})
	switch {
	case errors.Is(err, db.ErrImportBatchNotFound):
		return ImportCommitRun{}, ErrImportBatchNotFound
	case errors.Is(err, db.ErrImportBatchStatusChanged):
		return ImportCommitRun{}, ErrImportBatchNotOpen
	case errors.Is(err, db.ErrImportCommitRunActive):
		return ImportCommitRun{}, ErrImportCommitInProgress
	case err != nil:
		return ImportCommitRun{}, fmt.Errorf("start import commit: %w", err)
	}
	s.wakeCommitWorker()
	return toImportCommitRun(record)
}

// ImportCommitRunByAuditEvent returns the run a commit start's audit event
// recorded; found is false when that event started no run. A start whose
// stored response was lost is answered from it (#154 review).
func (s *ImportService) ImportCommitRunByAuditEvent(ctx context.Context, auditEventID int64) (ImportCommitRun, bool, error) {
	record, err := s.repository.ImportCommitRunByAuditEvent(ctx, auditEventID)
	if errors.Is(err, db.ErrNotFound) {
		return ImportCommitRun{}, false, nil
	}
	if err != nil {
		return ImportCommitRun{}, false, fmt.Errorf("read import commit run by audit event: %w", err)
	}
	run, err := toImportCommitRun(record)
	return run, err == nil, err
}

func (s *ImportService) latestImportCommitRun(ctx context.Context, batchID int64) (*ImportCommitRun, error) {
	record, err := s.repository.LatestImportCommitRun(ctx, batchID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read import commit run: %w", err)
	}
	run, err := toImportCommitRun(record)
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func toImportCommitRun(record db.ImportCommitRunRecord) (ImportCommitRun, error) {
	run := ImportCommitRun{
		ID:            record.ID,
		BatchID:       record.BatchID,
		Status:        record.Status,
		TotalRows:     record.TotalRows,
		ProcessedRows: record.ProcessedRows,
		ErrorCode:     record.ErrorCode.String,
		CreatedAt:     record.CreatedAt,
		StartedAt:     record.StartedAt.String,
		FinishedAt:    record.FinishedAt.String,
	}
	if record.ResultJSON.Valid {
		var stored importCommitRunResult
		if err := json.Unmarshal([]byte(record.ResultJSON.String), &stored); err != nil {
			return ImportCommitRun{}, fmt.Errorf("decode import commit run %d result: %w", record.ID, err)
		}
		run.Result = &CommitImportBatchResult{
			BatchID:                   record.BatchID,
			Status:                    stored.Status,
			TotalRows:                 stored.TotalRows,
			CommittedCount:            stored.CommittedCount,
			SkippedCount:              stored.SkippedCount,
			FailedCount:               stored.FailedCount,
			LinkedCount:               stored.LinkedCount,
			GainReviewRowIDs:          stored.GainReviewRowIDs,
			DividendReviewRowIDs:      stored.DividendReviewRowIDs,
			ReconciliationHoldRowIDs:  stored.ReconciliationHoldRowIDs,
			ReconciliationStaleRowIDs: stored.ReconciliationStaleRowIDs,
			MatchReviewRowIDs:         stored.MatchReviewRowIDs,
		}
	}
	return run, nil
}

// importCommitInput rebuilds the commit exactly as the owner started it.
func importCommitInput(record db.ImportCommitRunRecord) (CommitImportBatchInput, error) {
	input := CommitImportBatchInput{
		OwnerUserID:   record.ActorUserID,
		AuthSessionID: record.AuthSessionID.Int64,
		RequestID:     record.RequestID,
		BatchID:       record.BatchID,
		ReconciliationOverride: CheckpointOverride{
			Allowed: record.ReconciliationOverride,
		},
	}
	if record.ReconciliationCheckpointIDsJSON.Valid {
		reviewed := []int64{}
		if err := json.Unmarshal([]byte(record.ReconciliationCheckpointIDsJSON.String), &reviewed); err != nil {
			return CommitImportBatchInput{}, fmt.Errorf("decode reviewed checkpoints: %w", err)
		}
		input.ReconciliationOverride.Reviewed = reviewed
	}
	var stored map[string]string
	if err := json.Unmarshal([]byte(record.GainAcknowledgementsJSON), &stored); err != nil {
		return CommitImportBatchInput{}, fmt.Errorf("decode gain acknowledgements: %w", err)
	}
	input.GainImpactAcknowledgements = make(map[int64]string, len(stored))
	for key, acknowledgement := range stored {
		rowID, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			return CommitImportBatchInput{}, fmt.Errorf("decode gain acknowledgement row %q: %w", key, err)
		}
		input.GainImpactAcknowledgements[rowID] = acknowledgement
	}
	return input, nil
}

// wakeCommitWorker asks a running commit worker to claim work now. It never
// blocks: a wake already pending covers this run too.
func (s *ImportService) wakeCommitWorker() {
	select {
	case s.commitWake <- struct{}{}:
	default:
	}
}

// StartCommitWorker starts the import commit worker loop. It no-ops when the
// service was built without the work queue.
func (s *ImportService) StartCommitWorker(ctx context.Context, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	if s.backgroundWork == nil {
		close(done)
		return done
	}
	if logger == nil {
		logger = slog.Default()
	}
	workerID := uuid.NewString()
	go func() {
		defer close(done)
		s.runDueImportCommits(ctx, logger, workerID)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runDueImportCommits(ctx, logger, workerID)
			case <-s.commitWake:
				s.runDueImportCommits(ctx, logger, workerID)
			}
		}
	}()
	return done
}

func (s *ImportService) runDueImportCommits(ctx context.Context, logger *slog.Logger, workerID string) {
	for ctx.Err() == nil {
		now := s.now().UTC()
		item, err := s.backgroundWork.ClaimBackgroundWork(ctx, importCommitWorkKind, workerID,
			now.Format(time.RFC3339), now.Add(importCommitLease).Format(time.RFC3339))
		if errors.Is(err, db.ErrNotFound) || ctx.Err() != nil {
			return
		}
		if err != nil {
			logger.WarnContext(ctx, "claim import commit work", slog.Any("err", err))
			return
		}
		s.processImportCommitWork(ctx, logger, workerID, item)
	}
}

func (s *ImportService) processImportCommitWork(ctx context.Context, logger *slog.Logger, workerID string, item db.BackgroundWorkItemRecord) {
	lease := db.ImportCommitWorkLease{WorkItemID: item.ID, LeaseOwner: workerID}
	var payload importCommitWorkPayload
	if item.PayloadVersion != 1 || json.Unmarshal([]byte(item.PayloadJSON), &payload) != nil || payload.RunID <= 0 {
		s.failImportCommitWork(ctx, logger, item.ID, workerID, importCommitWorkErrorInvalidPayload)
		return
	}
	record, err := s.repository.ImportCommitRunByID(ctx, payload.RunID)
	if err == nil && record.Status != ImportCommitRunQueued && record.Status != ImportCommitRunRunning {
		err = db.ErrNotFound
	}
	if errors.Is(err, db.ErrNotFound) {
		s.failImportCommitWork(ctx, logger, item.ID, workerID, importCommitWorkErrorRunUnavailable)
		return
	}
	if err != nil {
		s.retryImportCommitWork(ctx, logger, item, workerID, payload.RunID, err)
		return
	}

	input, err := importCommitInput(record)
	if err != nil {
		s.finishImportCommitRunFailed(ctx, logger, payload.RunID, lease, importCommitErrorInternal, err.Error())
		return
	}
	if err := s.repository.MarkImportCommitRunRunning(ctx, payload.RunID, s.now().UTC().Format(time.RFC3339)); err != nil {
		s.retryImportCommitWork(ctx, logger, item, workerID, payload.RunID, err)
		return
	}

	lastProgress := time.Now()
	input.progress = func(processed int) error {
		if time.Since(lastProgress) < s.commitProgressInterval {
			return nil
		}
		lastProgress = time.Now()
		now := s.now().UTC()
		return s.repository.RecordImportCommitRunProgress(ctx, payload.RunID, processed, lease,
			now.Add(importCommitLease).Format(time.RFC3339), now.Format(time.RFC3339))
	}

	// The batch's final transition commits with the run's result and the
	// work item's completion, so an interruption leaves either an open run
	// over an open batch, which the next attempt finishes, or both settled.
	input.finalize = func(status db.UpdateImportBatchStatusParams, result CommitImportBatchResult) error {
		encoded, err := encodeImportCommitRunResult(result)
		if err != nil {
			return err
		}
		if s.beforeImportCommitFinishForTest != nil {
			s.beforeImportCommitFinishForTest()
		}
		return s.repository.FinishImportCommitRun(ctx, db.FinishImportCommitRunParams{
			RunID:       payload.RunID,
			Lease:       lease,
			ResultJSON:  sql.NullString{String: encoded, Valid: true},
			BatchStatus: &status,
			Now:         s.now().UTC().Format(time.RFC3339),
		})
	}

	_, err = s.CommitImportBatch(ctx, input)
	switch {
	case err == nil:
		// Finished by finalize.
	case errors.Is(err, db.ErrImportCommitLeaseLost):
		// Another worker reclaimed the run after this one's lease expired;
		// it resumes from the rows not yet committed.
		logger.WarnContext(ctx, "import commit lease lost", slog.Int64("run_id", payload.RunID))
	case ctx.Err() != nil:
		// Shutting down: hand the run back so the next start resumes it at
		// once instead of after the lease expires.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		now := s.now().UTC().Format(time.RFC3339)
		if retryErr := s.backgroundWork.RetryBackgroundWork(releaseCtx, item.ID, workerID, now, now, importCommitWorkErrorWorkerStopped); retryErr != nil {
			logger.WarnContext(releaseCtx, "release import commit work", slog.Int64("run_id", payload.RunID), slog.Any("err", retryErr))
		}
	default:
		if code, terminal := importCommitTerminalError(err); terminal {
			s.finishImportCommitRunFailed(ctx, logger, payload.RunID, lease, code, err.Error())
			return
		}
		s.retryImportCommitWork(ctx, logger, item, workerID, payload.RunID, err)
	}
}

// importCommitTerminalError classifies a refusal a retry cannot change.
func importCommitTerminalError(err error) (string, bool) {
	var validation ValidationError
	switch {
	case errors.Is(err, ErrImportBatchNotOpen), errors.Is(err, ErrImportBatchNotFound):
		return importCommitErrorBatchNotOpen, true
	case errors.Is(err, ErrReconciliationOverrideRequired):
		return importCommitErrorOverrideRequired, true
	case errors.As(err, &validation):
		return importCommitErrorValidation, true
	}
	return "", false
}

func (s *ImportService) retryImportCommitWork(ctx context.Context, logger *slog.Logger, item db.BackgroundWorkItemRecord, workerID string, runID int64, cause error) {
	if ctx.Err() != nil {
		return
	}
	if item.Attempts >= maxImportCommitAttempts {
		s.finishImportCommitRunFailed(ctx, logger, runID, db.ImportCommitWorkLease{WorkItemID: item.ID, LeaseOwner: workerID},
			importCommitErrorInternal, importCommitWorkErrorRetryBudgetExceeded)
		logger.ErrorContext(ctx, "import commit failed", slog.Int64("run_id", runID), slog.Any("err", cause))
		return
	}
	now := s.now().UTC()
	delay := retryDelay(item.Attempts, item.ID)
	if err := s.backgroundWork.RetryBackgroundWork(ctx, item.ID, workerID, now.Add(delay).Format(time.RFC3339), now.Format(time.RFC3339), cause.Error()); err != nil {
		logger.WarnContext(ctx, "schedule import commit retry", slog.Int64("run_id", runID), slog.Any("err", err))
		return
	}
	logger.WarnContext(ctx, "import commit will retry", slog.Int64("run_id", runID), slog.Duration("retry_in", delay), slog.Any("err", cause))
}

func (s *ImportService) failImportCommitWork(ctx context.Context, logger *slog.Logger, workID int64, workerID, reason string) {
	if err := s.backgroundWork.FailBackgroundWork(ctx, workID, workerID, s.now().UTC().Format(time.RFC3339), reason); err != nil {
		logger.WarnContext(ctx, "fail import commit work", slog.Int64("work_id", workID), slog.Any("err", err))
	}
}

// encodeImportCommitRunResult is the stored form of a finished run's outcome.
func encodeImportCommitRunResult(result CommitImportBatchResult) (string, error) {
	encoded, err := json.Marshal(importCommitRunResult{
		Status:                    result.Status,
		TotalRows:                 result.TotalRows,
		CommittedCount:            result.CommittedCount,
		SkippedCount:              result.SkippedCount,
		FailedCount:               result.FailedCount,
		LinkedCount:               result.LinkedCount,
		GainReviewRowIDs:          sortedRowIDs(result.GainReviewRowIDs),
		DividendReviewRowIDs:      sortedRowIDs(result.DividendReviewRowIDs),
		ReconciliationHoldRowIDs:  sortedRowIDs(result.ReconciliationHoldRowIDs),
		ReconciliationStaleRowIDs: sortedRowIDs(result.ReconciliationStaleRowIDs),
		MatchReviewRowIDs:         sortedRowIDs(result.MatchReviewRowIDs),
	})
	if err != nil {
		return "", fmt.Errorf("encode import commit result: %w", err)
	}
	return string(encoded), nil
}

func (s *ImportService) finishImportCommitRunFailed(ctx context.Context, logger *slog.Logger, runID int64, lease db.ImportCommitWorkLease, code, detail string) {
	if err := s.repository.FinishImportCommitRun(ctx, db.FinishImportCommitRunParams{
		RunID:     runID,
		Lease:     lease,
		ErrorCode: sql.NullString{String: code, Valid: true},
		WorkError: detail,
		Now:       s.now().UTC().Format(time.RFC3339),
	}); err != nil {
		logger.WarnContext(ctx, "fail import commit run", slog.Int64("run_id", runID), slog.Any("err", err))
	}
}

// sortedRowIDs returns the ids in order and never nil, so the stored result
// always lists every group.
func sortedRowIDs(ids []int64) []int64 {
	sorted := slices.Clone(ids)
	if sorted == nil {
		sorted = []int64{}
	}
	slices.Sort(sorted)
	return sorted
}
