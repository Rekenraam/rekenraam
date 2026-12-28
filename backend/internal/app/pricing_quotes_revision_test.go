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
	t.Run("only the repeated quote was voided", func(t *testing.T) {
		t.Parallel()
		f := newVoidedQuoteFixture(t)
		f.answer(65001)
		f.answer(65000)
		repeated := f.valued()
		require.NotEqual(t, f.voided.ID, repeated.ID)
		f.voidPrice(repeated.ID)
		f.succeedAt = f.lastSuccessAt()

		f.refresh()

		f.assertRejected()
		assert.Len(t, f.prices(), 3)
	})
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
