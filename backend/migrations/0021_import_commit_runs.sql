-- +goose Up
-- Rekenraam/rekenraam#154: an import commit ran inside the HTTP request, so a
-- client that went away stopped it midway and a passed response deadline lost
-- its result. A commit is now durable background work (ADR 0010): the request
-- records what the owner reviewed and enqueues one run; the worker commits the
-- rows and stores the outcome here, where any tab reads it.
--
-- The reviewed inputs are stored with the run and the worker applies exactly
-- those: the reconciliation override and its reviewed checkpoint set (#305)
-- and the gain-impact acknowledgements (T-126). A run is bookkeeping about a
-- commit, not a financial record; the rows it commits keep their own
-- per-row identities and audit events.
CREATE TABLE import_commit_runs (
  id INTEGER PRIMARY KEY,
  book_id INTEGER NOT NULL REFERENCES books(id) ON DELETE RESTRICT,
  batch_id INTEGER NOT NULL REFERENCES import_batches(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'finished', 'failed')),
  reconciliation_override INTEGER NOT NULL DEFAULT 0 CHECK (reconciliation_override IN (0, 1)),
  -- NULL is an unbound override (or none); an array is the reviewed set.
  reconciliation_checkpoint_ids_json TEXT CHECK (
    reconciliation_checkpoint_ids_json IS NULL
    OR (json_valid(reconciliation_checkpoint_ids_json) AND json_type(reconciliation_checkpoint_ids_json) = 'array')
  ),
  -- Staged row id (as a JSON object key) to the preview acknowledgement.
  gain_acknowledgements_json TEXT NOT NULL DEFAULT '{}' CHECK (
    json_valid(gain_acknowledgements_json) AND json_type(gain_acknowledgements_json) = 'object'
  ),
  actor_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  -- A plain auth_sessions.id, like audit_events.auth_session_id (#289).
  auth_session_id INTEGER,
  request_id TEXT NOT NULL DEFAULT '',
  audit_event_id INTEGER NOT NULL REFERENCES audit_events(id) ON DELETE RESTRICT,
  work_item_id INTEGER REFERENCES background_work_items(id) ON DELETE SET NULL,
  total_rows INTEGER NOT NULL DEFAULT 0 CHECK (total_rows >= 0),
  processed_rows INTEGER NOT NULL DEFAULT 0 CHECK (processed_rows >= 0 AND processed_rows <= total_rows),
  result_json TEXT CHECK (result_json IS NULL OR (json_valid(result_json) AND json_type(result_json) = 'object')),
  error_code TEXT CHECK (error_code IS NULL OR (length(error_code) > 0 AND error_code NOT GLOB '*[^A-Z_]*')),
  created_at TEXT NOT NULL,
  started_at TEXT,
  finished_at TEXT,
  CHECK ((status = 'finished') = (result_json IS NOT NULL)),
  CHECK ((status = 'failed') = (error_code IS NOT NULL)),
  CHECK ((status IN ('finished', 'failed')) = (finished_at IS NOT NULL)),
  CHECK (status = 'queued' OR started_at IS NOT NULL OR status = 'failed')
);

-- One commit at a time per batch: a second start while one is queued or
-- running is refused, never enqueued beside it.
CREATE UNIQUE INDEX import_commit_runs_one_active_idx
  ON import_commit_runs (batch_id) WHERE status IN ('queued', 'running');

CREATE INDEX import_commit_runs_batch_idx ON import_commit_runs (batch_id, id);

-- +goose Down
DROP INDEX import_commit_runs_batch_idx;
DROP INDEX import_commit_runs_one_active_idx;
DROP TABLE import_commit_runs;
