package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// AttentionRunState is one kind of background work's latest outcomes: when it
// last succeeded, when it last failed (only when newer than that success) and
// whether a run is in progress. Times are stored RFC 3339 UTC text.
type AttentionRunState struct {
	LastSuccessAt sql.NullString
	LastFailureAt sql.NullString
	LatestStatus  string
	Running       bool
}

type AttentionBackupPolicy struct {
	Enabled             bool
	RetentionCount      int
	RetentionMaxAgeDays sql.NullInt64
}

type AttentionMarketSource struct {
	ID          int64
	Code        string
	Name        string
	ProviderKey string
	State       AttentionRunState
}

type AttentionConnection struct {
	ID         int64
	Name       string
	SourceKind string
	State      AttentionRunState
}

// AttentionStatus is the Review page's Status section: the state of
// background work whether or not anything is wrong (Rekenraam/rekenraam#22).
type AttentionStatus struct {
	TimeZone      string
	BackupPolicy  *AttentionBackupPolicy
	Backups       AttentionRunState
	SelfCheck     AttentionRunState
	Refresh       AttentionRunState
	MarketSources []AttentionMarketSource
	Connections   []AttentionConnection
	// StagedFileBatches counts the imports source's batches that came from a
	// file, not an online connection.
	StagedFileBatches int
}

// A failure is reported only when it is newer than the last success, so a
// recovered source shows its success alone.
const attentionLatestFailureSQL = `CASE WHEN failure_at IS NOT NULL AND (success_at IS NULL OR julianday(failure_at) > julianday(success_at)) THEN failure_at END`

// Status reads every status row in one read transaction so the rows agree
// with each other. It never starts work or contacts a provider. now is read
// once by the caller; the owner's day is taken from it in the owner's zone,
// as the quote refresh planner does.
func (r *AttentionRepository) Status(ctx context.Context, bookID int64, now time.Time) (AttentionStatus, error) {
	tx, err := r.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return AttentionStatus{}, fmt.Errorf("begin attention status read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var status AttentionStatus
	// Times are shown in the owner's zone, read with the rows (Rekenraam/rekenraam#22).
	err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT up.time_zone FROM books b JOIN user_preferences up ON up.user_id=b.owner_user_id WHERE b.id=?), 'UTC')`, bookID).Scan(&status.TimeZone)
	if err != nil {
		return AttentionStatus{}, fmt.Errorf("read owner time zone: %w", err)
	}
	location, err := time.LoadLocation(status.TimeZone)
	if err != nil {
		location = time.UTC
	}
	ownerDay := now.In(location).Format(time.DateOnly)
	policy := AttentionBackupPolicy{}
	err = tx.QueryRowContext(ctx, `SELECT enabled, retention_count, retention_max_age_days FROM backup_policies WHERE book_id=?`, bookID).
		Scan(&policy.Enabled, &policy.RetentionCount, &policy.RetentionMaxAgeDays)
	switch {
	case err == nil:
		status.BackupPolicy = &policy
	case err != sql.ErrNoRows:
		return AttentionStatus{}, fmt.Errorf("read backup policy status: %w", err)
	}
	// Backups: a completed run is a success; a failed run is a failure.
	if status.Backups, err = scanRunState(ctx, tx, `WITH runs AS (SELECT id, status, coalesce(finished_at, updated_at) AS at FROM backup_runs WHERE book_id=:book_id)
 SELECT success_at, `+attentionLatestFailureSQL+`, latest, running FROM (SELECT
 (SELECT max(at) FROM runs WHERE status='completed') AS success_at,
 (SELECT max(at) FROM runs WHERE status='failed') AS failure_at,
 coalesce((SELECT status FROM runs ORDER BY id DESC LIMIT 1), '') AS latest,
 (SELECT status FROM runs ORDER BY id DESC LIMIT 1) IN ('pending','running') AS running)`, bookID); err != nil {
		return AttentionStatus{}, fmt.Errorf("read backup status: %w", err)
	}
	// Self-check: a run that finished its checks succeeded, whatever it
	// found; findings are counted under Needs action. Failed and errored
	// runs are failures.
	if status.SelfCheck, err = scanRunState(ctx, tx, `WITH runs AS (SELECT id, status, coalesce(finished_at, started_at) AS at FROM self_check_runs WHERE book_id=:book_id)
 SELECT success_at, `+attentionLatestFailureSQL+`, latest, running FROM (SELECT
 (SELECT max(at) FROM runs WHERE status IN ('passed','warning','incomplete')) AS success_at,
 (SELECT max(at) FROM runs WHERE status IN ('failed','errored')) AS failure_at,
 coalesce((SELECT status FROM runs ORDER BY id DESC LIMIT 1), '') AS latest,
 (SELECT status FROM runs ORDER BY id DESC LIMIT 1)='running' AS running)`, bookID); err != nil {
		return AttentionStatus{}, fmt.Errorf("read self-check status: %w", err)
	}
	// Price and rate refresh as a whole: every run, whichever source it is
	// recorded against (a general run is recorded against the policy's
	// default source or Manual).
	if status.Refresh, err = scanRunState(ctx, tx, `WITH runs AS (SELECT id, source_id, status, coalesce(finished_at, started_at) AS at FROM market_data_ingest_runs WHERE book_id=:book_id)
 SELECT success_at, `+attentionLatestFailureSQL+`, latest, running FROM (SELECT
 (SELECT max(at) FROM runs WHERE status='succeeded') AS success_at,
 (SELECT max(at) FROM runs WHERE status IN ('failed','partial')) AS failure_at,
 coalesce((SELECT status FROM runs ORDER BY id DESC LIMIT 1), '') AS latest,
 EXISTS(SELECT 1 FROM runs WHERE status='running' AND id IN (SELECT max(id) FROM runs GROUP BY source_id)) AS running)`, bookID); err != nil {
		return AttentionStatus{}, fmt.Errorf("read refresh status: %w", err)
	}
	if status.MarketSources, err = attentionMarketSources(ctx, tx, bookID, ownerDay); err != nil {
		return AttentionStatus{}, err
	}
	if status.Connections, err = attentionConnections(ctx, tx, bookID); err != nil {
		return AttentionStatus{}, err
	}
	if err := tx.QueryRowContext(ctx, importAttentionWithSQL+` SELECT count(*)`+importAttentionBatchesSQL+` AND `+importFileBatchSQL, importAttentionArgs(bookID)...).Scan(&status.StagedFileBatches); err != nil {
		return AttentionStatus{}, fmt.Errorf("read staged file imports: %w", err)
	}
	return status, nil
}

func scanRunState(ctx context.Context, tx *sql.Tx, query string, bookID int64) (AttentionRunState, error) {
	var state AttentionRunState
	var running sql.NullBool
	err := tx.QueryRowContext(ctx, query, sql.Named("book_id", bookID)).Scan(&state.LastSuccessAt, &state.LastFailureAt, &state.LatestStatus, &running)
	state.Running = running.Bool
	return state, err
}

// attentionMarketSources lists the active provider sources a book uses: the
// policy's default, an assignment in effect on the owner's day (the quote
// planner's rule), or any refresh history.
//
// A source's last success comes from its own per-pair refresh state, which
// names the provider that actually served each pair and keeps that success
// when a later attempt fails. Runs are not used for success: a general sweep
// records its run against the default source even when another provider
// served the rates (Rekenraam/rekenraam#103). A source
// is failing exactly when the attention "refresh" count says so: a pair whose
// latest attempt there errored, or a failed or partial latest run.
func attentionMarketSources(ctx context.Context, tx *sql.Tx, bookID int64, ownerDay string) ([]AttentionMarketSource, error) {
	rows, err := tx.QueryContext(ctx, `WITH runs AS (SELECT source_id, id, status, coalesce(finished_at, started_at) AS at FROM market_data_ingest_runs WHERE book_id=:book_id),
 state AS (SELECT source_id, last_attempt_at AS at, last_success_at, coalesce(last_error, '') <> '' AS failed FROM pricing_refresh_state WHERE book_id=:book_id AND last_attempt_at IS NOT NULL),
 used AS (SELECT source_id FROM runs UNION SELECT source_id FROM state
 UNION SELECT source_id FROM pricing_source_assignments WHERE book_id=:book_id AND status='active' AND effective_from<=:owner_day AND (effective_to IS NULL OR effective_to>=:owner_day)
 UNION SELECT default_source_id FROM pricing_policies WHERE book_id=:book_id AND default_source_id IS NOT NULL),
 sources AS (SELECT s.id, s.code, s.name, coalesce(s.provider_key, '') AS provider_key,
 coalesce((SELECT status FROM runs r WHERE r.source_id=s.id ORDER BY r.id DESC LIMIT 1), '') AS latest,
 (SELECT max(last_success_at) FROM state WHERE state.source_id=s.id) AS success_at,
 (SELECT max(at) FROM (SELECT at FROM state WHERE state.source_id=s.id AND failed
 UNION ALL SELECT at FROM runs r WHERE r.id=(SELECT max(id) FROM runs l WHERE l.source_id=s.id) AND r.status IN ('failed','partial'))) AS failure_at
 FROM market_data_sources s WHERE s.kind='provider' AND s.status='active' AND s.id IN (SELECT source_id FROM used))
 SELECT id, code, name, provider_key, success_at, failure_at, latest FROM sources ORDER BY name COLLATE NOCASE, id`, sql.Named("book_id", bookID), sql.Named("owner_day", ownerDay))
	if err != nil {
		return nil, fmt.Errorf("read market source status: %w", err)
	}
	defer func() { _ = rows.Close() }()
	sources := []AttentionMarketSource{}
	for rows.Next() {
		var source AttentionMarketSource
		if err := rows.Scan(&source.ID, &source.Code, &source.Name, &source.ProviderKey, &source.State.LastSuccessAt, &source.State.LastFailureAt, &source.State.LatestStatus); err != nil {
			return nil, fmt.Errorf("scan market source status: %w", err)
		}
		source.State.Running = source.State.LatestStatus == "running"
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read market source status rows: %w", err)
	}
	return sources, nil
}

// attentionConnections lists online connections. A connection stores only its
// latest finished attempt, so after a failure its last success is the start
// of the newest download whose batch finished fetching. A download in flight
// is recorded on its batch, never on the connection.
func attentionConnections(ctx context.Context, tx *sql.Tx, bookID int64) ([]AttentionConnection, error) {
	rows, err := tx.QueryContext(ctx, `WITH connections AS (SELECT c.id, c.display_name, c.source_kind, c.last_fetch_status, `+connectionFetchInFlightSQL+` AS in_flight,
 CASE WHEN c.last_fetch_status='ready' THEN c.last_fetched_at ELSE
 (SELECT max(b.created_at) FROM import_batches b WHERE b.book_id=c.book_id AND b.connection_id=c.id AND json_extract(b.source_meta_json, '$.fetch_status')='ready') END AS success_at,
 CASE WHEN c.last_fetch_status='failed' THEN c.last_fetched_at END AS failure_at
 FROM import_connections c WHERE c.book_id=:book_id)
 SELECT id, display_name, source_kind, last_fetch_status, in_flight, success_at, `+attentionLatestFailureSQL+` FROM connections ORDER BY display_name COLLATE NOCASE, id`, sql.Named("book_id", bookID))
	if err != nil {
		return nil, fmt.Errorf("read connection status: %w", err)
	}
	defer func() { _ = rows.Close() }()
	connections := []AttentionConnection{}
	for rows.Next() {
		var connection AttentionConnection
		var inFlight bool
		if err := rows.Scan(&connection.ID, &connection.Name, &connection.SourceKind, &connection.State.LatestStatus, &inFlight, &connection.State.LastSuccessAt, &connection.State.LastFailureAt); err != nil {
			return nil, fmt.Errorf("scan connection status: %w", err)
		}
		connection.State.Running = inFlight || connection.State.LatestStatus == "fetching"
		connections = append(connections, connection)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read connection status rows: %w", err)
	}
	return connections, nil
}
