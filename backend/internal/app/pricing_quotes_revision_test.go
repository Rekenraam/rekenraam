package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// https://github.com/Rekenraam/rekenraam/issues/355: a provider that revises a
// quote can go back to a value it returned before, for the same timestamp.

// answer makes the provider return a value and refreshes.
func (f *voidedQuoteFixture) answer(value int64) {
	f.t.Helper()
	f.value.Store(value)
	f.refresh()
}

// valued returns the price a valuation uses now.
func (f *voidedQuoteFixture) valued() db.PriceObservationRecord {
	f.t.Helper()
	selected, err := f.service.repository.ListLatestPriceObservationsForPairs(context.Background(), BookID, [][2]int64{{f.baseID, f.quoteID}},
		db.ObservationBoundary{AsOf: voidedQuoteDate, RecordedAt: f.now.Format(time.RFC3339)})
	require.NoError(f.t, err)
	require.Len(f.t, selected, 1)
	return selected[0]
}

func (f *voidedQuoteFixture) voidPrice(id int64) {
	f.t.Helper()
	_, err := f.service.VoidPrice(context.Background(), VoidPriceInput{OwnerUserID: 1, ObservationID: id, VoidReason: "rejected"})
	require.NoError(f.t, err)
}

func (f *voidedQuoteFixture) assertStored(price db.PriceObservationRecord) {
	f.t.Helper()
	runStatus, itemStatus, observationID := f.lastRun()
	assert.Equal(f.t, "succeeded", runStatus)
	assert.Equal(f.t, "succeeded", itemStatus)
	assert.Equal(f.t, price.ID, observationID)
}

func (f *voidedQuoteFixture) assertSkipped(price db.PriceObservationRecord) {
	f.t.Helper()
	runStatus, itemStatus, observationID := f.lastRun()
	assert.Equal(f.t, "succeeded", runStatus)
	assert.Equal(f.t, "skipped", itemStatus)
	assert.Equal(f.t, price.ID, observationID)
}

func TestQuoteRefreshFollowsAProviderBackToAnEarlierValue(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	// Both ways, twice: each change is relative to the value in use, not to
	// whether the value was ever seen.
	for i, value := range []int64{65001, 65000, 65001, 65000} {
		before := f.prices()
		f.answer(value)

		current := f.valued()
		assert.Equal(t, value, current.PriceValue)
		assert.Equal(t, before[0].ID, current.SupersedesObservationID.Int64)
		f.assertStored(current)
		after := f.prices()
		require.Len(t, after, i+2)
		assert.Equal(t, before, after[1:], "earlier rows stay as they were")

		for range 2 {
			f.refresh()
			f.assertSkipped(current)
		}
		assert.Len(t, f.prices(), i+2, "a repeated answer stores nothing")
	}
	assert.Equal(t, "ok", f.health().Status)
}

func TestQuoteRefreshDoesNotReturnToAVoidedEarlierValue(t *testing.T) {
	t.Parallel()
	t.Run("the first quote was voided", func(t *testing.T) {
		t.Parallel()
		f := newVoidedQuoteFixture(t)
		f.answer(65001)
		revision := f.valued()
		f.voidPrice(f.voided.ID)
		f.succeedAt = f.lastSuccessAt()

		f.answer(65000)

		f.assertRejected()
		assert.Len(t, f.prices(), 2)
		assert.Equal(t, revision.ID, f.valued().ID)
	})
	t.Run("the repeated quote was voided", func(t *testing.T) {
		t.Parallel()
		f := newVoidedQuoteFixture(t)
		f.answer(65001)
		revision := f.valued()
		f.answer(65000)
		f.voidPrice(f.valued().ID)
		assert.Equal(t, revision.ID, f.valued().ID)
		f.succeedAt = f.lastSuccessAt()

		f.refresh()

		f.assertRejected()
		assert.Len(t, f.prices(), 3)
	})
}

// A repeated value is one quote in several rows. Withdrawing it withdraws every
// row, or the next one would put the rejected number back in use.
func TestVoidingAQuoteWithdrawsEveryRowOfItsValue(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// pick chooses the row to void from the first, revised and repeated one.
		pick func(first, revision, repeated int64) int64
	}{
		{"through the repeated row", func(_, _, repeated int64) int64 { return repeated }},
		{"through the first row", func(first, _, _ int64) int64 { return first }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newVoidedQuoteFixture(t)
			ctx := context.Background()
			f.answer(65001)
			revision := f.valued()
			f.answer(65000)
			repeated := f.valued()
			f.voidPrice(revision.ID)
			require.Equal(t, repeated.ID, f.valued().ID, "voiding another value leaves this one alone")
			f.succeedAt = f.lastSuccessAt()

			root := tc.pick(f.voided.ID, revision.ID, repeated.ID)
			impact, err := f.service.PreviewPriceImpact(ctx, root)
			require.NoError(t, err)
			require.Len(t, impact.Prices, 2, "the review lists both rows")
			assert.Equal(t, root, impact.Prices[0].ID)
			result, err := f.service.VoidPrice(ctx, VoidPriceInput{OwnerUserID: 1, ObservationID: root, VoidReason: "wrong quote", ExpectedImpact: impact.Token})
			require.NoError(t, err)
			require.Len(t, result, 2)
			assert.Equal(t, "wrong quote", result[0].VoidReason)
			assert.Contains(t, result[1].VoidReason, "repeats voided observation")

			for _, price := range f.prices() {
				assert.True(t, price.VoidedAt.Valid, "row %d", price.ID)
			}
			f.refresh()
			f.assertRejected()
			assert.Len(t, f.prices(), 3)
		})
	}
}

func TestCorrectingARepeatedQuoteWithdrawsEveryRowOfItsValue(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.answer(65001)
	f.answer(65000)

	corrected := correctRate(t, f.service, toPriceObservation(f.valued()), "64000", 0)

	assert.Equal(t, corrected.ID, f.valued().ID)
	f.refresh()
	f.assertUsesOwnPrice(corrected.ID)
	for _, price := range f.prices() {
		assert.Equal(t, price.PriceValue == 65000, price.VoidedAt.Valid, "row %d", price.ID)
	}
}

// Voiding the revision puts the first quote back in use, so there is nothing
// to store when the provider agrees with it.
func TestQuoteRefreshKeepsTheFirstQuoteAfterItsRevisionIsVoided(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.answer(65001)
	revision := f.valued()
	f.voidPrice(revision.ID)

	f.answer(65000)

	assert.Equal(t, f.voided.ID, f.valued().ID)
	f.assertSkipped(f.valued())
	assert.Len(t, f.prices(), 2)

	f.succeedAt = f.lastSuccessAt()
	f.answer(65001)
	f.assertRejected()
	assert.Len(t, f.prices(), 2)
}

// A source's quotes of one date come from several moments. An answer for an
// older moment than the quote in use is out of date, whatever its value.
func TestQuoteRefreshKeepsANewerQuoteWhenAnOlderOneReturns(t *testing.T) {
	t.Parallel()
	const later = voidedQuoteStamp + 300
	for _, tc := range []struct {
		name  string
		value int64
		stamp int64
	}{
		{"a value it returned before", 65000, voidedQuoteStamp},
		{"the last value of that moment", 65001, voidedQuoteStamp},
		{"another revision of that moment", 65002, voidedQuoteStamp},
		{"a moment not seen before", 64000, voidedQuoteStamp - 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newVoidedQuoteFixture(t)
			f.answer(65001)
			f.stamp.Store(later)
			f.answer(66000)
			newest := f.valued()
			require.Equal(t, int64(66000), newest.PriceValue)

			f.stamp.Store(tc.stamp)
			f.answer(tc.value)
			f.assertSkipped(newest)
			assert.Equal(t, newest.ID, f.valued().ID)
			assert.Len(t, f.prices(), 3)

			f.stamp.Store(later)
			f.answer(66000)
			f.assertSkipped(newest)
			assert.Equal(t, newest.ID, f.valued().ID)

			// Without the newer quote the older moment counts again.
			f.voidPrice(newest.ID)
			f.stamp.Store(voidedQuoteStamp)
			f.answer(65000)
			assert.Equal(t, int64(65000), f.valued().PriceValue)
			f.assertStored(f.valued())
		})
	}
}

// A clock that was set back leaves the newest row with an earlier recording
// time than the one it replaced, and valuations go by that time.
func TestQuoteRefreshFollowsTheProviderAfterTheClockMovedBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		value        int64
		storedBehind int
	}{
		// The first quote is the only one of that value recorded by then.
		{"back to the first value", 65000, 2},
		{"a value recorded while the clock was behind", 65002, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newVoidedQuoteFixture(t)
			f.now = f.now.Add(10 * time.Minute)
			f.answer(65001)
			revisedAt := f.now
			f.now = f.now.Add(-10 * time.Minute)

			for range 3 {
				f.answer(tc.value)
				assert.Equal(t, tc.value, f.valued().PriceValue)
			}
			assert.Len(t, f.prices(), tc.storedBehind)

			f.now = revisedAt
			for range 3 {
				f.answer(tc.value)
				assert.Equal(t, tc.value, f.valued().PriceValue)
			}
			assert.Len(t, f.prices(), tc.storedBehind+1)
			assert.Equal(t, "ok", f.health().Status)
		})
	}
}

// The general price endpoint can file an own price under the provider's source.
// It is not the provider's quote in use, so it must not make a refresh store
// the same answer again and again.
func TestQuoteRefreshIgnoresAnOwnPriceUnderTheProvidersSource(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	own, err := f.service.CreatePrice(context.Background(), PriceObservationInput{
		OwnerUserID: 1, BaseCommodityID: f.baseID, QuoteCommodityID: f.quoteID, SourceID: &f.voided.SourceID.Int64, QuoteType: f.voided.QuoteType,
		IsManual: true, ValuationDate: voidedQuoteDate, PriceValue: 64000,
	})
	require.NoError(t, err)

	for range 2 {
		f.refresh()
		f.assertSkipped(f.voided)
	}
	assert.Len(t, f.prices(), 2)
	assert.Equal(t, own.ID, f.valued().ID)
}

// The owner can correct a wrong provider ID. The two coins are not updated at
// the same moment, so the right one's quote may be the older of the two and
// still has to replace the wrong one's.
func TestQuoteRefreshFollowsACorrectedProviderID(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	useCoin := func(id string) {
		_, err := f.invest.investmentSvc.UpdateInstrument(context.Background(), InvestmentInstrumentInput{
			OwnerUserID: 1, OriginType: "browser_api", InstrumentID: f.holding.ID, InstrumentType: "crypto", DisplayName: f.holding.DisplayName,
			QuantityScale: 24, PriceScale: 12, EffectiveFrom: voidedQuoteDate, QuoteIdentifiers: map[string]string{"coingecko_id": id},
		})
		require.NoError(t, err)
	}

	useCoin("wrapped-bitcoin")
	f.stamp.Store(voidedQuoteStamp - 60)
	f.answer(500)
	corrected := f.valued()
	assert.Equal(t, int64(500), corrected.PriceValue)
	f.assertStored(corrected)
	f.answer(500)
	f.assertSkipped(corrected)
	assert.Len(t, f.prices(), 2)

	// Within the corrected coin an older answer is still out of date.
	f.stamp.Store(voidedQuoteStamp - 120)
	f.answer(400)
	f.assertSkipped(corrected)

	// Going back to the first ID puts its stored quote in use again.
	useCoin("bitcoin")
	f.stamp.Store(voidedQuoteStamp)
	f.answer(65000)
	assert.Equal(t, int64(65000), f.valued().PriceValue)
	f.assertStored(f.valued())
}
