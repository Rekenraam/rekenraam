package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// replacedIDLatestPrices is how many of a replaced ID's prices are listed; the
// record counts them all.
const replacedIDLatestPrices = 5

// ErrQuoteProviderIDReplaced is a quote that was downloaded for a provider ID
// the instrument no longer has.
var ErrQuoteProviderIDReplaced = errors.New("the instrument's provider ID changed while its quote was downloaded")

// currentProviderIDSQL is the ID that instrument version iiv has for quotes of
// source s: empty when it has none, and NULL when the source is not a quote
// provider. The refresh fetches with it and stores it on the price series, so
// a series with another ID holds the prices of an ID the owner replaced.
var currentProviderIDSQL = `CASE COALESCE(s.provider_key,s.code)
  WHEN 'coingecko' THEN ` + instrumentIdentifierSQL("coingecko_id") + `
  WHEN 'twelve_data' THEN ` + instrumentIdentifierSQL("twelve_data_symbol") + `
  WHEN 'yahoo_finance' THEN ` + instrumentIdentifierSQL("yahoo_symbol") + `
 END`

func instrumentIdentifierSQL(key string) string {
	return `COALESCE(TRIM(CASE WHEN json_type(iiv.identifiers_json,'$.` + key + `')='text' THEN json_extract(iiv.identifiers_json,'$.` + key + `') END),'')`
}

// QuoteRefreshStoreOperation is the audit operation of every price the quote
// refresh stores, and of no other price.
const QuoteRefreshStoreOperation = "pricing.quote_refresh.store"

// refreshedQuoteSQL holds for a live price that the quote refresh stored,
// whatever else shares its series. Only the audit event says so: the source,
// both provider IDs and the flags are all accepted from an API caller.
const refreshedQuoteSQL = `(po.voided_at IS NULL AND EXISTS (
  SELECT 1 FROM audit_events ae WHERE ae.id=po.created_audit_event_id AND ae.operation='` + QuoteRefreshStoreOperation + `'))`

// ReplacedIDPricesRecord is the live prices the quote refresh stored for an
// instrument under one provider ID that is no longer the instrument's.
type ReplacedIDPricesRecord struct {
	SourceID         int64
	ProviderSeriesID string
	PriceCount       int
	// AffectedCount adds the calculated prices a withdrawal would also void.
	AffectedCount                         int
	FirstValuationDate, LastValuationDate string
	// LatestPrices has the most recent ones, by valuation date.
	LatestPrices []PriceObservationRecord
	Token        string

	// ids are the prices, latest first; affectedIDs adds the calculated ones.
	ids, affectedIDs []int64
}

// ReplacedIDPrices lists them per source and ID.
func (r *PricingRepository) ReplacedIDPrices(ctx context.Context, bookID, commodityID int64) ([]ReplacedIDPricesRecord, error) {
	tx, err := r.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin replaced ID prices: %w", err)
	}
	defer rollbackTx(ctx, tx)
	groups, err := replacedIDPricesTx(ctx, tx, bookID, commodityID)
	if err != nil {
		return nil, err
	}
	for index := range groups {
		group := &groups[index]
		for _, id := range group.ids[:min(len(group.ids), replacedIDLatestPrices)] {
			price, err := priceObservationByIDTx(ctx, tx, bookID, id)
			if err != nil {
				return nil, err
			}
			group.LatestPrices = append(group.LatestPrices, price)
		}
	}
	return groups, nil
}

func replacedIDPricesTx(ctx context.Context, tx *sql.Tx, bookID, commodityID int64) ([]ReplacedIDPricesRecord, error) {
	groups, err := replacedIDGroupsTx(ctx, tx, bookID, commodityID)
	if err != nil {
		return nil, err
	}
	for index := range groups {
		group := &groups[index]
		group.affectedIDs, err = voidCascadeIDsTx(ctx, tx, bookID, group.ids)
		if err != nil {
			return nil, err
		}
		group.PriceCount, group.AffectedCount = len(group.ids), len(group.affectedIDs)
		payload, err := json.Marshal([]any{commodityID, group.SourceID, group.ProviderSeriesID, group.affectedIDs})
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(payload)
		group.Token = hex.EncodeToString(digest[:])
	}
	return groups, nil
}

func replacedIDGroupsTx(ctx context.Context, tx *sql.Tx, bookID, commodityID int64) ([]ReplacedIDPricesRecord, error) {
	rows, err := tx.QueryContext(ctx, `SELECT ps.source_id, ps.provider_series_id, po.id, po.valuation_date
 FROM investment_instruments ii
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id
 JOIN price_series ps ON ps.book_id=ii.book_id AND ps.base_commodity_id=ii.commodity_id
 JOIN market_data_sources s ON s.id=ps.source_id
 JOIN price_observations po ON po.book_id=ps.book_id AND po.base_commodity_id=ps.base_commodity_id AND po.quote_commodity_id=ps.quote_commodity_id
  AND po.quote_type=ps.quote_type AND po.adjustment_basis=ps.adjustment_basis AND po.series_id=ps.id
 WHERE ii.book_id=? AND ii.commodity_id=? AND ps.provider_series_id <> `+currentProviderIDSQL+` AND `+refreshedQuoteSQL+`
 ORDER BY ps.source_id, ps.provider_series_id, po.valuation_date DESC, po.id DESC`, bookID, commodityID)
	if err != nil {
		return nil, fmt.Errorf("list replaced ID prices: %w", err)
	}
	defer rows.Close()
	groups := []ReplacedIDPricesRecord{}
	for rows.Next() {
		var row ReplacedIDPricesRecord
		var id int64
		if err := rows.Scan(&row.SourceID, &row.ProviderSeriesID, &id, &row.FirstValuationDate); err != nil {
			return nil, fmt.Errorf("scan replaced ID price: %w", err)
		}
		if last := len(groups) - 1; last < 0 || groups[last].SourceID != row.SourceID || groups[last].ProviderSeriesID != row.ProviderSeriesID {
			row.LastValuationDate = row.FirstValuationDate
			groups = append(groups, row)
		}
		group := &groups[len(groups)-1]
		group.FirstValuationDate = row.FirstValuationDate
		group.ids = append(group.ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read replaced ID prices: %w", err)
	}
	return groups, nil
}

type VoidReplacedIDPricesParams struct {
	// Void carries the actor, the reason and the token of the set the owner
	// saw; its ObservationID is not used.
	Void             VoidPriceObservationParams
	CommodityID      int64
	SourceID         int64
	ProviderSeriesID string
}

// VoidReplacedIDPrices voids every price of one replaced ID under one audit
// event and returns how many prices that was, calculated ones included. It
// reads the set again inside the write transaction: an ID that is the
// instrument's current one again has no replaced prices, so the right ones are
// never withdrawn.
func (r *PricingRepository) VoidReplacedIDPrices(ctx context.Context, params VoidReplacedIDPricesParams) (int, error) {
	void := params.Void
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin void replaced ID prices: %w", err)
	}
	defer rollbackTx(ctx, tx)
	groups, err := replacedIDPricesTx(ctx, tx, void.BookID, params.CommodityID)
	if err != nil {
		return 0, err
	}
	var ids, affected []int64
	for _, group := range groups {
		if group.SourceID == params.SourceID && group.ProviderSeriesID == params.ProviderSeriesID && group.Token == void.ExpectedImpact {
			ids, affected = group.ids, group.affectedIDs
		}
	}
	if len(ids) == 0 {
		return 0, ErrPriceImpactStale
	}
	auditEventID, err := insertAuditEvent(ctx, tx, AuditEventParams{
		BookID: void.BookID, ActorUserID: void.ActorUserID, AuthSessionID: void.AuthSessionID, OccurredAt: void.VoidedAt,
		RequestID: void.RequestID, OriginType: void.OriginType, Operation: void.Operation, Reason: void.ChangeReason,
	})
	if err != nil {
		return 0, err
	}
	// One statement per kind of reason: years of daily quotes would otherwise
	// hold the writer for seconds.
	for _, batch := range []struct {
		ids    []int64
		reason string
	}{{ids, void.VoidReason}, {affected[len(ids):], "derived from a voided observation: " + void.VoidReason}} {
		encoded, err := json.Marshal(batch.ids)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE price_observations
 SET voided_at=?, voided_by_user_id=?, void_reason=?, voided_audit_event_id=?
 WHERE book_id=? AND id IN (SELECT value FROM json_each(?)) AND voided_at IS NULL`,
			void.VoidedAt, void.ActorUserID, batch.reason, auditEventID, void.BookID, string(encoded)); err != nil {
			return 0, fmt.Errorf("void replaced ID prices: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit void replaced ID prices: %w", err)
	}
	return len(affected), nil
}

// ReplacedIDPriceInUseRecord is a pair that is valued with a replaced ID's
// price although the source has a usable quote for its current ID.
type ReplacedIDPriceInUseRecord struct {
	BaseCommodityID, QuoteCommodityID, SourceID int64
	ProviderSeriesID, ValuationDate             string
}

// ReplacedIDPricesInUse finds them. Source health is polled, so the selection
// is only read when a pair has been quoted under both IDs.
func (r *PricingRepository) ReplacedIDPricesInUse(ctx context.Context, bookID int64, boundary ObservationBoundary) ([]ReplacedIDPriceInUseRecord, error) {
	tx, err := r.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin replaced ID prices in use: %w", err)
	}
	defer rollbackTx(ctx, tx)
	replaced, pairs, err := replacedIDSeriesTx(ctx, tx, bookID, boundary)
	if err != nil || len(pairs) == 0 {
		return nil, err
	}
	clause, args := observationPairClause(pairs)
	rows, err := tx.QueryContext(ctx, observationSelectionCTE+`SELECT po.series_id, po.valuation_date FROM selection_latest po WHERE `+clause+` AND `+refreshedQuoteSQL,
		append([]any{bookID, boundary.AsOf, boundary.RecordedAt}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("select replaced ID prices in use: %w", err)
	}
	defer rows.Close()
	var used []ReplacedIDPriceInUseRecord
	for rows.Next() {
		var seriesID int64
		var date string
		if err := rows.Scan(&seriesID, &date); err != nil {
			return nil, fmt.Errorf("scan replaced ID price in use: %w", err)
		}
		if record, ok := replaced[seriesID]; ok {
			record.ValuationDate = date
			used = append(used, record)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read replaced ID prices in use: %w", err)
	}
	return used, nil
}

// replacedIDSeriesTx returns the series of replaced IDs that have a usable
// quote, by series ID, for pairs the current ID has a usable quote for too.
func replacedIDSeriesTx(ctx context.Context, tx *sql.Tx, bookID int64, boundary ObservationBoundary) (map[int64]ReplacedIDPriceInUseRecord, [][2]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT ps.id, ps.base_commodity_id, ps.quote_commodity_id, ps.source_id, ps.provider_series_id
 FROM investment_instruments ii
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id
 JOIN price_series ps ON ps.book_id=ii.book_id AND ps.base_commodity_id=ii.commodity_id
 JOIN market_data_sources s ON s.id=ps.source_id
 JOIN price_series own ON own.book_id=ps.book_id AND own.base_commodity_id=ps.base_commodity_id AND own.quote_commodity_id=ps.quote_commodity_id AND own.source_id=ps.source_id
  AND own.provider_series_id=`+currentProviderIDSQL+`
 WHERE ii.book_id=? AND ps.provider_series_id <> own.provider_series_id
  AND `+usableRefreshedQuoteSQL("ps")+` AND `+usableRefreshedQuoteSQL("own"),
		bookID, boundary.AsOf, boundary.RecordedAt, boundary.AsOf, boundary.RecordedAt)
	if err != nil {
		return nil, nil, fmt.Errorf("list replaced ID series: %w", err)
	}
	defer rows.Close()
	replaced := map[int64]ReplacedIDPriceInUseRecord{}
	var pairs [][2]int64
	for rows.Next() {
		var id int64
		var record ReplacedIDPriceInUseRecord
		if err := rows.Scan(&id, &record.BaseCommodityID, &record.QuoteCommodityID, &record.SourceID, &record.ProviderSeriesID); err != nil {
			return nil, nil, fmt.Errorf("scan replaced ID series: %w", err)
		}
		replaced[id] = record
		pairs = append(pairs, [2]int64{record.BaseCommodityID, record.QuoteCommodityID})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read replaced ID series: %w", err)
	}
	return replaced, pairs, nil
}

// usableRefreshedQuoteSQL holds for a price series with a refreshed quote that a
// valuation may use at the boundary given by its two parameters: the as-of date
// and the recorded-at cutoff.
func usableRefreshedQuoteSQL(series string) string {
	return strings.ReplaceAll(`EXISTS (SELECT 1 FROM price_observations po JOIN commodities c ON c.id=po.base_commodity_id
   WHERE po.book_id=$s.book_id AND po.base_commodity_id=$s.base_commodity_id AND po.quote_commodity_id=$s.quote_commodity_id
    AND po.quote_type=$s.quote_type AND po.adjustment_basis=$s.adjustment_basis AND po.series_id=$s.id AND `+refreshedQuoteSQL+`
    AND `+compatibleObservationSQL(rawSecurityQuotes)+` AND po.valuation_date<=? AND julianday(po.recorded_at)<=julianday(?))`, "$s", series)
}

// requireCurrentProviderIDTx refuses a downloaded quote whose ID the owner
// replaced in the meantime: it would become a price of the wrong instrument
// after they corrected it.
func requireCurrentProviderIDTx(ctx context.Context, tx *sql.Tx, params CreatePriceObservationParams) error {
	var current sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT `+currentProviderIDSQL+`
 FROM investment_instruments ii
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id
 JOIN market_data_sources s ON s.id=?
 WHERE ii.book_id=? AND ii.commodity_id=?`, params.Spec.SourceID.Int64, params.BookID, params.Spec.BaseCommodityID).Scan(&current)
	if err != nil {
		return fmt.Errorf("read current provider ID: %w", err)
	}
	if current.String != params.Spec.ProviderSeriesID {
		return ErrQuoteProviderIDReplaced
	}
	return nil
}
