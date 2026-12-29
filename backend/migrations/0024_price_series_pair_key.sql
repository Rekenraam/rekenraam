-- +goose Up
-- https://github.com/Rekenraam/rekenraam/issues/374: a quote refresh stores the
-- provider's own instrument ID, which can serve several pairs: one coin quoted
-- in two currencies, one symbol on two exchanges, or an ID moved between
-- instruments by a correction. The index refused the second pair's series.
-- It now has every column ensurePriceSeriesTx looks a series up by, except
-- status: nothing archives a series. The new key is wider, so no stored row can
-- break it.
DROP INDEX price_series_provider_idx;
CREATE UNIQUE INDEX price_series_provider_idx
  ON price_series (book_id, source_id, provider_series_id, base_commodity_id, quote_commodity_id, quote_type, adjustment_basis, IFNULL(market_code, ''))
  WHERE source_id IS NOT NULL AND provider_series_id IS NOT NULL;

-- +goose Down
DROP INDEX price_series_provider_idx;
CREATE UNIQUE INDEX price_series_provider_idx
  ON price_series (book_id, source_id, provider_series_id)
  WHERE source_id IS NOT NULL AND provider_series_id IS NOT NULL;
