package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type QuoteRefreshTarget struct {
	AssignmentID, BaseCommodityID, QuoteCommodityID, SourceID, InstrumentID int64
	InstrumentType, MIC, ProviderKey, BaseCode, QuoteCode                   string
	// ProviderInstrumentID is the instrument's own ID at the source, or empty.
	ProviderInstrumentID string
}

// Explicit dated assignments opt in to network fetching. There is no ticker
// guessing or fallback from a currency-wide FX default into equities/crypto.
func (r *PricingRepository) QuoteRefreshTargets(ctx context.Context, bookID int64, date string, sourceID int64) ([]QuoteRefreshTarget, error) {
	rows, err := r.database.QueryContext(ctx, `SELECT a.id,a.base_commodity_id,a.quote_commodity_id,a.source_id,ii.id,
 iiv.instrument_type,iiv.identifiers_json,COALESCE(iiv.mic,''),`+quoteProviderSQL+`,b.code,q.code
 FROM pricing_source_assignments a
 JOIN investment_instruments ii ON ii.book_id=a.book_id AND ii.commodity_id=a.base_commodity_id
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id AND iiv.status='active'
 JOIN commodities b ON b.id=a.base_commodity_id
 JOIN commodities q ON q.id=a.quote_commodity_id AND q.kind='currency'
 JOIN `+CurrentReferenceVersions(ctx, "commodity")+` qv ON qv.commodity_id=q.id AND qv.status='active'
 JOIN market_data_sources s ON s.id=a.source_id AND s.status='active'
 WHERE a.book_id=? AND a.status='active' AND a.effective_from<=? AND (a.effective_to IS NULL OR a.effective_to>=?)
 AND (?=0 OR a.source_id=?)
 ORDER BY a.priority,a.id`, bookID, date, date, sourceID, sourceID)
	if err != nil {
		return nil, fmt.Errorf("list assigned quote targets: %w", err)
	}
	defer rows.Close()
	var targets []QuoteRefreshTarget
	for rows.Next() {
		var target QuoteRefreshTarget
		var identifiers string
		if err := rows.Scan(&target.AssignmentID, &target.BaseCommodityID, &target.QuoteCommodityID, &target.SourceID, &target.InstrumentID, &target.InstrumentType, &identifiers, &target.MIC, &target.ProviderKey, &target.BaseCode, &target.QuoteCode); err != nil {
			return nil, err
		}
		target.ProviderInstrumentID = quoteProviderID(target.ProviderKey, identifiers)
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

// providerQuoteRow is one stored value of a provider fact: the quote a source
// returns for a pair under one observation ID of its own.
type providerQuoteRow struct {
	id       int64
	identity string
	voided   bool
}

// holds reports whether the row stores the value with this identity, first or
// repeated.
func (row providerQuoteRow) holds(identity string) bool {
	return row.identity == identity || strings.HasPrefix(row.identity, identity+":")
}

// providerQuoteIdentity is the identity of a quote refresh's row without the
// number that StoreProviderQuote adds when it stores the value again. It is
// empty for any other price.
func providerQuoteIdentity(providerObservationID string) string {
	parts := strings.SplitN(providerObservationID, ":", 3)
	if len(parts) < 2 || parts[0] != "quote" || parts[1] == "" {
		return ""
	}
	return parts[0] + ":" + parts[1]
}

// activeRepeatedQuoteIDsTx finds the other live rows that store the same value
// of the same provider fact as a price.
func activeRepeatedQuoteIDsTx(ctx context.Context, tx *sql.Tx, price PriceObservationRecord) ([]int64, error) {
	identity := providerQuoteIdentity(price.ProviderObservationID.String)
	if identity == "" || !price.SourceID.Valid {
		return nil, nil
	}
	// The range is the identity itself and everything after its ":", which ";"
	// follows in ASCII. It uses the unique provider index.
	rows, err := tx.QueryContext(ctx, `SELECT id, provider_observation_id FROM price_observations
 WHERE source_id=? AND provider_observation_id >= ? AND provider_observation_id < ? AND book_id=? AND id<>? AND voided_at IS NULL
 ORDER BY id`, price.SourceID.Int64, identity, identity+";", price.BookID, price.ID)
	if err != nil {
		return nil, fmt.Errorf("list repeated provider quotes: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var row providerQuoteRow
		if err := rows.Scan(&row.id, &row.identity); err != nil {
			return nil, fmt.Errorf("scan repeated provider quote: %w", err)
		}
		if row.holds(identity) {
			ids = append(ids, row.id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read repeated provider quotes: %w", err)
	}
	return ids, nil
}

// providerQuoteRows lists the values stored for the fact, newest first.
func providerQuoteRows(ctx context.Context, tx *sql.Tx, params CreatePriceObservationParams, originalProviderID string) ([]providerQuoteRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(provider_observation_id,''), voided_at IS NOT NULL FROM price_observations
 WHERE book_id=? AND source_id=? AND base_commodity_id=? AND quote_commodity_id=? AND json_extract(metadata_json,'$.provider_observation_id')=?
 ORDER BY id DESC`, params.BookID, params.Spec.SourceID.Int64, params.Spec.BaseCommodityID, params.Spec.QuoteCommodityID, originalProviderID)
	if err != nil {
		return nil, fmt.Errorf("list provider quote rows: %w", err)
	}
	defer rows.Close()
	var fact []providerQuoteRow
	for rows.Next() {
		var row providerQuoteRow
		if err := rows.Scan(&row.id, &row.identity, &row.voided); err != nil {
			return nil, fmt.Errorf("scan provider quote row: %w", err)
		}
		fact = append(fact, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read provider quote rows: %w", err)
	}
	return fact, nil
}

// usedProviderQuote is the live quote a valuation takes from the source for a
// date, before any price of the owner's own.
type usedProviderQuote struct {
	providerQuoteRow
	// newer is set when it was observed after the quote just returned. Only
	// moments of one provider series compare: after the owner corrects a wrong
	// provider ID, the wrong instrument's clock says nothing about the right one.
	newer bool
}

// providerQuoteInUse reads it with the selection's own order and cutoff: the
// highest id is not the one in use after the clock was set back.
func providerQuoteInUse(ctx context.Context, tx *sql.Tx, params CreatePriceObservationParams) (*usedProviderQuote, error) {
	var used usedProviderQuote
	err := tx.QueryRowContext(ctx, `SELECT po.id, COALESCE(po.provider_observation_id,''), COALESCE(ps.provider_series_id = ? AND julianday(po.observed_at) > julianday(?), 0)
 FROM price_observations po JOIN price_series ps ON ps.id=po.series_id
 WHERE po.book_id=? AND po.base_commodity_id=? AND po.quote_commodity_id=? AND po.quote_type=? AND po.adjustment_basis=? AND po.valuation_date=?
  AND po.source_id=? AND po.voided_at IS NULL AND NOT `+ownerPriceSQL+` AND julianday(po.recorded_at) <= julianday(?)
 ORDER BY `+observationRecencySQL+` LIMIT 1`, params.Spec.ProviderSeriesID, nullableStringValue(params.Spec.ObservedAt), params.BookID, params.Spec.BaseCommodityID, params.Spec.QuoteCommodityID,
		params.Spec.QuoteType, params.Spec.AdjustmentBasis, params.Spec.ValuationDate, params.Spec.SourceID.Int64, params.CreatedAt).Scan(&used.id, &used.identity, &used.newer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read provider quote in use: %w", err)
	}
	return &used, nil
}

// matchProviderQuote returns the stored row that already answers for a returned
// quote, or zero when it needs a new one. Having seen a value before does not
// make it current, so the quote is compared with the one in use.
func matchProviderQuote(used *usedProviderQuote, fact []providerQuoteRow, identity string) int64 {
	for _, row := range fact {
		if row.voided && row.holds(identity) {
			return row.id
		}
	}
	if used != nil && used.holds(identity) {
		return used.id
	}
	if used != nil && used.newer {
		// An answer for an earlier moment is out of date. Storing it would put
		// it in the newer quote's place.
		return used.id
	}
	return 0
}

// StoreProviderQuote keeps retry identity, any same-timestamp correction,
// observation and audit atomic. The caller has already fetched/validated the
// remote fact outside this write transaction. A quote that needs no new row comes
// back with true and may be voided: the caller decides what a voided one means.
// ctx carries the owner's day, which decides the instrument's current ID.
func (r *PricingRepository) StoreProviderQuote(ctx context.Context, params CreatePriceObservationParams, originalProviderID string) (PriceObservationRecord, bool, error) {
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	defer tx.Rollback()
	if err := requireCurrentProviderIDTx(ctx, tx, params); err != nil {
		return PriceObservationRecord{}, false, err
	}
	fact, err := providerQuoteRows(ctx, tx, params, originalProviderID)
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	used, err := providerQuoteInUse(ctx, tx, params)
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	if stored := matchProviderQuote(used, fact, params.Spec.ProviderObservationID); stored != 0 {
		existing, err := priceObservationByIDTx(ctx, tx, params.BookID, stored)
		return existing, err == nil, err
	}
	if len(fact) > 0 {
		params.Spec.SupersedesObservationID = sql.NullInt64{Int64: fact[0].id, Valid: true}
	}
	repeats := 0
	for _, row := range fact {
		if row.holds(params.Spec.ProviderObservationID) {
			repeats++
		}
	}
	if repeats > 0 {
		// The provider went back to an earlier value. Its identity is taken,
		// and rows are never deleted, so their number makes a free one.
		params.Spec.ProviderObservationID = fmt.Sprintf("%s:%d", params.Spec.ProviderObservationID, repeats)
		if used != nil {
			params.Spec.SupersedesObservationID.Int64 = used.id
		}
	}
	auditID, err := insertAuditEvent(ctx, tx, AuditEventParams{BookID: params.BookID, ActorUserID: params.ActorUserID, OriginType: params.OriginType, Operation: params.Operation, OccurredAt: params.CreatedAt, Reason: params.ChangeReason})
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	record, err := insertPriceObservationTx(ctx, tx, params, auditID)
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return PriceObservationRecord{}, false, err
	}
	return record, false, nil
}
