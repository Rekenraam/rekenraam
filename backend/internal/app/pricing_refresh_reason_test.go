package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

// https://github.com/Rekenraam/rekenraam/issues/270: a failed FX refresh must report the reason that explains it. Every
// seeded source stays active, as in a new installation: the last one tried
// (Yahoo Finance) has no FX rates, and its reason used to replace all others.
func TestFXRefreshReportsTheReasonThatExplainsTheFailure(t *testing.T) {
	t.Parallel()
	const (
		noRate   = "provider frankfurter returned no USD/GBP rate"
		future   = "provider frankfurter returned a future date for USD/GBP"
		badDate  = "provider frankfurter returned an invalid date for USD/GBP"
		saveFail = "save USD/GBP rate from frankfurter: "
		injected = "injected save failure"
	)
	usable := fakeFXRate{value: 8, scale: 1}
	for _, test := range []struct {
		name       string
		rates      map[string]fakeFXRate
		failSaving string
		wants      []string
	}{
		{name: "no_matching_pair", wants: []string{noRate}},
		{name: "future_date", rates: map[string]fakeFXRate{"USD/GBP": {value: 8, scale: 1, publishedAt: "2026-06-13T00:00:00Z"}}, wants: []string{future}},
		{name: "invalid_date", rates: map[string]fakeFXRate{"USD/GBP": {value: 8, scale: 1, publishedAt: "2026-06-3xT00:00:00Z"}}, wants: []string{badDate}},
		{name: "failed_save", rates: map[string]fakeFXRate{"USD/GBP": usable}, failSaving: "NEW.is_derived = 0", wants: []string{saveFail, injected}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{code: "frankfurter", rates: test.rates}))
			if test.failSaving != "" {
				_, err := database.Exec(`CREATE TRIGGER reject_rate BEFORE INSERT ON price_observations WHEN ` + test.failSaving + ` BEGIN SELECT RAISE(ABORT, '` + injected + `'); END`)
				require.NoError(t, err)
			}
			target := fxTargetForTest(t, database, 1, 3)
			now := time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC)

			for hops, context := range map[int]string{0: "FX rate USD/GBP is unavailable: ", 1: "; through other currencies: "} {
				_, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(hops), 0, "", now)
				require.Error(t, err)
				assert.ErrorContains(t, err, context)
				for _, want := range test.wants {
					assert.ErrorContains(t, err, want)
				}
				if test.name != "no_matching_pair" {
					assert.NotContains(t, err.Error(), noRate)
				}
			}

			// The stored reason is what the owner and the logs see.
			run, err := service.RunRefresh(ctx, 1, 0, "manual")
			require.NoError(t, err)
			assert.Equal(t, "failed", run.Status)
			var itemError, stateError string
			require.NoError(t, database.QueryRow(`SELECT
				(SELECT error FROM market_data_ingest_items WHERE run_id = ?
					AND json_extract(raw_json, '$.base_commodity_id') = 1 AND json_extract(raw_json, '$.quote_commodity_id') = 3),
				(SELECT last_error FROM pricing_refresh_state WHERE base_commodity_id = 1 AND quote_commodity_id = 3)`, run.ID).Scan(&itemError, &stateError))
			for _, want := range test.wants {
				assert.Contains(t, itemError, want)
				assert.Contains(t, stateError, want)
			}
		})
	}
}

// The run itself keeps the last failed pair's reason; with one pair that is
// the direct reason, even though the attempt through other currencies failed
// after it.
func TestFXRefreshRunLastErrorKeepsTheDirectReason(t *testing.T) {
	t.Parallel()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 9, scale: 1}, "EUR/USD": {value: 11, scale: 1}},
	}))
	_, err := database.Exec(`CREATE TRIGGER reject_rate BEFORE INSERT ON price_observations BEGIN SELECT RAISE(ABORT, 'injected save failure'); END`)
	require.NoError(t, err)

	run, err := service.RunRefresh(context.Background(), 1, 0, "manual")
	require.NoError(t, err)
	assert.Contains(t, run.LastError, "rate from frankfurter: ")
	assert.Contains(t, run.LastError, "injected save failure")
	assert.Contains(t, run.LastError, "; through other currencies: no triangulation currency is available")
}

// A leg that arrived but could not be saved explains a failed chain better
// than a later candidate the provider has no rate for.
func TestFXRefreshKeepsAFailedLegSaveOverALaterMissingRate(t *testing.T) {
	t.Parallel()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP", "JPY"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 9, scale: 1}},
	}))
	_, err := database.Exec(`CREATE TRIGGER reject_rate BEFORE INSERT ON price_observations BEGIN SELECT RAISE(ABORT, 'injected save failure'); END`)
	require.NoError(t, err)

	_, err = service.refreshFXTarget(context.Background(), 1, fxTargetForTest(t, database, 1, 4), policyWithHops(1), 0, "", time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC))
	assert.ErrorContains(t, err, "provider frankfurter returned no USD/JPY rate; through other currencies: save USD/EUR rate from frankfurter: ")
}

// When no source was able to answer, the reason says so instead of naming a
// source that was never asked.
func TestFXRefreshReasonWhenNoSourceCanServeTheRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(latestOnlyFXProvider{fakeFXProvider{code: "frankfurter"}}))
	target := fxTargetForTest(t, database, 1, 3)
	now := time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC)
	sources, err := db.NewPricingRepository(database).ListSources(ctx)
	require.NoError(t, err)
	var yahooID int64
	for _, source := range sources {
		if source.Code == "yahoo_finance" {
			yahooID = source.ID
		}
	}
	require.NotZero(t, yahooID)

	_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(0), yahooID, "", now)
	assert.ErrorContains(t, err, "provider yahoo_finance does not supply FX rates")

	_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(0), 0, "2026-06-01", now)
	assert.ErrorContains(t, err, "provider frankfurter does not supply historical FX rates")

	_, err = database.Exec(`UPDATE market_data_sources SET status = 'disabled' WHERE kind = 'provider'`)
	require.NoError(t, err)
	_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(0), 0, "", now)
	assert.ErrorContains(t, err, "no active FX provider is configured")
}

type latestOnlyFXProvider struct{ fakeFXProvider }

func (latestOnlyFXProvider) Capabilities() marketdata.ProviderCapabilities {
	return marketdata.ProviderCapabilities{FXRates: true}
}

// Sources are tried in name order, so an earlier source's ordinary "not today"
// or "not that date" must not hide a later source's failed save or outage. The
// real adapters answer here, because how they classify a response decides it.
func TestFXRefreshOrdinaryRefusalDoesNotHideALaterFailure(t *testing.T) {
	t.Parallel()
	const (
		exchangeRateAPITomorrow    = `{"result":"success","base_code":"USD","time_last_update_utc":"Sat, 13 Jun 2026 00:00:01 +0000","rates":{"GBP":0.8}}`
		exchangeRateAPIUnsupported = `{"result":"error","error-type":"unsupported-code"}`
		ecbRecentOnly              = `<Envelope><Cube><Cube time="2026-06-12"><Cube currency="USD" rate="1.1"/></Cube></Cube></Envelope>`
		frankfurterToday           = `[{"date":"2026-06-12","base":"USD","quote":"GBP","rate":0.8}]`
		frankfurterMalformed       = `[{"date":"12-06-2026","base":"USD","quote":"GBP","rate":0.8}]`
		outage                     = "provider frankfurter: market data request failed: 503"
	)
	for _, test := range []struct {
		name        string
		base, quote int64
		date        string
		earlier     string
		frankfurter string
		want        string
	}{
		{name: "future_date_then_failed_save", base: 1, quote: 3, earlier: exchangeRateAPITomorrow, frankfurter: frankfurterToday, want: "save USD/GBP rate from frankfurter: "},
		{name: "future_date_then_outage", base: 1, quote: 3, earlier: exchangeRateAPITomorrow, want: outage},
		{name: "future_date_then_malformed_date", base: 1, quote: 3, earlier: exchangeRateAPITomorrow, frankfurter: frankfurterMalformed, want: "provider frankfurter returned an invalid date for USD/GBP"},
		{name: "unsupported_code_then_outage", base: 1, quote: 3, earlier: exchangeRateAPIUnsupported, want: outage},
		{name: "date_outside_ecb_file_then_outage", base: 2, quote: 1, date: "2025-06-02", earlier: ecbRecentOnly, want: outage},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case !strings.HasPrefix(r.URL.Path, "/rates"):
					_, _ = w.Write([]byte(test.earlier))
				case test.frankfurter == "":
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					_, _ = w.Write([]byte(test.frankfurter))
				}
			}))
			defer server.Close()
			database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.DefaultRegistryAt(server.URL, ""))
			_, err := database.Exec(`CREATE TRIGGER reject_rate BEFORE INSERT ON price_observations BEGIN SELECT RAISE(ABORT, 'injected save failure'); END`)
			require.NoError(t, err)

			_, err = service.refreshFXTarget(context.Background(), 1, fxTargetForTest(t, database, test.base, test.quote), policyWithHops(0), 0, test.date, time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC))
			assert.ErrorContains(t, err, test.want)
		})
	}
}

// Where the ECB publishes no rate, Frankfurter's is an average across
// providers, so neither it nor a rate derived from it is an official fixing. The book here already has both series
// from when they were stored as fixings; a series keeps one quote type, so the
// average needs series of its own. It needs its own observation ID as well, or
// one kind blocks the other for the same pair and date.
func TestFXRefreshStoresAveragesApartFromOfficialFixings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("providers") == "ECB" {
			_, _ = fmt.Fprint(w, `[]`)
			return
		}
		switch r.URL.Query().Get("base") + "/" + r.URL.Query().Get("quotes") {
		case "USD/GBP":
			_, _ = fmt.Fprint(w, `[{"date":"2026-06-12","base":"USD","quote":"GBP","rate":0.8}]`)
		case "GBP/EUR":
			_, _ = fmt.Fprint(w, `[{"date":"2026-06-12","base":"GBP","quote":"EUR","rate":1.25}]`)
		default:
			_, _ = fmt.Fprint(w, `[]`)
		}
	}))
	defer server.Close()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.DefaultRegistryAt(server.URL, "", "", ""))
	sourceID := marketDataSourceIDByCode(t, database, "frankfurter")
	for _, existing := range []struct {
		quote               int64
		series, observation string
	}{{3, "FRANKFURTER:USD:GBP", "FRANKFURTER:2026-06-12:USD:GBP"}, {2, "DERIVED:1:2", ""}} {
		_, err := service.CreatePrice(ctx, PriceObservationInput{OwnerUserID: 1, BaseCommodityID: 1, QuoteCommodityID: existing.quote, SourceID: &sourceID,
			QuoteType: "official_fixing", AdjustmentBasis: "not_applicable", ProviderSeriesID: existing.series, ProviderObservationID: existing.observation, ValuationDate: "2026-06-12", PriceValue: 7, PriceScale: 1})
		require.NoError(t, err)
	}

	outcome, err := service.refreshFXTarget(ctx, 1, fxTargetForTest(t, database, 1, 2), policyWithHops(1), sourceID, "", time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.True(t, outcome.Observation.IsDerived)

	for _, quote := range []int64{3, 2} {
		prices, err := service.ListPrices(ctx, 1, quote, 10, false)
		require.NoError(t, err)
		quoteTypes := []string{}
		for _, price := range prices {
			quoteTypes = append(quoteTypes, price.QuoteType)
		}
		assert.ElementsMatch(t, []string{"spot_mid", "official_fixing"}, quoteTypes, "the average is stored beside the fixing")
	}
}

// An average can change during its day. The first one read is kept, so a
// figure does not move with the hour of the refresh.
func TestFXRefreshKeepsTheFirstAverageOfADay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var averages atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("providers") == "ECB" {
			_, _ = fmt.Fprint(w, `[]`)
			return
		}
		_, _ = fmt.Fprintf(w, `[{"date":"2026-06-12","base":"USD","quote":"RUB","rate":78.5%d}]`, averages.Add(1))
	}))
	defer server.Close()
	database, service := newPricingRefreshTestService(t, []string{"USD", "RUB"}, marketdata.DefaultRegistryAt(server.URL, "", "", ""))
	sourceID := marketDataSourceIDByCode(t, database, "frankfurter")
	for range 2 {
		outcome, err := service.refreshFXTarget(ctx, 1, fxTargetForTest(t, database, 1, 2), policyWithHops(0), sourceID, "", time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC))
		require.NoError(t, err)
		assert.Equal(t, int64(7851), outcome.Observation.PriceValue)
	}
	assert.Equal(t, int32(2), averages.Load(), "the second refresh read the changed average")
	prices, err := service.ListPrices(ctx, 1, 2, 10, false)
	require.NoError(t, err)
	require.Len(t, prices, 1)
	assert.Equal(t, "spot_mid", prices[0].QuoteType)
}
