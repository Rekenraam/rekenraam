-- +goose Up
-- Rekenraam/rekenraam#339: a second line of defence for rows that record what
-- happened. No application path rewrites them; without these guards a bug or a
-- manual command could do it silently.
--
-- A guard compares whole rows instead of using UPDATE OF, which misses a write
-- to the id through its rowid alias. A column added to one of these tables
-- needs a decision here: TestRecordedFactsRefuseEveryChangeButTheNamedOnes
-- fails until it is compared or named as writable.
--
-- Every guard stands on its own. Foreign keys refuse some of these deletes
-- too, but they are a setting of each connection and a manual command may run
-- with them off.

-- +goose StatementBegin
CREATE TRIGGER audit_events_no_update
BEFORE UPDATE ON audit_events
BEGIN
  SELECT RAISE(ABORT, 'audit_events rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER audit_events_no_delete
BEFORE DELETE ON audit_events
BEGIN
  SELECT RAISE(ABORT, 'audit_events rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER reconciliation_checkpoint_postings_no_update
BEFORE UPDATE ON reconciliation_checkpoint_postings
BEGIN
  SELECT RAISE(ABORT, 'reconciliation_checkpoint_postings rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER reconciliation_checkpoint_postings_no_delete
BEFORE DELETE ON reconciliation_checkpoint_postings
BEGIN
  SELECT RAISE(ABORT, 'reconciliation_checkpoint_postings rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER account_budget_treatment_versions_no_update
BEFORE UPDATE ON account_budget_treatment_versions
BEGIN
  SELECT RAISE(ABORT, 'account_budget_treatment_versions rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER account_budget_treatment_versions_no_delete
BEFORE DELETE ON account_budget_treatment_versions
BEGIN
  SELECT RAISE(ABORT, 'account_budget_treatment_versions rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER import_commit_identities_no_update
BEFORE UPDATE ON import_commit_identities
BEGIN
  SELECT RAISE(ABORT, 'import_commit_identities rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER import_commit_identities_no_delete
BEFORE DELETE ON import_commit_identities
BEGIN
  SELECT RAISE(ABORT, 'import_commit_identities rows are append-only');
END;
-- +goose StatementEnd

-- An active checkpoint ends once: voided by the owner, or invalidated by a
-- guarded write. Its statement never changes and it is never made active again.
-- +goose StatementBegin
CREATE TRIGGER reconciliation_checkpoints_no_update
BEFORE UPDATE ON reconciliation_checkpoints
WHEN NOT (
  OLD.status = 'active'
  AND (
    (
      NEW.status = 'voided' AND NEW.voided_at IS NOT NULL
      AND NEW.invalidated_at IS OLD.invalidated_at
      AND NEW.invalidated_by_user_id IS OLD.invalidated_by_user_id
      AND NEW.invalidation_reason IS OLD.invalidation_reason
      AND NEW.invalidated_audit_event_id IS OLD.invalidated_audit_event_id
    )
    OR (
      NEW.status = 'invalidated' AND NEW.invalidated_at IS NOT NULL
      AND NEW.voided_at IS OLD.voided_at
      AND NEW.voided_by_user_id IS OLD.voided_by_user_id
      AND NEW.void_reason IS OLD.void_reason
      AND NEW.voided_audit_event_id IS OLD.voided_audit_event_id
    )
  )
  AND NEW.id IS OLD.id
  AND NEW.book_id IS OLD.book_id
  AND NEW.account_id IS OLD.account_id
  AND NEW.commodity_id IS OLD.commodity_id
  AND NEW.session_id IS OLD.session_id
  AND NEW.previous_checkpoint_id IS OLD.previous_checkpoint_id
  AND NEW.statement_date IS OLD.statement_date
  AND NEW.statement_balance_value IS OLD.statement_balance_value
  AND NEW.statement_balance_scale IS OLD.statement_balance_scale
  AND NEW.created_at IS OLD.created_at
  AND NEW.created_by_user_id IS OLD.created_by_user_id
  AND NEW.created_audit_event_id IS OLD.created_audit_event_id
  AND NEW.statement_account_sequence IS OLD.statement_account_sequence
)
BEGIN
  SELECT RAISE(ABORT, 'reconciliation_checkpoints rows change only once, when an active checkpoint is voided or invalidated');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER reconciliation_checkpoints_no_delete
BEFORE DELETE ON reconciliation_checkpoints
BEGIN
  SELECT RAISE(ABORT, 'reconciliation_checkpoints rows are append-only');
END;
-- +goose StatementEnd

-- A price is corrected by voiding it or recording a later one. This also
-- covers the positive-value rule on update, so that trigger retires.
DROP TRIGGER price_observations_positive_update;

-- +goose StatementBegin
CREATE TRIGGER price_observations_no_update
BEFORE UPDATE ON price_observations
WHEN NOT (
  OLD.voided_at IS NULL AND NEW.voided_at IS NOT NULL
  AND NEW.id IS OLD.id
  AND NEW.book_id IS OLD.book_id
  AND NEW.series_id IS OLD.series_id
  AND NEW.base_commodity_id IS OLD.base_commodity_id
  AND NEW.quote_commodity_id IS OLD.quote_commodity_id
  AND NEW.quote_type IS OLD.quote_type
  AND NEW.adjustment_basis IS OLD.adjustment_basis
  AND NEW.price_value IS OLD.price_value
  AND NEW.price_scale IS OLD.price_scale
  AND NEW.base_quantity_value IS OLD.base_quantity_value
  AND NEW.base_quantity_scale IS OLD.base_quantity_scale
  AND NEW.valuation_date IS OLD.valuation_date
  AND NEW.observed_at IS OLD.observed_at
  AND NEW.source_published_at IS OLD.source_published_at
  AND NEW.source_id IS OLD.source_id
  AND NEW.provider_observation_id IS OLD.provider_observation_id
  AND NEW.is_manual IS OLD.is_manual
  AND NEW.is_derived IS OLD.is_derived
  AND NEW.is_approximate IS OLD.is_approximate
  AND NEW.source_transaction_version_id IS OLD.source_transaction_version_id
  AND NEW.supersedes_observation_id IS OLD.supersedes_observation_id
  AND NEW.ingest_run_id IS OLD.ingest_run_id
  AND NEW.derivation_json IS OLD.derivation_json
  AND NEW.metadata_json IS OLD.metadata_json
  AND NEW.recorded_at IS OLD.recorded_at
  AND NEW.created_by_user_id IS OLD.created_by_user_id
  AND NEW.created_audit_event_id IS OLD.created_audit_event_id
)
BEGIN
  SELECT RAISE(ABORT, 'price_observations rows change only once, when a live price is voided');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER price_observations_no_delete
BEFORE DELETE ON price_observations
BEGIN
  SELECT RAISE(ABORT, 'price_observations rows are append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER posting_lines_no_update
BEFORE UPDATE ON posting_lines
BEGIN
  SELECT RAISE(ABORT, 'posting_lines rows never change');
END;
-- +goose StatementEnd

-- Deleting a draft that was never posted removes its postings and versions
-- first. Those have guards of their own, so a transaction that has no version
-- left was such a draft.
-- +goose StatementBegin
CREATE TRIGGER posting_lines_no_delete
BEFORE DELETE ON posting_lines
WHEN EXISTS (SELECT 1 FROM transaction_versions WHERE transaction_id = OLD.transaction_id)
BEGIN
  SELECT RAISE(ABORT, 'posting_lines rows leave only with a draft');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER transactions_no_delete
BEFORE DELETE ON transactions
WHEN EXISTS (SELECT 1 FROM transaction_versions WHERE transaction_id = OLD.id)
BEGIN
  SELECT RAISE(ABORT, 'transactions rows leave only with a draft');
END;
-- +goose StatementEnd

-- A soft-delete records who, when and why; a restore only clears the time.
-- Neither can be rewritten afterwards. transaction_deletion_events keeps the
-- full history of deleting and restoring.
-- +goose StatementBegin
CREATE TRIGGER transactions_no_update
BEFORE UPDATE ON transactions
WHEN NOT (
  (
    (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    OR (
      OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL
      AND NEW.deleted_by_user_id IS OLD.deleted_by_user_id
      AND NEW.deleted_audit_event_id IS OLD.deleted_audit_event_id
      AND NEW.delete_reason IS OLD.delete_reason
    )
  )
  AND NEW.id IS OLD.id
  AND NEW.book_id IS OLD.book_id
  AND NEW.correction_of_transaction_id IS OLD.correction_of_transaction_id
  AND NEW.created_at IS OLD.created_at
  AND NEW.created_by_user_id IS OLD.created_by_user_id
  AND NEW.created_request_id IS OLD.created_request_id
  AND NEW.created_audit_event_id IS OLD.created_audit_event_id
)
BEGIN
  SELECT RAISE(ABORT, 'transactions rows change only when they are soft-deleted or restored');
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER transactions_no_update;
DROP TRIGGER transactions_no_delete;
DROP TRIGGER posting_lines_no_delete;
DROP TRIGGER posting_lines_no_update;
DROP TRIGGER price_observations_no_delete;
DROP TRIGGER price_observations_no_update;
DROP TRIGGER reconciliation_checkpoints_no_delete;
DROP TRIGGER reconciliation_checkpoints_no_update;
DROP TRIGGER import_commit_identities_no_delete;
DROP TRIGGER import_commit_identities_no_update;
DROP TRIGGER account_budget_treatment_versions_no_delete;
DROP TRIGGER account_budget_treatment_versions_no_update;
DROP TRIGGER reconciliation_checkpoint_postings_no_delete;
DROP TRIGGER reconciliation_checkpoint_postings_no_update;
DROP TRIGGER audit_events_no_delete;
DROP TRIGGER audit_events_no_update;

-- +goose StatementBegin
CREATE TRIGGER price_observations_positive_update
BEFORE UPDATE ON price_observations
WHEN NEW.price_value <= 0
BEGIN
  SELECT RAISE(ABORT, 'price observation value must be positive');
END;
-- +goose StatementEnd
