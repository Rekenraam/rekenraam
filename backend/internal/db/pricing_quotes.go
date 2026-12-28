package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

type QuoteRefreshTarget struct {
	AssignmentID, BaseCommodityID, QuoteCommodityID, SourceID, InstrumentID int64
	InstrumentType, IdentifiersJSON, MIC, ProviderKey, BaseCode, QuoteCode  string
}

// Explicit dated assignments opt in to network fetching. There is no ticker
// guessing or fallback from a currency-wide FX default into equities/crypto.
func (r *PricingRepository) QuoteRefreshTargets(ctx context.Context, bookID int64, date string, sourceID int64) ([]QuoteRefreshTarget, error) {
	rows, err := r.database.QueryContext(ctx, `SELECT a.id,a.base_commodity_id,a.quote_commodity_id,a.source_id,ii.id,
 iiv.instrument_type,iiv.identifiers_json,COALESCE(iiv.mic,''),COALESCE(s.provider_key,s.code),b.code,q.code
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
		if err := rows.Scan(&target.AssignmentID, &target.BaseCommodityID, &target.QuoteCommodityID, &target.SourceID, &target.InstrumentID, &target.InstrumentType, &target.IdentifiersJSON, &target.MIC, &target.ProviderKey, &target.BaseCode, &target.QuoteCode); err != nil {
			return nil, err
		}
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

// matchProviderQuote compares a returned value with the one in use, the newest
// live row, because having seen a value before does not make it current. It
// returns the row that already answers for the value, or else the row a new one
// supersedes, and whether that new row repeats an earlier value. A fact without
// rows has neither.
func matchProviderQuote(fact []providerQuoteRow, identity string) (stored, supersedes int64, repeated bool) {
	inUse := slices.IndexFunc(fact, func(row providerQuoteRow) bool { return !row.voided })
	if inUse >= 0 && fact[inUse].holds(identity) {
		return fact[inUse].id, 0, false
	}
	for _, row := range fact {
		if row.holds(identity) {
			if row.voided {
				return row.id, 0, false
			}
			repeated = true
		}
	}
	if repeated {
		return 0, fact[inUse].id, true
	}
	if len(fact) > 0 {
		return 0, fact[0].id, false
	}
	return 0, 0, false
}

// StoreProviderQuote keeps retry identity, any same-timestamp correction,
// observation and audit atomic. The caller has already fetched/validated the
// remote fact outside this write transaction. A quote that needs no new row comes
// back with true and may be voided: the caller decides what a voided one means.
func (r *PricingRepository) StoreProviderQuote(ctx context.Context, params CreatePriceObservationParams, originalProviderID string) (PriceObservationRecord, bool, error) {
	tx, err := r.database.BeginTx(ctx, nil)
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	defer tx.Rollback()
	fact, err := providerQuoteRows(ctx, tx, params, originalProviderID)
	if err != nil {
		return PriceObservationRecord{}, false, err
	}
	stored, supersedes, repeated := matchProviderQuote(fact, params.Spec.ProviderObservationID)
	if stored != 0 {
		existing, err := priceObservationByIDTx(ctx, tx, params.BookID, stored)
		return existing, err == nil, err
	}
	if supersedes != 0 {
		params.Spec.SupersedesObservationID = sql.NullInt64{Int64: supersedes, Valid: true}
		if repeated {
			// The provider went back to an earlier value. Its identity is
			// taken, so the new row's also names the row it replaces.
			params.Spec.ProviderObservationID = fmt.Sprintf("%s:%d", params.Spec.ProviderObservationID, supersedes)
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
