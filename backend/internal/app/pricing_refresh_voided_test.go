package app

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

// https://github.com/Rekenraam/rekenraam/issues/324: the provider keeps
// returning a rate the owner voided. The refresh must neither report it as the
// current rate nor calculate another rate from it.

var voidedRefreshNow = time.Date(2026, 6, 12, 12, 0, 0, 0, time.UTC)

func voidRefreshedRate(t *testing.T, service *PricingService, observationID int64) {
	t.Helper()
	_, err := service.VoidPrice(context.Background(), VoidPriceInput{OwnerUserID: 1, ObservationID: observationID, VoidReason: "wrong rate"})
	require.NoError(t, err)
}

func liveRates(t *testing.T, service *PricingService, baseID, quoteID int64) []PriceObservation {
	t.Helper()
	rates, err := service.ListPrices(context.Background(), baseID, quoteID, 10, false)
	require.NoError(t, err)
	return rates
}

// correctRate replaces a rate with the owner's own, as the correction form does.
func correctRate(t *testing.T, service *PricingService, rate PriceObservation, value string, scale int) PriceObservation {
	t.Helper()
	ctx := context.Background()
	impact, err := service.PreviewPriceImpact(ctx, rate.ID)
	require.NoError(t, err)
	corrected, err := service.CorrectPrice(ctx, CorrectPriceInput{
		ManualPriceInput: ManualPriceInput{
			OwnerUserID: 1, BaseCommodityID: rate.BaseCommodityID, QuoteCommodityID: rate.QuoteCommodityID, ValuationDate: rate.ValuationDate,
			PriceValue: value, PriceScale: scale, BaseQuantityValue: "1", Reason: "corrected rate",
		},
		ObservationID: rate.ID, ExpectedImpact: impact.Token,
	})
	require.NoError(t, err)
	return corrected.Replacement
}

func countRates(t *testing.T, database *sql.DB) int {
	t.Helper()
	var count int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM price_observations`).Scan(&count))
	return count
}

func TestFXRefreshNeverUsesAVoidedRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{
			"USD/GBP": {value: 8000, scale: 4},
			"GBP/EUR": {value: 12500, scale: 4},
		},
	}))
	usdGBP, usdEUR := fxTargetForTest(t, database, 1, 3), fxTargetForTest(t, database, 1, 2)
	stored, err := service.refreshFXTarget(ctx, 1, usdGBP, policyWithHops(0), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	voidRefreshedRate(t, service, stored.Observation.ID)

	// The date has no usable rate, and the refresh says so. Repeating it
	// stores nothing either.
	const voided = "the USD/GBP rate from frankfurter for 2026-06-12 was voided, so the date has no usable rate"
	for range 2 {
		_, err = service.refreshFXTarget(ctx, 1, usdGBP, policyWithHops(0), 0, "", voidedRefreshNow)
		require.ErrorContains(t, err, voided)
	}
	assert.Equal(t, 1, countRates(t, database))
	assert.Empty(t, liveRates(t, service, 1, 3))

	// USD/EUR is only reachable through the voided USD/GBP rate.
	_, err = service.refreshFXTarget(ctx, 1, usdEUR, policyWithHops(1), 0, "", voidedRefreshNow)
	require.ErrorContains(t, err, "through other currencies: "+voided)
	assert.Empty(t, liveRates(t, service, 1, 2), "no rate may be calculated from a voided one")

	// A run records the failure where the owner sees it.
	run, err := service.RunRefresh(ctx, 1, 0, "manual")
	require.NoError(t, err)
	var status, itemError string
	require.NoError(t, database.QueryRow(`SELECT status, error FROM market_data_ingest_items WHERE run_id = ?
		AND json_extract(raw_json, '$.base_commodity_id') = 1 AND json_extract(raw_json, '$.quote_commodity_id') = 3`, run.ID).Scan(&status, &itemError))
	assert.Equal(t, "failed", status)
	assert.Contains(t, itemError, voided)
	assert.Empty(t, liveRates(t, service, 1, 3))
}

// A voided rate from the preferred source does not end the search: the next
// source's rate for the date is used.
func TestFXRefreshTriesTheNextSourceAfterAVoidedRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR"}, marketdata.NewRegistry(
		fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 9000, scale: 4}}},
		fakeFXProvider{code: "coingecko", rates: map[string]fakeFXRate{"USD/EUR": {value: 9100, scale: 4}}},
	))
	target, policy := fxTargetForTest(t, database, 1, 2), policyWithHops(0)
	preferred := marketDataSourceIDByCode(t, database, "frankfurter")
	policy.DefaultSourceID = &preferred
	first, err := service.refreshFXTarget(ctx, 1, target, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	require.Equal(t, preferred, first.SourceID)
	voidRefreshedRate(t, service, first.Observation.ID)

	second, err := service.refreshFXTarget(ctx, 1, target, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, marketDataSourceIDByCode(t, database, "coingecko"), second.SourceID)
	assert.Equal(t, int64(9100), second.Observation.PriceValue)

	// A refresh asked of the voided rate's own source has no other to try.
	_, err = service.refreshFXTarget(ctx, 1, target, policy, preferred, "", voidedRefreshNow)
	require.ErrorContains(t, err, "was voided, so the date has no usable rate")
}

// A withdrawn number must not come back by another route. The ECB source and
// Frankfurter publish the same ECB rate, and a chain through a third currency
// rebuilds it with rounding differences. These are whole runs with the shipped
// policy, which allows a calculation (PR 334 review).
func TestFXRefreshNeverBringsAVoidedRateBackByAnotherRoute(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		currencies []string
		providers  []marketdata.Provider
	}{
		{name: "same_publication_from_another_source", currencies: []string{"USD", "EUR"}, providers: []marketdata.Provider{
			fakeFXProvider{code: "ecb_euro_reference_rates", rates: map[string]fakeFXRate{"USD/EUR": {value: 11000, scale: 4}}},
			// The same number written with another scale.
			fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 11, scale: 1}}},
		}},
		{name: "calculated_from_the_same_source", currencies: []string{"USD", "EUR", "GBP"}, providers: []marketdata.Provider{
			fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{
				"USD/EUR": {value: 86453, scale: 5}, "USD/GBP": {value: 74613, scale: 5}, "GBP/EUR": {value: 11587, scale: 4},
			}},
		}},
		{name: "calculated_from_another_source", currencies: []string{"USD", "EUR", "GBP"}, providers: []marketdata.Provider{
			fakeFXProvider{code: "ecb_euro_reference_rates", rates: map[string]fakeFXRate{"USD/EUR": {value: 86453, scale: 5}}},
			fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{"USD/GBP": {value: 74613, scale: 5}, "GBP/EUR": {value: 11587, scale: 4}}},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			database, service := newPricingRefreshTestService(t, test.currencies, marketdata.NewRegistry(test.providers...))
			service.SetNowForTest(func() time.Time { return voidedRefreshNow })
			_, err := service.RunRefresh(ctx, 1, 0, "manual")
			require.NoError(t, err)
			rates := liveRates(t, service, 1, 2)
			require.Len(t, rates, 1)
			voidRefreshedRate(t, service, rates[0].ID)

			run, err := service.RunRefresh(ctx, 1, 0, "manual")
			require.NoError(t, err)
			assert.Empty(t, liveRates(t, service, 1, 2))
			var status, itemError string
			require.NoError(t, database.QueryRow(`SELECT status, error FROM market_data_ingest_items WHERE run_id = ?
				AND json_extract(raw_json, '$.base_commodity_id') = 1 AND json_extract(raw_json, '$.quote_commodity_id') = 2`, run.ID).Scan(&status, &itemError))
			assert.Equal(t, "failed", status)
			assert.Contains(t, itemError, "was voided, so the date has no usable rate")

			// A dated refresh, as background coverage makes it, does the same.
			_, err = service.refreshFXTarget(ctx, 1, fxTargetForTest(t, database, 1, 2), policyWithHops(1), 0, "2026-06-12", voidedRefreshNow)
			require.Error(t, err)
			assert.Empty(t, liveRates(t, service, 1, 2))
		})
	}
}

// Frankfurter has an ECB rate and an average, with separate IDs. Voiding one
// rules out the source for that date, not only that ID; the next day is normal.
func TestFXRefreshDoesNotAskAVoidedRatesSourceAgainForThatDate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR"}, marketdata.NewRegistry(
		fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 9000, scale: 4}}},
	))
	sourceID := marketDataSourceIDByCode(t, database, "frankfurter")
	average, err := service.CreatePrice(ctx, PriceObservationInput{OwnerUserID: 1, BaseCommodityID: 1, QuoteCommodityID: 2, SourceID: &sourceID,
		QuoteType: "spot_mid", ProviderObservationID: "FRANKFURTER:BLENDED:2026-06-12:USD:EUR", ValuationDate: "2026-06-12", PriceValue: 8999, PriceScale: 4})
	require.NoError(t, err)
	voidRefreshedRate(t, service, average.ID)

	target := fxTargetForTest(t, database, 1, 2)
	_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(0), 0, "", voidedRefreshNow)
	require.ErrorContains(t, err, "was voided, so the date has no usable rate")
	next, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(0), 0, "2026-06-13", voidedRefreshNow.AddDate(0, 0, 1))
	require.NoError(t, err)
	assert.Equal(t, "2026-06-13", next.Observation.ValuationDate)
}

// A rate voided only because its source was voided is not one the owner
// rejected: it is calculated again once the source has a usable rate.
func TestFXRefreshRecalculatesARateVoidedWithItsSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(
		fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{"USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}}},
		fakeFXProvider{code: "coingecko", rates: map[string]fakeFXRate{"USD/GBP": {value: 8100, scale: 4}}},
	))
	target, policy := fxTargetForTest(t, database, 1, 2), policyWithHops(1)
	preferred := marketDataSourceIDByCode(t, database, "frankfurter")
	policy.DefaultSourceID = &preferred
	_, err := service.refreshFXTarget(ctx, 1, target, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	voidRefreshedRate(t, service, liveRates(t, service, 1, 3)[0].ID)
	require.Empty(t, liveRates(t, service, 1, 2))

	outcome, err := service.refreshFXTarget(ctx, 1, target, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, int64(1_012_500_000_000), outcome.Observation.PriceValue, "0.81 from the other source times 1.25")
}

// Voiding only a calculated rate leaves its sources in use; calculating it
// again from the same sources must not report the voided one as current.
func TestFXRefreshDoesNotReturnAVoidedCalculatedRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{
			"USD/GBP": {value: 8000, scale: 4},
			"GBP/EUR": {value: 12500, scale: 4},
		},
	}))
	target := fxTargetForTest(t, database, 1, 2)
	derived, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	require.True(t, derived.Observation.IsDerived)
	voidRefreshedRate(t, service, derived.Observation.ID)

	_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
	require.ErrorContains(t, err, "through other currencies: the USD/EUR rate for 2026-06-12 was voided, and a calculated one does not replace it")
	assert.Empty(t, liveRates(t, service, 1, 2))
	assert.Equal(t, 3, countRates(t, database))
}

// A correction voids the provider's rate and puts the owner's in its place. The
// refresh keeps the owner's: it reports no failure, takes no other source's
// rate, and calculates from the correction, again after each new one.
func TestFXRefreshUsesTheOwnersCorrectionOfAVoidedRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(
		fakeFXProvider{code: "frankfurter", rates: map[string]fakeFXRate{"USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}}},
		fakeFXProvider{code: "coingecko", rates: map[string]fakeFXRate{"USD/GBP": {value: 8100, scale: 4}}},
	))
	usdGBP, usdEUR := fxTargetForTest(t, database, 1, 3), fxTargetForTest(t, database, 1, 2)
	policy := policyWithHops(1)
	preferred := marketDataSourceIDByCode(t, database, "frankfurter")
	policy.DefaultSourceID = &preferred
	outcome, err := service.refreshFXTarget(ctx, 1, usdGBP, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	current := outcome.Observation

	for _, correction := range []struct{ entered, calculated int64 }{{5, 625_000_000_000}, {6, 750_000_000_000}} {
		current = correctRate(t, service, current, fmt.Sprint(correction.entered), 1)

		for range 2 {
			outcome, err = service.refreshFXTarget(ctx, 1, usdGBP, policy, 0, "", voidedRefreshNow)
			require.NoError(t, err)
			assert.True(t, outcome.Skipped)
			assert.Equal(t, current.ID, outcome.Observation.ID)

			derived, err := service.refreshFXTarget(ctx, 1, usdEUR, policy, 0, "", voidedRefreshNow)
			require.NoError(t, err)
			assert.Equal(t, correction.calculated, derived.Observation.PriceValue)
		}
		assert.Len(t, liveRates(t, service, 1, 3), 1, "no other source's rate joins the correction")
		assert.Len(t, liveRates(t, service, 1, 2), 1, "one rate calculated from the current correction")
	}
}

// The correction holds when its original source no longer answers: another
// source's rate is not stored beside it or used for a calculation.
func TestFXRefreshKeepsACorrectionWhenItsSourceStopsAnswering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	preferredRates := map[string]fakeFXRate{"USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}}
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(
		fakeFXProvider{code: "frankfurter", rates: preferredRates},
		fakeFXProvider{code: "coingecko", rates: map[string]fakeFXRate{"USD/GBP": {value: 8100, scale: 4}}},
	))
	policy, preferred := policyWithHops(1), marketDataSourceIDByCode(t, database, "frankfurter")
	policy.DefaultSourceID = &preferred
	usdGBP := fxTargetForTest(t, database, 1, 3)
	stored, err := service.refreshFXTarget(ctx, 1, usdGBP, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	correction := correctRate(t, service, stored.Observation, "5", 1)
	delete(preferredRates, "USD/GBP")

	outcome, err := service.refreshFXTarget(ctx, 1, usdGBP, policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, correction.ID, outcome.Observation.ID)
	assert.Len(t, liveRates(t, service, 1, 3), 1)
	derived, err := service.refreshFXTarget(ctx, 1, fxTargetForTest(t, database, 1, 2), policy, 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, int64(625_000_000_000), derived.Observation.PriceValue)
}

// The owner sees a wrong calculated rate, voids it, and only then finds and
// corrects the source rate behind it. The new calculation is not the rejected
// one, so it is stored. Voiding that one as well rejects what it was built on:
// another second leg does not bring it back.
func TestFXRefreshCalculatesFromACorrectionMadeAfterAVoid(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	preferredRates := map[string]fakeFXRate{"USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}}
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(
		fakeFXProvider{code: "frankfurter", rates: preferredRates},
		fakeFXProvider{code: "coingecko", rates: map[string]fakeFXRate{"GBP/EUR": {value: 12501, scale: 4}}},
	))
	target, policy := fxTargetForTest(t, database, 1, 2), policyWithHops(1)
	preferred := marketDataSourceIDByCode(t, database, "frankfurter")
	policy.DefaultSourceID = &preferred
	refresh := func() (fxRefreshOutcome, error) {
		return service.refreshFXTarget(ctx, 1, target, policy, 0, "", voidedRefreshNow)
	}
	wrong, err := refresh()
	require.NoError(t, err)
	voidRefreshedRate(t, service, wrong.Observation.ID)
	_, err = refresh()
	require.ErrorContains(t, err, "a calculated one does not replace it")

	correction := correctRate(t, service, liveRates(t, service, 1, 3)[0], "5", 1)
	for range 2 {
		outcome, err := refresh()
		require.NoError(t, err)
		assert.Equal(t, int64(625_000_000_000), outcome.Observation.PriceValue)
	}
	require.Len(t, liveRates(t, service, 1, 2), 1)

	voidRefreshedRate(t, service, liveRates(t, service, 1, 2)[0].ID)
	delete(preferredRates, "GBP/EUR")
	_, err = refresh()
	require.ErrorContains(t, err, "a calculated one does not replace it")
	assert.Empty(t, liveRates(t, service, 1, 2))

	// Correcting it to a value that gives the first rejected number again (0.8 x
	// 1.25) stores nothing; another correction is a new start.
	preferredRates["GBP/EUR"] = fakeFXRate{value: 12500, scale: 4}
	correction = correctRate(t, service, correction, "8", 1)
	_, err = refresh()
	require.ErrorContains(t, err, "a calculated one does not replace it")
	correctRate(t, service, correction, "6", 1)
	outcome, err := refresh()
	require.NoError(t, err)
	assert.Equal(t, int64(750_000_000_000), outcome.Observation.PriceValue)
}

// The same holds after voiding a published rate: a calculation from the owner's
// correction may replace it, though the withdrawn rate's source has a leg in it.
func TestFXRefreshCalculatesFromACorrectionAfterAVoidedPublishedRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 9000, scale: 4}, "USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}},
	}))
	usdEUR := fxTargetForTest(t, database, 1, 2)
	for _, target := range []fxRefreshTarget{usdEUR, fxTargetForTest(t, database, 1, 3)} {
		_, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(0), 0, "", voidedRefreshNow)
		require.NoError(t, err)
	}
	voidRefreshedRate(t, service, liveRates(t, service, 1, 2)[0].ID)
	correctRate(t, service, liveRates(t, service, 1, 3)[0], "5", 1)

	outcome, err := service.refreshFXTarget(ctx, 1, usdEUR, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, int64(625_000_000_000), outcome.Observation.PriceValue)
}

// The other currencies in the book do not decide whether a correction is used.
// CHF sorts before GBP, so the refresh first finds the route through CHF, which
// uses provider rates alone and is refused (PR 334 review).
func TestFXRefreshTriesTheNextRouteAfterARefusedOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP", "CHF"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{
			"USD/EUR": {value: 9000, scale: 4}, "USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4},
			"USD/CHF": {value: 9000, scale: 4}, "CHF/EUR": {value: 10001, scale: 4},
		},
	}))
	service.SetNowForTest(func() time.Time { return voidedRefreshNow })
	_, err := service.RunRefresh(ctx, 1, 0, "manual")
	require.NoError(t, err)
	voidRefreshedRate(t, service, liveRates(t, service, 1, 2)[0].ID)
	target := fxTargetForTest(t, database, 1, 2)
	for _, hops := range []int{1, 3} {
		_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(hops), 0, "", voidedRefreshNow)
		require.ErrorContains(t, err, "a calculated one does not replace it", "every route uses provider rates alone")
		assert.Empty(t, liveRates(t, service, 1, 2))
	}

	correctRate(t, service, liveRates(t, service, 1, 3)[0], "5", 1)
	for range 2 {
		_, err = service.RunRefresh(ctx, 1, 0, "manual")
		require.NoError(t, err)
		rates := liveRates(t, service, 1, 2)
		require.Len(t, rates, 1)
		assert.Equal(t, int64(625_000_000_000), rates[0].PriceValue)
	}
}

// A calculated rate has the date of its oldest leg. One leg from the day before
// must not carry the rejected number past the check for the voided day: it would
// also replace the good rate of that other day (PR 334 review). BGN sorts before
// GBP and XCD after it, so the lagging route is found first or after a refusal.
func TestFXRefreshNeverStoresAVoidedRateUnderAnOlderLegsDate(t *testing.T) {
	t.Parallel()
	for _, lagging := range []string{"BGN", "XCD"} {
		t.Run(lagging, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			rates := map[string]fakeFXRate{
				"USD/EUR": {value: 9000, scale: 4, publishedAt: "2026-06-11T00:00:00Z"},
			}
			database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP", lagging},
				marketdata.NewRegistry(fakeFXProvider{code: "frankfurter", rates: rates}))
			service.SetNowForTest(func() time.Time { return voidedRefreshNow })
			target := fxTargetForTest(t, database, 1, 2)
			_, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
			require.NoError(t, err)

			rates["USD/EUR"] = fakeFXRate{value: 9500, scale: 4}
			rates["USD/GBP"] = fakeFXRate{value: 8000, scale: 4}
			rates["GBP/EUR"] = fakeFXRate{value: 11875, scale: 4}
			rates["USD/"+lagging] = fakeFXRate{value: 20000, scale: 4, publishedAt: "2026-06-11T00:00:00Z"}
			rates[lagging+"/EUR"] = fakeFXRate{value: 4750, scale: 4}
			rejected, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
			require.NoError(t, err)
			voidRefreshedRate(t, service, rejected.Observation.ID)

			for range 2 {
				_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
				require.ErrorContains(t, err, "the USD/EUR rate for 2026-06-12 was voided, and a calculated one does not replace it")
			}
			live := liveRates(t, service, 1, 2)
			require.Len(t, live, 1, "only the published rate of the day before stays")
			assert.Equal(t, "2026-06-11", live[0].ValuationDate)
			assert.Equal(t, int64(9000), live[0].PriceValue)

			// The owner's own rate for the voided day answers the refresh, also
			// when only the lagging route is left and the day before has one too.
			entered, err := service.CreateManualPrice(ctx, ManualPriceInput{
				OwnerUserID: 1, BaseCommodityID: 1, QuoteCommodityID: 2, ValuationDate: "2026-06-12",
				PriceValue: "91", PriceScale: 2, BaseQuantityValue: "1", Reason: "right rate",
			})
			require.NoError(t, err)
			correctRate(t, service, live[0], "89", 2)
			delete(rates, "USD/EUR")
			delete(rates, "GBP/EUR")
			outcome, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
			require.NoError(t, err)
			assert.Equal(t, entered.ID, outcome.Observation.ID)
		})
	}
}

// A calculation takes nothing from the voided day when no leg is from that day,
// so a void between the dates of its legs does not refuse it.
func TestFXRefreshCalculatesAcrossAVoidedDayItDoesNotUse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rates := map[string]fakeFXRate{"USD/EUR": {value: 9500, scale: 4, publishedAt: "2026-06-11T00:00:00Z"}}
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"},
		marketdata.NewRegistry(fakeFXProvider{code: "frankfurter", rates: rates}))
	target := fxTargetForTest(t, database, 1, 2)
	rejected, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(0), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	voidRefreshedRate(t, service, rejected.Observation.ID)

	delete(rates, "USD/EUR")
	rates["USD/GBP"] = fakeFXRate{value: 8000, scale: 4, publishedAt: "2026-06-10T00:00:00Z"}
	rates["GBP/EUR"] = fakeFXRate{value: 11000, scale: 4}
	outcome, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, "2026-06-10", outcome.Observation.ValuationDate)
	assert.Equal(t, int64(880_000_000_000), outcome.Observation.PriceValue)
}

// Voiding an entry of the owner's own says nothing about the provider's rate,
// even when both are the same number.
func TestFXRefreshStoresAProviderRateAfterTheOwnersEntryIsVoided(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{"USD/EUR": {value: 9000, scale: 4}},
	}))
	entered, err := service.CreateManualPrice(ctx, ManualPriceInput{
		OwnerUserID: 1, BaseCommodityID: 1, QuoteCommodityID: 2, ValuationDate: "2026-06-12",
		PriceValue: "9", PriceScale: 1, BaseQuantityValue: "1", Reason: "entered twice",
	})
	require.NoError(t, err)
	voidRefreshedRate(t, service, entered.ID)

	outcome, err := service.refreshFXTarget(ctx, 1, fxTargetForTest(t, database, 1, 2), policyWithHops(0), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, int64(9000), outcome.Observation.PriceValue)
	assert.False(t, outcome.Skipped)
}

// Voiding a calculated rate rejects that calculation, not the source it used:
// a rate the source publishes for the pair itself may replace it.
func TestFXRefreshTakesAPublishedRateAfterAVoidedCalculatedOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rates := map[string]fakeFXRate{"USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}}
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{code: "frankfurter", rates: rates}))
	target := fxTargetForTest(t, database, 1, 2)
	derived, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	voidRefreshedRate(t, service, derived.Observation.ID)

	rates["USD/EUR"] = fakeFXRate{value: 1, scale: 0}
	_, err = service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
	require.ErrorContains(t, err, "repeats a voided rate", "1.00 is the calculated number that was voided")
	rates["USD/EUR"] = fakeFXRate{value: 9000, scale: 4}
	published, err := service.refreshFXTarget(ctx, 1, target, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, int64(9000), published.Observation.PriceValue)
	assert.False(t, published.Observation.IsDerived)
}

// Background coverage treats a voided date like any other date without a rate:
// a failed item and bounded retries. A rate entered by hand ends them.
func TestFXCoverageReportsAVoidedDateUntilARateIsEntered(t *testing.T) {
	t.Parallel()
	for _, entered := range []bool{false, true} {
		t.Run(fmt.Sprintf("entered_by_hand_%t", entered), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := newFXProgressFixture(t, []string{"USD", "EUR"}, "2026-06-10", func(w http.ResponseWriter, r *http.Request) {
				writeFXProgressRate(w, r, r.URL.Query().Get("date"))
			})
			f.drain(t, false)
			var voidedID int64
			require.NoError(t, f.database.QueryRow(`SELECT id FROM price_observations WHERE base_commodity_id = 2 AND quote_commodity_id = 1 AND valuation_date = '2026-06-10'`).Scan(&voidedID))
			voidRefreshedRate(t, f.service, voidedID)
			before := countRates(t, f.database)

			f.enqueue(t, "2026-06-10")
			f.drain(t, false)
			pending, err := f.service.repository.ListBackgroundWorkByStatus(ctx, BookID, fxCoverageWorkKind, "pending", 10)
			require.NoError(t, err)
			require.Len(t, pending, 1, "the voided date is retried on its own")
			var failed int
			require.NoError(t, f.database.QueryRow(`SELECT count(*) FROM market_data_ingest_items WHERE status = 'failed' AND error LIKE '%on 2026-06-10%was voided, so the date has no usable rate%'`).Scan(&failed))
			assert.Equal(t, 1, failed)

			if entered {
				_, err = f.service.CreatePrice(ctx, PriceObservationInput{
					OwnerUserID: 1, BaseCommodityID: 2, QuoteCommodityID: 1, QuoteType: "manual",
					PriceValue: 11, PriceScale: 1, ValuationDate: "2026-06-10", IsManual: true, MetadataJSON: `{}`,
				})
				require.NoError(t, err)
				before++
			}
			for range maxFXCoverageAttempts {
				f.now = f.now.Add(24 * time.Hour)
				f.drain(t, false)
			}
			given, err := f.service.FailedBackgroundWork(ctx)
			require.NoError(t, err)
			if entered {
				assert.Empty(t, given)
			} else {
				require.Len(t, given, 1)
				assert.Equal(t, maxFXCoverageAttempts, given[0].Attempts)
				assert.Contains(t, given[0].LastError, "was voided")
			}
			assert.Equal(t, before, countRates(t, f.database))
		})
	}
}

// The owner can void a source while a refresh is calculating from it. The
// insert refuses it, because the void has already run and would not reach the
// new rate.
func TestFXCalculationRefusesASourceVoidedMeanwhile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{
			"USD/GBP": {value: 8000, scale: 4},
			"GBP/EUR": {value: 12500, scale: 4},
		},
	}))
	var legs []fxPathLeg
	for _, pair := range [][2]int64{{1, 3}, {3, 2}} {
		target := fxTargetForTest(t, database, pair[0], pair[1])
		outcome, err := service.fetchAndStoreDirectFX(ctx, 1, target, policyWithHops(0), 0, "", voidedRefreshNow)
		require.NoError(t, err)
		legs = append(legs, fxPathLeg{Target: target, Observation: outcome.Observation, SourceID: outcome.SourceID})
	}
	voidRefreshedRate(t, service, legs[0].Observation.ID)

	_, _, err := service.storeDerivedFXObservation(ctx, 1, fxTargetForTest(t, database, 1, 2), legs, legs[0].SourceID, voidedRefreshNow)
	require.ErrorIs(t, err, db.ErrPriceDerivationSourceVoided)
	assert.Empty(t, liveRates(t, service, 1, 2))

	// The same rule holds for a calculated price sent through the API.
	_, err = service.CreatePrice(ctx, PriceObservationInput{
		OwnerUserID: 1, BaseCommodityID: 1, QuoteCommodityID: 2, QuoteType: "manual", PriceValue: 1, IsDerived: true,
		ValuationDate: "2026-06-12", MetadataJSON: `{}`, DerivationJSON: fmt.Sprintf(`{"legs":[{"observation_id":%d}]}`, legs[0].Observation.ID),
	})
	require.ErrorAs(t, err, &ValidationError{})
	assert.ErrorContains(t, err, "voided")
}

// Valuations rank a valuation override with the owner's own rates, so the
// refresh treats one that way too: it takes a voided rate's place, a rate may
// be calculated from it, and voiding it does not rule out a provider's rate.
func TestFXRefreshTreatsAValuationOverrideAsTheOwnersRate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, service := newPricingRefreshTestService(t, []string{"USD", "EUR", "GBP"}, marketdata.NewRegistry(fakeFXProvider{
		code: "frankfurter", rates: map[string]fakeFXRate{"USD/GBP": {value: 8000, scale: 4}, "GBP/EUR": {value: 12500, scale: 4}},
	}))
	override := func(quoteID, value int64) PriceObservation {
		rate, err := service.CreatePrice(ctx, PriceObservationInput{
			OwnerUserID: 1, BaseCommodityID: 1, QuoteCommodityID: quoteID, QuoteType: "valuation_override",
			ValuationDate: "2026-06-12", PriceValue: value, PriceScale: 4,
		})
		require.NoError(t, err)
		return rate
	}
	// Voiding the owner's entry leaves the provider's equal rate usable.
	voidRefreshedRate(t, service, override(3, 8000).ID)
	usdGBP, usdEUR := fxTargetForTest(t, database, 1, 3), fxTargetForTest(t, database, 1, 2)
	published, err := service.refreshFXTarget(ctx, 1, usdGBP, policyWithHops(0), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	require.False(t, published.Skipped)
	calculated, err := service.refreshFXTarget(ctx, 1, usdEUR, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	voidRefreshedRate(t, service, calculated.Observation.ID)
	voidRefreshedRate(t, service, published.Observation.ID)

	own := override(3, 5000)
	outcome, err := service.refreshFXTarget(ctx, 1, usdGBP, policyWithHops(0), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, own.ID, outcome.Observation.ID)
	outcome, err = service.refreshFXTarget(ctx, 1, usdEUR, policyWithHops(1), 0, "", voidedRefreshNow)
	require.NoError(t, err)
	assert.Equal(t, int64(625_000_000_000), outcome.Observation.PriceValue)
}
