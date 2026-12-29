package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// replacedIDLatestPrices is how many of a replaced ID's prices are listed; the
// record counts them all.
const replacedIDLatestPrices = 5

// ErrQuoteProviderIDReplaced is a quote that was downloaded for a provider ID
// the instrument no longer has.
var ErrQuoteProviderIDReplaced = errors.New("the instrument's provider ID changed while its quote was downloaded")

// quoteProviderSQL is the provider of source s, as quoteIdentifiers names it.
const quoteProviderSQL = `COALESCE(s.provider_key,s.code)`

// quoteIdentifiers names the instrument identifier each provider's quotes are
// fetched with.
var quoteIdentifiers = map[string]string{"coingecko": "coingecko_id", "twelve_data": "twelve_data_symbol", "yahoo_finance": "yahoo_symbol"}

// quoteProviderID is the ID a provider's quotes are fetched with, or empty. The
// refresh stores it on the price series, so a series with another ID holds the
// prices of an ID the owner replaced. It is read here and not in SQL: stored
// identifiers may repeat a name, where Go and the browser use the last value and
// SQLite's json_extract the first.
func quoteProviderID(provider, identifiersJSON string) string {
	var identifiers map[string]json.RawMessage
	if json.Unmarshal([]byte(identifiersJSON), &identifiers) != nil {
		return ""
	}
	var id string
	if json.Unmarshal(identifiers[quoteIdentifiers[provider]], &id) != nil {
		return ""
	}
	return strings.TrimSpace(id)
}

// ReplacedProviderID is a provider ID that an update of an instrument changed
// or cleared, as quoteProviderID reads it.
type ReplacedProviderID struct{ Identifier, ProviderSeriesID string }

// replacedProviderIDsTx returns the IDs replaced by the update with this audit
// event and by those that stored one of the request keys. Each version is
// compared with the one it took over from when it was written, so another
// window's change in between is not attributed to them.
func replacedProviderIDsTx(ctx context.Context, tx *sql.Tx, bookID, instrumentID, auditEventID int64, requestKeys []string) ([]ReplacedProviderID, error) {
	keys, err := json.Marshal(requestKeys)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.effective_from, v.identifiers_json,
  COALESCE(v.change_audit_event_id=? OR v.change_audit_event_id IN (
   SELECT audit_event_id FROM request_keys WHERE book_id=? AND request_key IN (SELECT value FROM json_each(?))),0)
 FROM investment_instrument_versions v
 WHERE v.instrument_id=? AND v.effective_from<=`+referenceDateSQL(ctx)+`
 ORDER BY v.version_seq`, auditEventID, bookID, string(keys), instrumentID)
	if err != nil {
		return nil, fmt.Errorf("list instrument versions: %w", err)
	}
	defer rows.Close()
	var replaced []ReplacedProviderID
	var currentFrom, current string
	for rows.Next() {
		var from, identifiers string
		var asked bool
		if err := rows.Scan(&from, &identifiers, &asked); err != nil {
			return nil, fmt.Errorf("scan instrument version: %w", err)
		}
		if from < currentFrom {
			continue // It governs earlier days only.
		}
		for _, provider := range slices.Sorted(maps.Keys(quoteIdentifiers)) {
			id := ReplacedProviderID{Identifier: quoteIdentifiers[provider], ProviderSeriesID: quoteProviderID(provider, current)}
			if asked && id.ProviderSeriesID != "" && id.ProviderSeriesID != quoteProviderID(provider, identifiers) && !slices.Contains(replaced, id) {
				replaced = append(replaced, id)
			}
		}
		currentFrom, current = from, identifiers
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read instrument versions: %w", err)
	}
	return replaced, nil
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
	SourceID   int64
	SourceName string
	// Identifier names the instrument identifier that held the ID.
	Identifier       string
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
	all, err := quoteSeriesTx(ctx, tx, bookID, commodityID)
	if err != nil {
		return nil, err
	}
	replaced := map[int64]quoteSeries{}
	for _, series := range all {
		if !series.current {
			replaced[series.id] = series
		}
	}
	ids, err := json.Marshal(slices.Collect(maps.Keys(replaced)))
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ps.id, po.id, po.valuation_date
 FROM json_each(?) wanted CROSS JOIN price_series ps ON ps.id=wanted.value
 CROSS JOIN price_observations po ON `+seriesObservationSQL+`
 WHERE `+refreshedQuoteSQL+`
 ORDER BY ps.source_id, ps.provider_series_id, po.valuation_date DESC, po.id DESC`, string(ids))
	if err != nil {
		return nil, fmt.Errorf("list replaced ID prices: %w", err)
	}
	defer rows.Close()
	groups := []ReplacedIDPricesRecord{}
	for rows.Next() {
		var seriesID, id int64
		var date string
		if err := rows.Scan(&seriesID, &id, &date); err != nil {
			return nil, fmt.Errorf("scan replaced ID price: %w", err)
		}
		series := replaced[seriesID]
		if last := len(groups) - 1; last < 0 || groups[last].SourceID != series.sourceID || groups[last].ProviderSeriesID != series.providerID {
			groups = append(groups, ReplacedIDPricesRecord{SourceID: series.sourceID, SourceName: series.sourceName, Identifier: quoteIdentifiers[series.provider],
				ProviderSeriesID: series.providerID, LastValuationDate: date})
		}
		group := &groups[len(groups)-1]
		group.FirstValuationDate = date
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

// inUsePairs is how many pairs one selection reads: SQLite limits the depth of
// an expression, and the clause has a branch per pair.
const inUsePairs = 200

// ReplacedIDPricesInUse finds them. Source health is polled, so the selection
// is only read when a pair has usable quotes under both IDs.
func (r *PricingRepository) ReplacedIDPricesInUse(ctx context.Context, bookID int64, boundary ObservationBoundary) ([]ReplacedIDPriceInUseRecord, error) {
	tx, err := r.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin replaced ID prices in use: %w", err)
	}
	defer rollbackTx(ctx, tx)
	replaced, pairs, err := comparableReplacedSeriesTx(ctx, tx, bookID, boundary)
	if err != nil {
		return nil, err
	}
	var used []ReplacedIDPriceInUseRecord
	for chunk := range slices.Chunk(pairs, inUsePairs) {
		found, err := replacedIDPricesInUseTx(ctx, tx, bookID, boundary, replaced, chunk)
		if err != nil {
			return nil, err
		}
		used = append(used, found...)
	}
	return used, nil
}

func replacedIDPricesInUseTx(ctx context.Context, tx *sql.Tx, bookID int64, boundary ObservationBoundary, replaced map[int64]quoteSeries, pairs [][2]int64) ([]ReplacedIDPriceInUseRecord, error) {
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
		if series, ok := replaced[seriesID]; ok {
			used = append(used, ReplacedIDPriceInUseRecord{BaseCommodityID: series.pair[0], QuoteCommodityID: series.pair[1], SourceID: series.sourceID,
				ProviderSeriesID: series.providerID, ValuationDate: date})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read replaced ID prices in use: %w", err)
	}
	return used, nil
}

// comparableReplacedSeriesTx returns the series of replaced IDs, by series ID,
// where both that ID and the current one have a usable quote for the pair from
// the source, and the distinct pairs.
func comparableReplacedSeriesTx(ctx context.Context, tx *sql.Tx, bookID int64, boundary ObservationBoundary) (map[int64]quoteSeries, [][2]int64, error) {
	all, err := quoteSeriesTx(ctx, tx, bookID, 0)
	if err != nil {
		return nil, nil, err
	}
	type quoted struct{ current, replaced []quoteSeries }
	bySource := map[[3]int64]*quoted{}
	collect := func(series quoteSeries) {
		key := [3]int64{series.pair[0], series.pair[1], series.sourceID}
		if bySource[key] == nil {
			bySource[key] = &quoted{}
		}
		if series.current {
			bySource[key].current = append(bySource[key].current, series)
		} else {
			bySource[key].replaced = append(bySource[key].replaced, series)
		}
	}
	for _, series := range all {
		collect(series)
	}
	var both []quoteSeries
	for _, group := range bySource {
		if len(group.current) > 0 && len(group.replaced) > 0 {
			both = append(append(both, group.current...), group.replaced...)
		}
	}
	if len(both) == 0 {
		return nil, nil, nil
	}
	usable, err := usableQuoteSeriesTx(ctx, tx, both, boundary)
	if err != nil {
		return nil, nil, err
	}
	clear(bySource)
	for _, series := range usable {
		collect(series)
	}
	replaced := map[int64]quoteSeries{}
	pairs := map[[2]int64]bool{}
	for _, group := range bySource {
		if len(group.current) == 0 {
			continue
		}
		for _, series := range group.replaced {
			replaced[series.id] = series
			pairs[series.pair] = true
		}
	}
	return replaced, slices.Collect(maps.Keys(pairs)), nil
}

// quoteSeries is a price series of a quote provider for an instrument.
type quoteSeries struct {
	id                               int64
	pair                             [2]int64
	sourceID                         int64
	sourceName, provider, providerID string
	// current is set when providerID is the instrument's ID now.
	current bool
}

// quoteSeriesTx lists them for one instrument's commodity, or for every
// instrument when commodityID is zero.
func quoteSeriesTx(ctx context.Context, tx *sql.Tx, bookID, commodityID int64) ([]quoteSeries, error) {
	providers, err := json.Marshal(slices.Collect(maps.Keys(quoteIdentifiers)))
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ps.id, ps.base_commodity_id, ps.quote_commodity_id, ps.source_id, s.name, `+quoteProviderSQL+`, ps.provider_series_id, iiv.identifiers_json
 FROM investment_instruments ii
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id
 JOIN price_series ps ON ps.book_id=ii.book_id AND ps.base_commodity_id=ii.commodity_id
 JOIN market_data_sources s ON s.id=ps.source_id
 WHERE ii.book_id=? AND (?=0 OR ii.commodity_id=?) AND ps.provider_series_id IS NOT NULL AND `+quoteProviderSQL+` IN (SELECT value FROM json_each(?))`,
		bookID, commodityID, commodityID, string(providers))
	if err != nil {
		return nil, fmt.Errorf("list quote series: %w", err)
	}
	defer rows.Close()
	var all []quoteSeries
	for rows.Next() {
		var series quoteSeries
		var identifiers string
		if err := rows.Scan(&series.id, &series.pair[0], &series.pair[1], &series.sourceID, &series.sourceName, &series.provider, &series.providerID, &identifiers); err != nil {
			return nil, fmt.Errorf("scan quote series: %w", err)
		}
		series.current = series.providerID == quoteProviderID(series.provider, identifiers)
		all = append(all, series)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read quote series: %w", err)
	}
	return all, nil
}

// usableQuoteSeriesTx keeps the series with a refreshed quote that a valuation
// may use at the boundary.
func usableQuoteSeriesTx(ctx context.Context, tx *sql.Tx, candidates []quoteSeries, boundary ObservationBoundary) ([]quoteSeries, error) {
	byID := map[int64]quoteSeries{}
	for _, series := range candidates {
		byID[series.id] = series
	}
	ids, err := json.Marshal(slices.Collect(maps.Keys(byID)))
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ps.id FROM json_each(?) wanted CROSS JOIN price_series ps ON ps.id=wanted.value
 WHERE EXISTS (SELECT 1 FROM price_observations po JOIN commodities c ON c.id=po.base_commodity_id
  WHERE `+seriesObservationSQL+` AND `+refreshedQuoteSQL+` AND `+compatibleObservationSQL(rawSecurityQuotes)+`
   AND po.valuation_date<=? AND julianday(po.recorded_at)<=julianday(?))`, string(ids), boundary.AsOf, boundary.RecordedAt)
	if err != nil {
		return nil, fmt.Errorf("list usable quote series: %w", err)
	}
	defer rows.Close()
	var usable []quoteSeries
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan usable quote series: %w", err)
		}
		usable = append(usable, byID[id])
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read usable quote series: %w", err)
	}
	return usable, nil
}

// seriesObservationSQL joins observation po to its series ps. The columns
// beside the series ID reach the pair index; there is none on the series.
const seriesObservationSQL = `po.book_id=ps.book_id AND po.base_commodity_id=ps.base_commodity_id AND po.quote_commodity_id=ps.quote_commodity_id
  AND po.quote_type=ps.quote_type AND po.adjustment_basis=ps.adjustment_basis AND po.series_id=ps.id`

// requireCurrentProviderIDTx refuses a downloaded quote whose ID the owner
// replaced in the meantime: it would become a price of the wrong instrument
// after they corrected it.
func requireCurrentProviderIDTx(ctx context.Context, tx *sql.Tx, params CreatePriceObservationParams) error {
	var provider, identifiers string
	err := tx.QueryRowContext(ctx, `SELECT `+quoteProviderSQL+`, iiv.identifiers_json
 FROM investment_instruments ii
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id
 JOIN market_data_sources s ON s.id=?
 WHERE ii.book_id=? AND ii.commodity_id=?`, params.Spec.SourceID.Int64, params.BookID, params.Spec.BaseCommodityID).Scan(&provider, &identifiers)
	if err != nil {
		return fmt.Errorf("read current provider ID: %w", err)
	}
	if quoteProviderID(provider, identifiers) != params.Spec.ProviderSeriesID {
		return ErrQuoteProviderIDReplaced
	}
	return nil
}
