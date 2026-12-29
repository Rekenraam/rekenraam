package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

// https://github.com/Rekenraam/rekenraam/issues/374: a provider's own
// instrument ID can serve several pairs of one source.

type quoteSeriesFixture struct {
	*investTestFixture
	t       *testing.T
	service *PricingService
	usdID   int64
	now     time.Time
	// coins is CoinGecko's answer; each coin's price is dated by its own
	// last_updated_at.
	coins string
	// onFetch runs while a quote is being downloaded.
	onFetch func()
}

func newQuoteSeriesFixture(t *testing.T) *quoteSeriesFixture {
	t.Helper()
	invest := newInvestTestFixture(t)
	f := &quoteSeriesFixture{investTestFixture: invest, t: t, now: time.Date(2026, 6, 12, 12, 10, 0, 0, time.UTC),
		coins: `{"bitcoin":{"eur":65000,"usd":70000,"last_updated_at":1781265600},"ethereum":{"eur":3000,"usd":3300,"last_updated_at":1781265600}}`}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.onFetch != nil {
			f.onFetch()
		}
		body := f.coins
		switch r.URL.Query().Get("mic_code") {
		case "XAMS":
			body = `{"status":"ok","meta":{"symbol":"ASML","currency":"EUR","mic_code":"XAMS","exchange_timezone":"Europe/Amsterdam"},"values":[{"datetime":"2026-06-11","close":"600"}]}`
		case "XNAS":
			body = `{"status":"ok","meta":{"symbol":"ASML","currency":"USD","mic_code":"XNAS","exchange_timezone":"America/New_York"},"values":[{"datetime":"2026-06-11","close":"700"}]}`
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	f.usdID = seedTestCurrencyCommodity(t, invest.database, "USD")
	f.service = NewPricingService(db.NewPricingRepository(invest.database), marketdata.NewRegistry(
		marketdata.NewCoinGeckoProvider(server.Client(), server.URL, "secret"), marketdata.NewTwelveDataProvider(server.Client(), server.URL, "secret")))
	f.service.SetNowForTest(func() time.Time { return f.now })
	return f
}

// instrument creates an instrument that the source prices in one currency.
func (f *quoteSeriesFixture) instrument(source string, input InvestmentInstrumentInput) InvestmentInstrument {
	f.t.Helper()
	input.OwnerUserID, input.OriginType, input.EffectiveFrom = 1, "browser_api", "2020-01-01"
	input.DisplayName, input.Symbol, input.QuantityScale, input.PriceScale = input.CommodityCode, input.CommodityCode, 8, 8
	instrument, err := f.investmentSvc.CreateInstrument(context.Background(), input)
	require.NoError(f.t, err)
	f.assign(source, instrument.CommodityID, *input.QuoteCommodityID)
	return instrument
}

func (f *quoteSeriesFixture) assign(source string, baseID, quoteID int64) {
	f.t.Helper()
	var sourceID int64
	require.NoError(f.t, f.database.QueryRow(`SELECT id FROM market_data_sources WHERE code=?`, source).Scan(&sourceID))
	_, err := f.service.SaveSourceAssignment(context.Background(), PricingSourceAssignmentInput{OwnerUserID: 1, CommodityID: baseID, QuoteCommodityID: quoteID, SourceID: sourceID, EffectiveFrom: "2020-01-01"})
	require.NoError(f.t, err)
}

func (f *quoteSeriesFixture) useCoin(instrument InvestmentInstrument, id string) []ReplacedProviderID {
	f.t.Helper()
	saved, err := f.investmentSvc.UpdateInstrument(context.Background(), InvestmentInstrumentInput{
		OwnerUserID: 1, OriginType: "browser_api", InstrumentID: instrument.ID, InstrumentType: "crypto", DisplayName: instrument.DisplayName,
		QuantityScale: 8, PriceScale: 8, EffectiveFrom: "2026-06-12", QuoteIdentifiers: map[string]string{"coingecko_id": id},
	})
	require.NoError(f.t, err)
	return saved.ReplacedProviderIDs
}

// refresh runs every assigned pair through the worker a minute later and
// requires each source to report success.
func (f *quoteSeriesFixture) refresh() {
	f.t.Helper()
	ctx := context.Background()
	f.now = f.now.Add(time.Minute)
	_, err := f.service.QueueQuoteRefresh(ctx, 1)
	require.NoError(f.t, err)
	f.service.runDueQuoteRefresh(ctx, slog.New(slog.DiscardHandler), "worker")
	health, err := f.service.SourceHealth(ctx)
	require.NoError(f.t, err)
	require.NotEmpty(f.t, health)
	for _, source := range health {
		assert.Equal(f.t, "ok", source.Status, source.LastError)
	}
}

// valued returns the price a valuation uses for the pair now, or zero.
func (f *quoteSeriesFixture) valued(baseID, quoteID int64) int64 {
	f.t.Helper()
	selected, err := f.service.repository.ListLatestPriceObservationsForPairs(context.Background(), BookID, [][2]int64{{baseID, quoteID}},
		db.ObservationBoundary{AsOf: "2026-06-12", RecordedAt: f.now.Format(time.RFC3339)})
	require.NoError(f.t, err)
	if len(selected) == 0 {
		return 0
	}
	return selected[0].PriceValue
}

func (f *quoteSeriesFixture) stored() (series, observations int) {
	f.t.Helper()
	require.NoError(f.t, f.database.QueryRow(`SELECT (SELECT count(*) FROM price_series), (SELECT count(*) FROM price_observations)`).Scan(&series, &observations))
	return series, observations
}

func TestQuoteRefreshPricesOneCoinInTwoCurrencies(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	coin := f.instrument("coingecko", InvestmentInstrumentInput{InstrumentType: "crypto", CommodityCode: "CRYPTO-BTC", QuoteCommodityID: &f.eurCommodityID, QuoteIdentifiers: map[string]string{"coingecko_id": "bitcoin"}})
	f.assign("coingecko", coin.CommodityID, f.usdID)

	// A repeated refresh finds both series and both quotes again.
	for range 2 {
		f.refresh()
		assert.Equal(t, int64(65000), f.valued(coin.CommodityID, f.eurCommodityID))
		assert.Equal(t, int64(70000), f.valued(coin.CommodityID, f.usdID))
		series, observations := f.stored()
		assert.Equal(t, 2, series)
		assert.Equal(t, 2, observations)
	}
}

func TestQuoteRefreshPricesOneSymbolOnTwoExchanges(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	symbol := map[string]string{"twelve_data_symbol": "ASML"}
	amsterdam := f.instrument("twelve_data", InvestmentInstrumentInput{InstrumentType: "stock", CommodityCode: "ASML-AMS", MIC: "XAMS", QuoteCommodityID: &f.eurCommodityID, QuoteIdentifiers: symbol})
	nasdaq := f.instrument("twelve_data", InvestmentInstrumentInput{InstrumentType: "stock", CommodityCode: "ASML-NAS", MIC: "XNAS", QuoteCommodityID: &f.usdID, QuoteIdentifiers: symbol})

	f.refresh()

	assert.Equal(t, int64(600), f.valued(amsterdam.CommodityID, f.eurCommodityID))
	assert.Equal(t, int64(700), f.valued(nasdaq.CommodityID, f.usdID))
}

// Both coins are quoted on the same date here. pricing_replaced_ids_test.go
// covers a wrong ID whose price has a later date.
func TestQuoteRefreshPricesBothCoinsAfterSwappedIDsAreCorrected(t *testing.T) {
	t.Parallel()
	f := newQuoteSeriesFixture(t)
	bitcoin := f.instrument("coingecko", InvestmentInstrumentInput{InstrumentType: "crypto", CommodityCode: "CRYPTO-BTC", QuoteCommodityID: &f.eurCommodityID, QuoteIdentifiers: map[string]string{"coingecko_id": "ethereum"}})
	ethereum := f.instrument("coingecko", InvestmentInstrumentInput{InstrumentType: "crypto", CommodityCode: "CRYPTO-ETH", QuoteCommodityID: &f.eurCommodityID, QuoteIdentifiers: map[string]string{"coingecko_id": "bitcoin"}})
	f.refresh()
	require.Equal(t, int64(3000), f.valued(bitcoin.CommodityID, f.eurCommodityID))
	require.Equal(t, int64(65000), f.valued(ethereum.CommodityID, f.eurCommodityID))

	f.useCoin(bitcoin, "bitcoin")
	f.useCoin(ethereum, "ethereum")
	f.refresh()

	assert.Equal(t, int64(65000), f.valued(bitcoin.CommodityID, f.eurCommodityID))
	assert.Equal(t, int64(3000), f.valued(ethereum.CommodityID, f.eurCommodityID))
}
