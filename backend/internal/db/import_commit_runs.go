package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var (
	// ErrImportCommitRunActive refuses a second commit start, or a review
	// patch, while a commit of the batch is queued or running (#154).
	ErrImportCommitRunActive = errors.New("an import commit is already running for this batch")
	// ErrImportCommitLeaseLost means the worker no longer holds the run's work
	// item: another worker reclaimed it after the lease expired.
	ErrImportCommitLeaseLost = errors.New("import commit work lease lost")
)

// importCommitRunActiveSQL names the run states that hold a batch's reviewed
// inputs fixed.
const importCommitRunActiveSQL = `('queued', 'running')`

type ImportCommitRunRecord struct {
	ID                     int64
	BookID                 int64
	BatchID                int64
	Status                 string
	ReconciliationOverride bool
	// ReconciliationCheckpointIDsJSON is NULL for an unbound override (or
	// none), else the JSON array of reviewed checkpoint ids.
	ReconciliationCheckpointIDsJSON sql.NullString
	GainAcknowledgementsJSON        string
	ActorUserID                     int64
	AuthSessionID                   sql.NullInt64
	RequestID                       string
	AuditEventID                    int64
	WorkItemID                      sql.NullInt64
	TotalRows                       int
	ProcessedRows                   int
	ResultJSON                      sql.NullString
	ErrorCode                       sql.NullString
	CreatedAt                       string
	StartedAt                       sql.NullString
	FinishedAt                      sql.NullString
}

type StartImportCommitRunParams struct {
	BookID                          int64
	BatchID                         int64
	ReconciliationOverride          bool
	ReconciliationCheckpointIDsJSON sql.NullString
	GainAcknowledgementsJSON        string
	ActorUserID                     int64
	AuthSessionID                   int64
	RequestID                       string
	WorkKind                        string
	Now                             string
}

const importCommitRunColumns = `
	id, book_id, batch_id, status, reconciliation_override,
	reconciliation_checkpoint_ids_json, gain_acknowledgements_json,
	actor_user_id, auth_session_id, request_id, audit_event_id, work_item_id,
	total_rows, processed_rows, result_json, error_code, created_at,
	started_at, finished_at`

func scanImportCommitRun(scan func(dest ...any) error) (ImportCommitRunRecord, error) {
	var run ImportCommitRunRecord
	err := scan(
		&run.ID, &run.BookID, &run.BatchID, &run.Status, &run.ReconciliationOverride,
		&run.ReconciliationCheckpointIDsJSON, &run.GainAcknowledgementsJSON,
		&run.ActorUserID, &run.AuthSessionID, &run.RequestID, &run.AuditEventID, &run.WorkItemID,
		&run.TotalRows, &run.ProcessedRows, &run.ResultJSON, &run.ErrorCode, &run.CreatedAt,
		&run.StartedAt, &run.FinishedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportCommitRunRecord{}, ErrNotFound
	}
	if err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("scan import commit run: %w", err)
	}
	return run, nil
}

// StartImportCommitRun records the owner's reviewed commit inputs and
// enqueues the run's work item in one transaction (ADR 0010), together with
// the audit event that stores the request's Idempotency-Key (#660). The batch
// must still be open for review and have no queued or running commit.
func (r *ImportRepository) StartImportCommitRun(ctx context.Context, params StartImportCommitRunParams) (ImportCommitRunRecord, error) {
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("begin start import commit: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			rollbackTx(ctx, tx)
		}
	}()

	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM import_batches WHERE id = ? AND book_id = ?`,
		params.BatchID, params.BookID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportCommitRunRecord{}, ErrImportBatchNotFound
	}
	if err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("read import batch for commit start: %w", err)
	}
	if status != "previewing" && status != "partially_committed" && status != "failed" {
		return ImportCommitRunRecord{}, ErrImportBatchStatusChanged
	}
	active, err := importCommitRunActiveTx(ctx, tx, params.BatchID)
	if err != nil {
		return ImportCommitRunRecord{}, err
	}
	if active {
		return ImportCommitRunRecord{}, ErrImportCommitRunActive
	}

	var totalRows int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_staged_rows WHERE batch_id = ?`,
		params.BatchID).Scan(&totalRows); err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("count import rows for commit start: %w", err)
	}

	auditEventID, err := insertAuditEvent(ctx, tx, AuditEventParams{
		BookID:        params.BookID,
		ActorUserID:   params.ActorUserID,
		AuthSessionID: params.AuthSessionID,
		OccurredAt:    params.Now,
		RequestID:     params.RequestID,
		OriginType:    "import",
		Operation:     "import.batch.commit_started",
		Reason:        "commit_started",
		MetadataJSON:  fmt.Sprintf(`{"batch_id":%d}`, params.BatchID),
	})
	if err != nil {
		return ImportCommitRunRecord{}, err
	}

	result, err := tx.ExecContext(ctx, `
		INSERT INTO import_commit_runs (
			book_id, batch_id, status, reconciliation_override,
			reconciliation_checkpoint_ids_json, gain_acknowledgements_json,
			actor_user_id, auth_session_id, request_id, audit_event_id,
			total_rows, created_at
		) VALUES (?, ?, 'queued', ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, params.BookID, params.BatchID, params.ReconciliationOverride,
		params.ReconciliationCheckpointIDsJSON, params.GainAcknowledgementsJSON,
		params.ActorUserID, nullablePositiveInt64(params.AuthSessionID), params.RequestID, auditEventID,
		totalRows, params.Now)
	if err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("insert import commit run: %w", err)
	}
	runID, err := result.LastInsertId()
	if err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("read import commit run id: %w", err)
	}

	item, err := EnqueueBackgroundWorkTx(ctx, tx, params.BookID, params.WorkKind, fmt.Sprintf(`{"run_id":%d}`, runID), params.Now)
	if err != nil {
		return ImportCommitRunRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE import_commit_runs SET work_item_id = ? WHERE id = ?`, item.ID, runID); err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("link import commit run to work: %w", err)
	}

	run, err := scanImportCommitRun(tx.QueryRowContext(ctx, `SELECT `+importCommitRunColumns+` FROM import_commit_runs WHERE id = ?`, runID).Scan)
	if err != nil {
		return ImportCommitRunRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return ImportCommitRunRecord{}, fmt.Errorf("commit start import commit: %w", err)
	}
	committed = true
	return run, nil
}

func importCommitRunActiveTx(ctx context.Context, tx *sql.Tx, batchID int64) (bool, error) {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM import_commit_runs
		WHERE batch_id = ? AND status IN `+importCommitRunActiveSQL+`)`, batchID).Scan(&active); err != nil {
		return false, fmt.Errorf("read active import commit: %w", err)
	}
	return active, nil
}

func (r *ImportRepository) ImportCommitRunByID(ctx context.Context, id int64) (ImportCommitRunRecord, error) {
	return scanImportCommitRun(r.database.QueryRowContext(ctx,
		`SELECT `+importCommitRunColumns+` FROM import_commit_runs WHERE id = ?`, id).Scan)
}

// ImportCommitRunByAuditEvent returns the run the audit event started, or
// ErrNotFound. A commit start's request key names that audit event.
func (r *ImportRepository) ImportCommitRunByAuditEvent(ctx context.Context, auditEventID int64) (ImportCommitRunRecord, error) {
	return scanImportCommitRun(r.database.QueryRowContext(ctx,
		`SELECT `+importCommitRunColumns+` FROM import_commit_runs WHERE audit_event_id = ?`, auditEventID).Scan)
}

// LatestImportCommitRun returns the batch's most recent commit run, or
// ErrNotFound when it was never committed through a run.
func (r *ImportRepository) LatestImportCommitRun(ctx context.Context, batchID int64) (ImportCommitRunRecord, error) {
	return scanImportCommitRun(r.database.QueryRowContext(ctx,
		`SELECT `+importCommitRunColumns+` FROM import_commit_runs WHERE batch_id = ? ORDER BY id DESC LIMIT 1`, batchID).Scan)
}

// MarkImportCommitRunRunning moves a queued run to running. A reclaimed run
// is already running and keeps its first start time.
func (r *ImportRepository) MarkImportCommitRunRunning(ctx context.Context, id int64, now string) error {
	result, err := r.database.ExecContext(ctx, `
		UPDATE import_commit_runs SET status = 'running', started_at = COALESCE(started_at, ?)
		WHERE id = ? AND status IN `+importCommitRunActiveSQL, now, id)
	if err != nil {
		return fmt.Errorf("mark import commit running: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

// ImportCommitWorkLease identifies the work item a worker holds for a run.
type ImportCommitWorkLease struct {
	WorkItemID int64
	LeaseOwner string
}

// RecordImportCommitRunProgress stores how many rows the run has passed and
// renews the worker's lease in one transaction. A worker that lost its lease
// gets ErrImportCommitLeaseLost and must stop: another worker owns the run.
func (r *ImportRepository) RecordImportCommitRunProgress(ctx context.Context, runID int64, processed int, lease ImportCommitWorkLease, leaseExpiresAt, now string) error {
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin import commit progress: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			rollbackTx(ctx, tx)
		}
	}()
	if err := renewImportCommitLeaseTx(ctx, tx, lease, leaseExpiresAt, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE import_commit_runs SET processed_rows = MIN(MAX(?, 0), total_rows)
		WHERE id = ? AND status = 'running'`, processed, runID); err != nil {
		return fmt.Errorf("record import commit progress: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit import commit progress: %w", err)
	}
	committed = true
	return nil
}

func renewImportCommitLeaseTx(ctx context.Context, tx *sql.Tx, lease ImportCommitWorkLease, leaseExpiresAt, now string) error {
	result, err := tx.ExecContext(ctx, `
		UPDATE background_work_items SET lease_expires_at = ?, updated_at = ?
		WHERE id = ? AND status = 'running' AND lease_owner = ?`,
		leaseExpiresAt, now, lease.WorkItemID, lease.LeaseOwner)
	if err != nil {
		return fmt.Errorf("renew import commit lease: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n != 1 {
		return ErrImportCommitLeaseLost
	}
	return nil
}

// FinishImportCommitRunParams settles a run and its work item together.
// ResultJSON is set for a finished run, ErrorCode for a failed one.
type FinishImportCommitRunParams struct {
	RunID      int64
	Lease      ImportCommitWorkLease
	ResultJSON sql.NullString
	ErrorCode  sql.NullString
	// WorkError is the work item's last_error for a failed run.
	WorkError string
	// BatchStatus, when set, is the batch's final transition, applied in the
	// same transaction as the run's result.
	BatchStatus *UpdateImportBatchStatusParams
	Now         string
}

// CountLinkedImportStagedRows counts the batch's committed rows that settled
// as links to postings already in the ledger (#485). It reads the durable
// link, so a run resumed after an interruption counts the rows an earlier
// attempt linked.
func (r *ImportRepository) CountLinkedImportStagedRows(ctx context.Context, batchID int64) (int, error) {
	var count int
	if err := r.database.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM import_staged_rows row
		WHERE row.batch_id = ? AND row.commit_status = 'committed'
			AND EXISTS (SELECT 1 FROM import_posting_links link WHERE link.identity_id = row.committed_identity_id)
	`, batchID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count linked import rows: %w", err)
	}
	return count, nil
}

// FinishImportCommitRun records the run's outcome and retires its work item
// in one transaction, so a run is never finished while its work could run
// again, nor its work completed with the outcome lost. Only the worker that
// holds the lease can settle it.
func (r *ImportRepository) FinishImportCommitRun(ctx context.Context, params FinishImportCommitRunParams) error {
	if params.ResultJSON.Valid == params.ErrorCode.Valid {
		return errors.New("finish import commit run: exactly one of result and error code is required")
	}
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin finish import commit: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			rollbackTx(ctx, tx)
		}
	}()

	workStatus, lastError := "completed", sql.NullString{}
	runStatus := "finished"
	if params.ErrorCode.Valid {
		workStatus, lastError, runStatus = "failed", sql.NullString{String: params.WorkError, Valid: true}, "failed"
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE background_work_items
		SET status = ?, completed_at = CASE WHEN ? = 'completed' THEN ? END, updated_at = ?,
			lease_owner = NULL, lease_expires_at = NULL, last_error = ?
		WHERE id = ? AND status = 'running' AND lease_owner = ?`,
		workStatus, workStatus, params.Now, params.Now, lastError, params.Lease.WorkItemID, params.Lease.LeaseOwner)
	if err != nil {
		return fmt.Errorf("settle import commit work: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n != 1 {
		return ErrImportCommitLeaseLost
	}
	// A finished run's batch transition commits with its result, so no
	// interruption can leave a batch committed by a run that is still open
	// (#154 review).
	if params.BatchStatus != nil {
		if err := updateImportBatchStatusTx(ctx, tx, *params.BatchStatus); err != nil {
			return err
		}
	}

	result, err = tx.ExecContext(ctx, `
		UPDATE import_commit_runs
		SET status = ?, result_json = ?, error_code = ?, finished_at = ?,
			started_at = COALESCE(started_at, ?),
			processed_rows = CASE WHEN ? = 'finished' THEN total_rows ELSE processed_rows END
		WHERE id = ? AND status IN `+importCommitRunActiveSQL,
		runStatus, params.ResultJSON, params.ErrorCode, params.Now, params.Now, runStatus, params.RunID)
	if err != nil {
		return fmt.Errorf("finish import commit run: %w", err)
	}
	if n, err = result.RowsAffected(); err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("finish import commit run %d: %w", params.RunID, ErrNotFound)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit finish import commit: %w", err)
	}
	committed = true
	return nil
}
