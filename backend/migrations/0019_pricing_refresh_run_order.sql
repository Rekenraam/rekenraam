-- +goose Up
-- Rekenraam/rekenraam#22 review: pricing_refresh_state ordered overlapping
-- writes by whole-second attempt times. Two refreshes started in the same
-- second tied, so an older run's late failure could replace a newer success,
-- and every item of one backfill run shares its start time, so the run's
-- later days could not advance the served date. The refresh run is the
-- durable order: run ids follow the order runs start, and one run writes its
-- items in sequence. last_attempt_run_id is the run of the latest attempt,
-- last_success_run_id the run of the last success. Existing rows keep NULL,
-- which is older than any run recorded from now on.
ALTER TABLE pricing_refresh_state ADD COLUMN last_attempt_run_id INTEGER CHECK (last_attempt_run_id > 0);
ALTER TABLE pricing_refresh_state ADD COLUMN last_success_run_id INTEGER CHECK (last_success_run_id > 0);

-- +goose Down
ALTER TABLE pricing_refresh_state DROP COLUMN last_success_run_id;
ALTER TABLE pricing_refresh_state DROP COLUMN last_attempt_run_id;
