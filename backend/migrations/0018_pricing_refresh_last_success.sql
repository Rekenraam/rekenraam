-- +goose Up
-- Rekenraam/rekenraam#22 review: a pair's refresh state kept only its latest
-- attempt, so a failure after a success erased when the provider last served
-- the pair, and Review's provider row lost its last success. last_success_at
-- is the latest attempt in which this source served the pair; a failure
-- leaves it. Existing rows take it from that evidence: a succeeded or skipped
-- refresh item whose stored observation names this source and pair, or the
-- latest attempt when it succeeded.
ALTER TABLE pricing_refresh_state ADD COLUMN last_success_at TEXT;

UPDATE pricing_refresh_state SET last_success_at = (
  SELECT max(at) FROM (
    SELECT i.created_at AS at
    FROM market_data_ingest_items i
    JOIN price_observations o ON o.id = i.local_ref_id
    WHERE i.book_id = pricing_refresh_state.book_id
      AND i.local_ref_table = 'price_observations'
      AND i.status IN ('succeeded', 'skipped')
      AND o.book_id = pricing_refresh_state.book_id
      AND o.source_id = pricing_refresh_state.source_id
      AND o.base_commodity_id = pricing_refresh_state.base_commodity_id
      AND o.quote_commodity_id = pricing_refresh_state.quote_commodity_id
    UNION ALL
    SELECT pricing_refresh_state.last_attempt_at
    WHERE coalesce(pricing_refresh_state.last_error, '') = ''
  )
);

-- +goose Down
ALTER TABLE pricing_refresh_state DROP COLUMN last_success_at;
