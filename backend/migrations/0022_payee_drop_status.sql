-- +goose Up
-- Rekenraam/rekenraam#185: payees have no archive. A payee has no balance and
-- no postings, so every payee stays usable, and recent-use ranking keeps the
-- lists short. Every version now holds its name, whatever its old status.
--
-- No data guard: no kept database exists yet (owner decision, 2026-12-14), so
-- no archived payee can be carried forward. This must stay ahead of the
-- migration collapse and re-freeze (Rekenraam/rekenraam#199).
DROP INDEX payee_versions_name_idx;
ALTER TABLE payee_versions DROP COLUMN status;
CREATE INDEX payee_versions_name_idx
  ON payee_versions (normalized_name);

-- +goose Down
DROP INDEX payee_versions_name_idx;
ALTER TABLE payee_versions ADD COLUMN status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived'));
CREATE INDEX payee_versions_name_idx
  ON payee_versions (normalized_name, status);
