package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

// #270: a failed FX refresh must report the reason that explains it. Every
// seeded source stays active, as in a new installation: the last one tried
// (Yahoo Finance) has no FX rates, and its reason used to replace all others.
func TestFXRefreshReportsTheReasonThatExplainsTheFailure(t *testing.T) {
	t.Parallel()
	const (
		noRate   = "provider frankfurter returned no USD/GBP rate"
		badDate  = "provider frankfurter returned an invalid or future date for USD/GBP"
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
		{name: "future_date", rates: map[string]fakeFXRate{"USD/GBP": {value: 8, scale: 1, publishedAt: "2026-06-13T00:00:00Z"}}, wants: []string{badDate}},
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
				(SELECT error FROM market_data_ingest_items WHERE run_id = ? AND error LIKE '%USD/GBP%' LIMIT 1),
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
