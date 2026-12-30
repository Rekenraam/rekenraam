package app

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/379: prices stored under a
// provider ID the owner has replaced.

const (
	// Unix times of 2026-06-10, 11 and 12, 12:00 UTC.
	quoteTimeJun10 = "1781092800"
	quoteTimeJun11 = "1781179200"
	quoteTimeJun12 = "1781265600"
)

func coinAnswer(bitcoinAt, ethereumAt string) string {
	return `{"bitcoin":{"eur":65000,"last_updated_at":` + bitcoinAt + `},"ethereum":{"eur":3000,"last_updated_at":` + ethereumAt + `}}`
}

func (f *quoteSeriesFixture) coin(code, id string) InvestmentInstrument {
	f.t.Helper()
	return f.instrument("coingecko", InvestmentInstrumentInput{InstrumentType: "crypto", CommodityCode: code, QuoteCommodityID: &f.eurCommodityID, QuoteIdentifiers: map[string]string{"coingecko_id": id}})
}

func (f *quoteSeriesFixture) replaced(instrument InvestmentInstrument) []ReplacedIDPrices {
	f.t.Helper()
	groups, err := f.service.ReplacedIDPrices(context.Background(), instrument.CommodityID)
	require.NoError(f.t, err)
	return groups
}

func (f *quoteSeriesFixture) withdraw(instrument InvestmentInstrument, group ReplacedIDPrices) (int, error) {
	f.t.Helper()
	return f.service.VoidReplacedIDPrices(context.Background(), VoidReplacedIDPricesInput{OwnerUserID: 1, CommodityID: instrument.CommodityID, SourceID: group.SourceID,
		ProviderSeriesID: group.ProviderSeriesID, ExpectedImpact: group.Token, VoidReason: "wrong coin"})
}

// priceInUseFromReplacedID returns what source health says about the pair.
func (f *quoteSeriesFixture) priceInUseFromReplacedID(instrument InvestmentInstrument) *ReplacedIDPriceInUse {
	f.t.Helper()
	health, err := f.service.SourceHealth(context.Background())
	require.NoError(f.t, err)
	for _, source := range health {
		if source.CommodityID == instrument.CommodityID && source.QuoteCommodityID == f.eurCommodityID {
			assert.Equal(f.t, "ok", source.Status)
			return source.ReplacedIDPrice
		}
	}
	require.Fail(f.t, "the pair has no source health")
	return nil
}

func TestReplacedIDPricesAreWithdrawnTogetherWhenTheOwnerCorrectsAnID(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	ethereum := f.coin("CRYPTO-ETH", "bitcoin")
	other := f.coin("CRYPTO-BTC", "bitcoin")
	f.coins = coinAnswer(quoteTimeJun10, quoteTimeJun11)
	f.refresh()
	f.coins = coinAnswer(quoteTimeJun12, quoteTimeJun11)
	f.refresh()
	require.Empty(t, f.replaced(ethereum), "prices of the current ID are never offered")

	f.useCoin(ethereum, "ethereum")
	f.refresh()

	require.Equal(t, int64(65000), f.valued(ethereum.CommodityID, f.eurCommodityID))
	assert.Equal(t, &ReplacedIDPriceInUse{ProviderSeriesID: "bitcoin", ValuationDate: "2026-06-12"}, f.priceInUseFromReplacedID(ethereum))
	groups := f.replaced(ethereum)
	require.Len(t, groups, 1)
	assert.Equal(t, "bitcoin", groups[0].ProviderSeriesID)
	assert.Equal(t, 2, groups[0].PriceCount)
	assert.Equal(t, 2, groups[0].AffectedCount)
	assert.Equal(t, "2026-06-10", groups[0].FirstValuationDate)
	assert.Equal(t, "2026-06-12", groups[0].LastValuationDate)
	require.Len(t, groups[0].LatestPrices, 2)
	assert.Equal(t, "2026-06-12", groups[0].LatestPrices[0].ValuationDate)

	voided, err := f.withdraw(ethereum, groups[0])
	require.NoError(t, err)
	assert.Equal(t, 2, voided)

	assert.Equal(t, int64(3000), f.valued(ethereum.CommodityID, f.eurCommodityID))
	assert.Empty(t, f.replaced(ethereum))
	assert.Nil(t, f.priceInUseFromReplacedID(ethereum))
	assert.Equal(t, int64(65000), f.valued(other.CommodityID, f.eurCommodityID), "another instrument's prices of the same ID stay")

	var rows, audits, reasons int
	require.NoError(t, f.database.QueryRow(`SELECT count(*), count(DISTINCT po.voided_audit_event_id), sum(po.void_reason='wrong coin')
 FROM price_observations po JOIN audit_events ae ON ae.id=po.voided_audit_event_id WHERE ae.operation='pricing.replaced_id_prices.void'`).Scan(&rows, &audits, &reasons))
	assert.Equal(t, []int{2, 1, 2}, []int{rows, audits, reasons})

	f.refresh()
	assert.Equal(t, int64(3000), f.valued(ethereum.CommodityID, f.eurCommodityID), "another refresh does not bring the price back")
}

func TestReplacedIDPricesCanBeWithdrawnFromBothSidesOfASwap(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	bitcoin, ethereum := f.coin("CRYPTO-BTC", "ethereum"), f.coin("CRYPTO-ETH", "bitcoin")
	f.coins = coinAnswer(quoteTimeJun12, quoteTimeJun12)
	f.refresh()
	f.useCoin(bitcoin, "bitcoin")
	f.useCoin(ethereum, "ethereum")
	f.coins = coinAnswer(quoteTimeJun11, quoteTimeJun11)
	f.refresh()
	require.Equal(t, int64(3000), f.valued(bitcoin.CommodityID, f.eurCommodityID))
	require.Equal(t, int64(65000), f.valued(ethereum.CommodityID, f.eurCommodityID))

	for _, coin := range []InvestmentInstrument{bitcoin, ethereum} {
		groups := f.replaced(coin)
		require.Len(t, groups, 1)
		_, err := f.withdraw(coin, groups[0])
		require.NoError(t, err)
	}

	assert.Equal(t, int64(65000), f.valued(bitcoin.CommodityID, f.eurCommodityID))
	assert.Equal(t, int64(3000), f.valued(ethereum.CommodityID, f.eurCommodityID))
}

func TestKeptReplacedIDPricesStayInUseUntilTheNewIDHasALaterQuote(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.coins = coinAnswer(quoteTimeJun11, quoteTimeJun10)
	f.refresh()
	f.useCoin(coin, "ethereum")
	assert.Nil(t, f.priceInUseFromReplacedID(coin), "nothing to report before the new ID has a quote")
	f.refresh()

	assert.Equal(t, int64(65000), f.valued(coin.CommodityID, f.eurCommodityID))
	assert.Equal(t, &ReplacedIDPriceInUse{ProviderSeriesID: "bitcoin", ValuationDate: "2026-06-11"}, f.priceInUseFromReplacedID(coin))

	f.coins = coinAnswer(quoteTimeJun12, quoteTimeJun12)
	f.refresh()

	assert.Equal(t, int64(3000), f.valued(coin.CommodityID, f.eurCommodityID))
	assert.Nil(t, f.priceInUseFromReplacedID(coin))
	assert.Len(t, f.replaced(coin), 1, "kept prices can still be withdrawn later")
}

// The notice compares two quotes, so it needs one that can value the holding.
func TestReplacedIDPriceIsNotReportedWithoutAUsableQuoteOfTheCurrentID(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	ctx := context.Background()
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.coins = coinAnswer(quoteTimeJun12, quoteTimeJun11)
	f.refresh()
	f.useCoin(coin, "ethereum")

	var coingecko int64
	require.NoError(t, f.database.QueryRow(`SELECT id FROM market_data_sources WHERE code='coingecko'`).Scan(&coingecko))
	_, err := f.service.CreatePrice(ctx, PriceObservationInput{OwnerUserID: 1, BaseCommodityID: coin.CommodityID, QuoteCommodityID: f.eurCommodityID, SourceID: &coingecko, ProviderSeriesID: "ethereum", ProviderObservationID: "quote:entered",
		QuoteType: "spot_mid", AdjustmentBasis: "raw", PriceValue: 1, BaseQuantityValue: 1, ValuationDate: "2026-06-10", MetadataJSON: "{}", DerivationJSON: "{}", SeriesMetadataJSON: "{}"})
	require.NoError(t, err)
	assert.Nil(t, f.priceInUseFromReplacedID(coin), "a price added under the current ID is not its quote")

	f.refresh()
	require.NotNil(t, f.priceInUseFromReplacedID(coin))
	var quoteID int64
	require.NoError(t, f.database.QueryRow(`SELECT po.id FROM price_observations po JOIN price_series ps ON ps.id=po.series_id WHERE ps.provider_series_id='ethereum' AND po.price_value=3000`).Scan(&quoteID))
	_, err = f.service.VoidPrice(ctx, VoidPriceInput{OwnerUserID: 1, ObservationID: quoteID, VoidReason: "rejected"})
	require.NoError(t, err)

	require.Equal(t, int64(65000), f.valued(coin.CommodityID, f.eurCommodityID))
	assert.Nil(t, f.priceInUseFromReplacedID(coin), "the only quote of the current ID is voided")
}

// A price calculated from a withdrawn quote carries the same wrong number.
func TestVoidReplacedIDPricesIncludesPricesCalculatedFromThem(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.refresh()
	var quoteID int64
	require.NoError(t, f.database.QueryRow(`SELECT id FROM price_observations`).Scan(&quoteID))
	calculated, err := f.service.CreatePrice(context.Background(), PriceObservationInput{OwnerUserID: 1, BaseCommodityID: coin.CommodityID, QuoteCommodityID: f.usdID, QuoteType: "spot_mid", AdjustmentBasis: "raw",
		PriceValue: 70000, BaseQuantityValue: 1, ValuationDate: "2026-06-12", IsDerived: true, DerivationJSON: fmt.Sprintf(`{"legs":[{"observation_id":%d}]}`, quoteID), MetadataJSON: "{}", SeriesMetadataJSON: "{}"})
	require.NoError(t, err)
	f.useCoin(coin, "ethereum")

	group := f.replaced(coin)[0]
	assert.Equal(t, []int{1, 2}, []int{group.PriceCount, group.AffectedCount})
	voided, err := f.withdraw(coin, group)
	require.NoError(t, err)
	assert.Equal(t, 2, voided)
	var reason string
	require.NoError(t, f.database.QueryRow(`SELECT void_reason FROM price_observations WHERE id=? AND voided_at IS NOT NULL`, calculated.ID).Scan(&reason))
	assert.Equal(t, "derived from a voided observation: wrong coin", reason)
}

// The owner's own price, a trade price and another source's price share the
// pair and dates with the replaced ID's quote. So does a price sent to the API
// with the source, the ID and an observation ID like a refresh's own: only the
// audit event says who stored it.
func TestReplacedIDPricesLeaveEveryOtherPriceAlone(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	ctx := context.Background()
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.refresh()
	var coingecko, yahoo int64
	require.NoError(t, f.database.QueryRow(`SELECT (SELECT id FROM market_data_sources WHERE code='coingecko'), (SELECT id FROM market_data_sources WHERE code='yahoo_finance')`).Scan(&coingecko, &yahoo))
	base := PriceObservationInput{OwnerUserID: 1, BaseCommodityID: coin.CommodityID, QuoteCommodityID: f.eurCommodityID, PriceValue: 1, BaseQuantityValue: 1, ValuationDate: "2026-06-12", AdjustmentBasis: "raw", MetadataJSON: "{}", DerivationJSON: "{}", SeriesMetadataJSON: "{}"}
	manual, override, trade, otherSource, ownProviderPrice := base, base, base, base, base
	manual.IsManual, manual.QuoteType = true, "manual"
	override.QuoteType, override.SourceID, override.ProviderSeriesID, override.ProviderObservationID = "valuation_override", &coingecko, "bitcoin", "quote:override"
	trade.QuoteType, trade.AdjustmentBasis = "trade_implied", "not_applicable"
	otherSource.QuoteType, otherSource.SourceID, otherSource.ProviderSeriesID, otherSource.ProviderObservationID = "spot_mid", &yahoo, "ETH-EUR", "yahoo:1"
	ownProviderPrice.QuoteType, ownProviderPrice.SourceID, ownProviderPrice.ProviderSeriesID, ownProviderPrice.ProviderObservationID = "spot_mid", &coingecko, "bitcoin", "quote:external-daily-close"
	for _, input := range []PriceObservationInput{manual, override, trade, otherSource, ownProviderPrice} {
		_, err := f.service.CreatePrice(ctx, input)
		require.NoError(t, err)
	}
	f.useCoin(coin, "ethereum")

	groups := f.replaced(coin)
	require.Len(t, groups, 1)
	require.Equal(t, 1, groups[0].PriceCount)
	voided, err := f.withdraw(coin, groups[0])
	require.NoError(t, err)
	assert.Equal(t, 1, voided)
	var live int
	require.NoError(t, f.database.QueryRow(`SELECT count(*) FROM price_observations WHERE voided_at IS NULL`).Scan(&live))
	assert.Equal(t, 5, live)
}

func TestVoidReplacedIDPricesRefusesASetTheOwnerDidNotSee(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.coins = coinAnswer(quoteTimeJun11, quoteTimeJun11)
	f.refresh()
	f.useCoin(coin, "ethereum")
	seen := f.replaced(coin)[0]

	// The ID is the current one again: its prices are the right ones.
	f.useCoin(coin, "bitcoin")
	_, err := f.withdraw(coin, seen)
	require.ErrorIs(t, err, ErrPriceImpactStale)

	// The set grew after it was shown.
	f.coins = coinAnswer(quoteTimeJun12, quoteTimeJun12)
	f.refresh()
	f.useCoin(coin, "ethereum")
	_, err = f.withdraw(coin, seen)
	require.ErrorIs(t, err, ErrPriceImpactStale)
	var voided int
	require.NoError(t, f.database.QueryRow(`SELECT count(*) FROM price_observations WHERE voided_at IS NOT NULL`).Scan(&voided))
	assert.Zero(t, voided)

	group := f.replaced(coin)[0]
	_, err = f.withdraw(coin, group)
	require.NoError(t, err)
	_, err = f.withdraw(coin, group)
	require.ErrorIs(t, err, ErrPriceImpactStale, "a repeated request finds nothing to withdraw")

	for name, input := range map[string]VoidReplacedIDPricesInput{
		"owner":  {CommodityID: coin.CommodityID, SourceID: seen.SourceID, ProviderSeriesID: "bitcoin", ExpectedImpact: seen.Token, VoidReason: "x"},
		"reason": {OwnerUserID: 1, CommodityID: coin.CommodityID, SourceID: seen.SourceID, ProviderSeriesID: "bitcoin", ExpectedImpact: seen.Token, VoidReason: " "},
		"token":  {OwnerUserID: 1, CommodityID: coin.CommodityID, SourceID: seen.SourceID, ProviderSeriesID: "bitcoin", VoidReason: "x"},
	} {
		_, err := f.service.VoidReplacedIDPrices(context.Background(), input)
		require.ErrorAs(t, err, &ValidationError{}, name)
	}
}

func TestQuoteRefreshDoesNotStoreAnIDReplacedDuringTheDownload(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	ctx := context.Background()
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.onFetch = func() {
		f.onFetch = nil
		f.useCoin(coin, "ethereum")
	}
	_, err := f.service.QueueQuoteRefresh(ctx, 1)
	require.NoError(t, err)
	f.service.runDueQuoteRefresh(ctx, slog.New(slog.DiscardHandler), "worker")

	_, observations := f.stored()
	assert.Zero(t, observations, "the old ID's price arrived after the correction")
	var status string
	require.NoError(t, f.database.QueryRow(`SELECT status FROM background_work_items WHERE kind=?`, quoteRefreshWorkKind).Scan(&status))
	assert.Equal(t, "pending", status)

	f.now = f.now.Add(5 * time.Minute)
	f.service.runDueQuoteRefresh(ctx, slog.New(slog.DiscardHandler), "worker")
	assert.Equal(t, int64(3000), f.valued(coin.CommodityID, f.eurCommodityID))
	assert.Nil(t, f.priceInUseFromReplacedID(coin))
}

// An instrument's identifiers can also be written as one object, so the ID a
// refresh uses and the ID its prices are compared with must read it alike.
func TestReplacedIDPricesReadTheIDTheRefreshUses(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	coin := f.instrument("coingecko", InvestmentInstrumentInput{InstrumentType: "crypto", CommodityCode: "CRYPTO-ETH", QuoteCommodityID: &f.eurCommodityID, IdentifiersJSON: `{"coingecko_id":" bitcoin "}`})
	f.refresh()
	assert.Equal(t, int64(65000), f.valued(coin.CommodityID, f.eurCommodityID))
	assert.Empty(t, f.replaced(coin))

	f.useCoin(coin, "")
	assert.Len(t, f.replaced(coin), 1, "a cleared ID leaves its prices as another ID's")
	_, err := f.service.ReplacedIDPrices(context.Background(), 0)
	require.ErrorAs(t, err, &ValidationError{})
}

// Go and the browser read the last of a repeated key and SQLite the first, so
// one reader decides what the instrument's ID is.
func TestQuoteRefreshUsesTheLastOfRepeatedIdentifiers(t *testing.T) {
	t.Parallel()
	for name, identifiers := range map[string]string{
		"last one counts":     `{"coingecko_id":"bitcoin","coingecko_id":"ethereum"}`,
		"surrounding space":   "{\"coingecko_id\":\"\\tethereum\\n\"}",
		"next line character": "{\"coingecko_id\":\"\u0085ethereum\u0085\"}",
		"escaped member name": `{"coingecko_id":"bitcoin","coingecko\u005fid":"ethereum"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newQuoteSeriesFixture(t)
			coin := f.instrument("coingecko", InvestmentInstrumentInput{InstrumentType: "crypto", CommodityCode: "CRYPTO-ETH", QuoteCommodityID: &f.eurCommodityID, IdentifiersJSON: identifiers})
			f.refresh()
			assert.Equal(t, int64(3000), f.valued(coin.CommodityID, f.eurCommodityID))
			assert.Empty(t, f.replaced(coin))
			// The editor finds the prices to ask about by what the save says it replaced.
			assert.Equal(t, []ReplacedProviderID{{Identifier: "coingecko_id", ProviderSeriesID: "ethereum"}}, f.useCoin(coin, "bitcoin"))
			require.Len(t, f.replaced(coin), 1)
			assert.Equal(t, "ethereum", f.replaced(coin)[0].ProviderSeriesID)
		})
	}
}

func TestSourceHealthReadsAnyNumberOfReplacedIDs(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	coin := f.coin("CRYPTO-ETH", "bitcoin")
	f.coins = coinAnswer(quoteTimeJun12, quoteTimeJun11)
	f.refresh()
	f.useCoin(coin, "ethereum")
	f.refresh()
	_, err := f.database.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1001)
 INSERT INTO price_series (book_id,base_commodity_id,quote_commodity_id,source_id,quote_type,adjustment_basis,provider_series_id,status,metadata_json,created_at,created_by_user_id,created_audit_event_id)
 SELECT book_id,base_commodity_id,quote_commodity_id,source_id,quote_type,adjustment_basis,'old-'||i,status,metadata_json,created_at,created_by_user_id,created_audit_event_id FROM price_series,n WHERE provider_series_id='bitcoin'`)
	require.NoError(t, err)
	_, err = f.database.Exec(`INSERT INTO price_observations(book_id,series_id,base_commodity_id,quote_commodity_id,quote_type,adjustment_basis,price_value,price_scale,base_quantity_value,base_quantity_scale,valuation_date,source_id,provider_observation_id,is_manual,is_derived,derivation_json,metadata_json,recorded_at,created_by_user_id,created_audit_event_id)
 SELECT po.book_id,ps.id,po.base_commodity_id,po.quote_commodity_id,po.quote_type,po.adjustment_basis,1,0,1,0,'2026-06-01',po.source_id,'quote:'||ps.provider_series_id,0,0,'{}','{}',po.recorded_at,po.created_by_user_id,po.created_audit_event_id
 FROM price_series ps, price_observations po JOIN price_series bitcoin ON bitcoin.id=po.series_id WHERE ps.provider_series_id GLOB 'old-*' AND bitcoin.provider_series_id='bitcoin'`)
	require.NoError(t, err)

	assert.Equal(t, &ReplacedIDPriceInUse{ProviderSeriesID: "bitcoin", ValuationDate: "2026-06-12"}, f.priceInUseFromReplacedID(coin))
	assert.Len(t, f.replaced(coin), 1002)
}
