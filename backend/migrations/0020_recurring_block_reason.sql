-- +goose Up
-- Rekenraam/rekenraam#76: a recurring occurrence blocked by an archived tag
-- stored only the English detail "transaction tag is invalid", so Recurring
-- review could not say which tag to restore or remove. block_reason is a
-- stable code the screen translates, and recurring_occurrence_blocked_tags
-- names the tags the latest attempt refused.
--
-- A template's tags reference existing tags of its book, so before this
-- migration that detail meant an archived tag. Those rows take the reason
-- without tag rows: which tags blocked them was never recorded, and the
-- screen must not claim a tag it cannot verify.
ALTER TABLE recurring_occurrences ADD COLUMN block_reason TEXT NOT NULL DEFAULT ''
  CHECK (block_reason IN ('', 'archived_tag'))
  CHECK (block_reason = '' OR status = 'blocked');

UPDATE recurring_occurrences SET block_reason = 'archived_tag'
WHERE status = 'blocked' AND error_summary = 'transaction tag is invalid';

CREATE TABLE recurring_occurrence_blocked_tags (
  occurrence_id INTEGER NOT NULL REFERENCES recurring_occurrences(id) ON DELETE CASCADE,
  book_id INTEGER NOT NULL REFERENCES books(id) ON DELETE RESTRICT,
  tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE RESTRICT,
  PRIMARY KEY (occurrence_id, tag_id)
);

CREATE INDEX recurring_occurrence_blocked_tags_book_tag_idx
  ON recurring_occurrence_blocked_tags (book_id, tag_id);

-- +goose StatementBegin
CREATE TRIGGER recurring_occurrence_blocked_tags_insert_guard
BEFORE INSERT ON recurring_occurrence_blocked_tags
BEGIN
  SELECT CASE WHEN NOT EXISTS (
    SELECT 1
    FROM recurring_occurrences occurrence
    JOIN tags tag ON tag.id = NEW.tag_id
    WHERE occurrence.id = NEW.occurrence_id
      AND occurrence.book_id = NEW.book_id
      AND tag.book_id = NEW.book_id
      AND occurrence.block_reason = 'archived_tag'
  ) THEN RAISE(ABORT, 'recurring blocked tag must name an archived-tag block in the same book') END;
END;
-- +goose StatementEnd

-- Every outcome of an occurrence (a retry, a skip, a discarded draft) writes
-- a new audit event. The tags belong to one attempt, so any new outcome
-- clears them; a writer recording a new archived-tag block inserts its own
-- after this runs.
-- +goose StatementBegin
CREATE TRIGGER recurring_occurrence_blocked_tags_clear
AFTER UPDATE OF status, block_reason, last_audit_event_id ON recurring_occurrences
BEGIN
  DELETE FROM recurring_occurrence_blocked_tags WHERE occurrence_id = NEW.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS recurring_occurrence_blocked_tags_clear;
DROP TRIGGER IF EXISTS recurring_occurrence_blocked_tags_insert_guard;
DROP TABLE IF EXISTS recurring_occurrence_blocked_tags;
ALTER TABLE recurring_occurrences DROP COLUMN block_reason;
