package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

const (
	voidedQuoteDate = "2026-06-12"
	// voidedQuoteStamp is noon UTC on that date.
	voidedQuoteStamp = 1781265600
)

// voidedQuoteFixture is a crypto holding whose provider keeps returning the
// quote the owner has just voided, with the same timestamp and value.
type voidedQuoteFixture struct {
	t         *testing.T
	database  *sql.DB
	service   *PricingService
	invest    *investTestFixture
	holding   InvestmentInstrument
	baseID    int64
	quoteID   int64
	now       time.Time
	value     atomic.Int64
	stamp     atomic.Int64
	voided    db.PriceObservationRecord
	succeeded PricingSourceHealth
	succeedAt string
}

func newVoidedQuoteFixture(t *testing.T) *voidedQuoteFixture {
	t.Helper()
	ctx := context.Background()
	invest := newInvestTestFixture(t)
	instrument, _ := cryptoTestHolding(t, invest)
	f := &voidedQuoteFixture{t: t, database: invest.database, invest: invest, holding: instrument, baseID: instrument.CommodityID, quoteID: invest.eurCommodityID, now: time.Date(2026, 6, 12, 12, 10, 0, 0, time.UTC)}
	f.value.Store(65000)
	f.stamp.Store(voidedQuoteStamp)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{%q:{"eur":%d,"last_updated_at":%d}}`, r.URL.Query().Get("ids"), f.value.Load(), f.stamp.Load())
	}))
	t.Cleanup(server.Close)
	f.service = NewPricingService(db.NewPricingRepository(invest.database), marketdata.NewRegistry(marketdata.NewCoinGeckoProvider(server.Client(), server.URL, "secret")))
	f.service.SetNowForTest(func() time.Time { return f.now })
	var sourceID int64
	require.NoError(t, invest.database.QueryRow(`SELECT id FROM market_data_sources WHERE code='coingecko'`).Scan(&sourceID))
	_, err := f.service.SaveSourceAssignment(ctx, PricingSourceAssignmentInput{OwnerUserID: 1, CommodityID: f.baseID, QuoteCommodityID: f.quoteID, SourceID: sourceID, EffectiveFrom: "2020-01-01"})
	require.NoError(t, err)

	f.refresh()
	f.succeeded = f.health()
	require.Equal(t, "ok", f.succeeded.Status)
	require.Equal(t, voidedQuoteDate, f.succeeded.LastSuccessDate)
	f.succeedAt = f.lastSuccessAt()
	stored := f.prices()
	require.Len(t, stored, 1)
	f.voided = stored[0]
	return f
}

// refresh runs one queued refresh through the worker a minute later.
func (f *voidedQuoteFixture) refresh() {
	f.t.Helper()
	ctx := context.Background()
	f.now = f.now.Add(time.Minute)
	queued, err := f.service.QueueQuoteRefresh(ctx, 1)
	require.NoError(f.t, err)
	require.Equal(f.t, 1, queued)
	f.service.runDueQuoteRefresh(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), "worker")
}

func (f *voidedQuoteFixture) void() {
	f.t.Helper()
	_, err := f.service.VoidPrice(context.Background(), VoidPriceInput{OwnerUserID: 1, ObservationID: f.voided.ID, VoidReason: "owner rejected this quote"})
	require.NoError(f.t, err)
}

func (f *voidedQuoteFixture) health() PricingSourceHealth {
	f.t.Helper()
	health, err := f.service.SourceHealth(context.Background())
	require.NoError(f.t, err)
	require.Len(f.t, health, 1)
	return health[0]
}

func (f *voidedQuoteFixture) lastSuccessAt() string {
	f.t.Helper()
	var at string
	require.NoError(f.t, f.database.QueryRow(`SELECT last_success_at FROM pricing_refresh_state`).Scan(&at))
	return at
}

func (f *voidedQuoteFixture) prices() []db.PriceObservationRecord {
	f.t.Helper()
	stored, err := f.service.repository.ListPriceObservations(context.Background(), BookID, f.baseID, f.quoteID, 100, true)
	require.NoError(f.t, err)
	return stored
}

// lastRun returns the newest run's status and its item's status and price.
func (f *voidedQuoteFixture) lastRun() (runStatus, itemStatus string, observationID int64) {
	f.t.Helper()
	require.NoError(f.t, f.database.QueryRow(`SELECT r.status, i.status, coalesce(i.local_ref_id, 0)
 FROM market_data_ingest_runs r JOIN market_data_ingest_items i ON i.run_id=r.id ORDER BY r.id DESC LIMIT 1`).Scan(&runStatus, &itemStatus, &observationID))
	return runStatus, itemStatus, observationID
}

func (f *voidedQuoteFixture) assertRejected() {
	f.t.Helper()
	runStatus, itemStatus, _ := f.lastRun()
	assert.Equal(f.t, "failed", runStatus)
	assert.Equal(f.t, "failed", itemStatus)
	health := f.health()
	assert.Equal(f.t, "error", health.Status)
	assert.Contains(f.t, health.LastError, "CRYPTO-BTC/EUR")
	assert.Contains(f.t, health.LastError, voidedQuoteDate)
	assert.Contains(f.t, health.LastError, "voided")
	assert.Equal(f.t, f.succeeded.LastSuccessDate, health.LastSuccessDate)
	assert.Equal(f.t, f.succeedAt, f.lastSuccessAt())
}

func (f *voidedQuoteFixture) assertUsesOwnPrice(priceID int64) {
	f.t.Helper()
	runStatus, itemStatus, observationID := f.lastRun()
	assert.Equal(f.t, "succeeded", runStatus)
	assert.Equal(f.t, "skipped", itemStatus)
	assert.Equal(f.t, priceID, observationID)
	health := f.health()
	assert.Equal(f.t, "ok", health.Status)
	assert.Empty(f.t, health.LastError)
}

func (f *voidedQuoteFixture) enterOwnPrice(basis string) PriceObservation {
	f.t.Helper()
	price, err := f.service.CreateManualPrice(context.Background(), ManualPriceInput{
		OwnerUserID: 1, BaseCommodityID: f.baseID, QuoteCommodityID: f.quoteID, ValuationDate: voidedQuoteDate,
		PriceValue: "64000", BaseQuantityValue: "1", AdjustmentBasis: basis, Reason: "own price",
	})
	require.NoError(f.t, err)
	return price
}

func TestQuoteRefreshReportsAVoidedQuoteAsFailed(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.void()

	for range 3 {
		f.refresh()
		f.assertRejected()
	}

	assert.Len(t, f.prices(), 1, "an identical voided quote is not stored again")
	// Another attempt gets the same answer, and a failed item per refresh
	// would stay listed after the provider has moved on.
	for _, status := range []string{"pending", "running", "failed"} {
		items, err := f.service.repository.ListBackgroundWorkByStatus(context.Background(), BookID, quoteRefreshWorkKind, status, 50)
		require.NoError(t, err)
		assert.Empty(t, items, status)
	}
}

func TestQuoteRefreshAcceptsTheOwnersCorrectionOfAVoidedQuote(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	ctx := context.Background()
	impact, err := f.service.PreviewPriceImpact(ctx, f.voided.ID)
	require.NoError(t, err)
	corrected, err := f.service.CorrectPrice(ctx, CorrectPriceInput{
		ManualPriceInput: ManualPriceInput{OwnerUserID: 1, ValuationDate: voidedQuoteDate, PriceValue: "64000", BaseQuantityValue: "1", Reason: "wrong quote"},
		ObservationID:    f.voided.ID, ExpectedImpact: impact.Token,
	})
	require.NoError(t, err)

	f.refresh()

	f.assertUsesOwnPrice(corrected.Replacement.ID)
	assert.Len(t, f.prices(), 2)
}

func TestQuoteRefreshClearsAVoidedQuoteErrorOnceTheOwnerEntersAPrice(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.void()
	f.refresh()
	f.assertRejected()

	own := f.enterOwnPrice("raw")
	f.refresh()

	f.assertUsesOwnPrice(own.ID)
	assert.Len(t, f.prices(), 2)
}

// A total-return price values only a returns benchmark, so the holding still
// has no price for the date.
func TestQuoteRefreshDoesNotAcceptATotalReturnPriceForAVoidedQuote(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.void()
	own := f.enterOwnPrice("raw")
	f.enterOwnPrice("total_return")

	f.refresh()
	f.assertUsesOwnPrice(own.ID)
	f.succeedAt = f.lastSuccessAt()

	_, err := f.service.VoidPrice(context.Background(), VoidPriceInput{OwnerUserID: 1, ObservationID: own.ID, VoidReason: "entered by mistake"})
	require.NoError(t, err)
	f.refresh()
	f.assertRejected()
}

func TestQuoteRefreshStoresANewValueAfterAVoidedQuote(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.void()
	f.refresh()
	f.assertRejected()

	f.value.Store(65100)
	f.refresh()

	runStatus, itemStatus, observationID := f.lastRun()
	assert.Equal(t, "succeeded", runStatus)
	assert.Equal(t, "succeeded", itemStatus)
	assert.Equal(t, "ok", f.health().Status)
	stored := f.prices()
	require.Len(t, stored, 2)
	assert.Equal(t, observationID, stored[0].ID)
	assert.Equal(t, int64(65100), stored[0].PriceValue)
	assert.False(t, stored[0].VoidedAt.Valid)
}

// Completing the work relies on the recorded failure, so a voided quote whose
// failure could not be recorded is tried again.
func TestQuoteRefreshRetriesWhenAVoidedQuotesFailureIsNotRecorded(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"market_data_ingest_items", "pricing_refresh_state"} {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			f := newVoidedQuoteFixture(t)
			ctx := context.Background()
			f.void()
			_, err := f.database.Exec(fmt.Sprintf(`CREATE TRIGGER reject_refresh_write BEFORE INSERT ON %s BEGIN SELECT RAISE(ABORT, 'injected write failure'); END`, table))
			require.NoError(t, err)

			f.refresh()

			items, err := f.service.repository.ListBackgroundWorkByStatus(ctx, BookID, quoteRefreshWorkKind, "pending", 50)
			require.NoError(t, err)
			require.Len(t, items, 1)
			assert.Contains(t, items[0].LastError.String, "injected write failure")

			_, err = f.database.Exec(`DROP TRIGGER reject_refresh_write`)
			require.NoError(t, err)
			f.now = f.now.Add(time.Hour)
			f.service.runDueQuoteRefresh(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), "worker")
			f.assertRejected()
		})
	}
}

func TestQuoteRefreshAcceptsOnlyAnOwnPriceThatCanValueTheHolding(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.void()
	for _, tc := range []struct {
		quoteType, basis string
		manual, accepted bool
	}{
		{"manual", "raw", true, true},
		{"valuation_override", "raw", false, true},
		{"manual", "split_adjusted", true, false},
		{"manual", "dividend_adjusted", true, false},
		{"manual", "not_applicable", true, false},
		{"bid", "raw", true, false},
		// Usable, but another source's price rather than the owner's own.
		{"close", "raw", false, false},
	} {
		name := fmt.Sprintf("%s %s manual=%t", tc.quoteType, tc.basis, tc.manual)
		own, err := f.service.CreatePrice(context.Background(), PriceObservationInput{
			OwnerUserID: 1, BaseCommodityID: f.baseID, QuoteCommodityID: f.quoteID, QuoteType: tc.quoteType, AdjustmentBasis: tc.basis,
			IsManual: tc.manual, ValuationDate: voidedQuoteDate, PriceValue: 64000,
		})
		require.NoError(t, err, name)
		f.refresh()
		runStatus, _, observationID := f.lastRun()
		if tc.accepted {
			assert.Equal(t, "succeeded", runStatus, name)
			assert.Equal(t, own.ID, observationID, name)
		} else {
			assert.Equal(t, "failed", runStatus, name)
			assert.Equal(t, "error", f.health().Status, name)
		}
		_, err = f.service.VoidPrice(context.Background(), VoidPriceInput{OwnerUserID: 1, ObservationID: own.ID, VoidReason: "next case"})
		require.NoError(t, err, name)
	}
}

// Whether a price of the owner's own is usable has one answer. This compares
// the lookup with the valuation's selection for every quote type and basis.
func TestOwnerPriceOnDateFollowsTheValuationRule(t *testing.T) {
	t.Parallel()
	f := newVoidedQuoteFixture(t)
	f.void()
	ctx := context.Background()
	result, err := f.database.Exec(`INSERT INTO commodities(book_id,code,kind,is_builtin,created_at,created_by_user_id) VALUES(1,'XTS','currency',0,'2026-01-01T00:00:00Z',1)`)
	require.NoError(t, err)
	currencyID, err := result.LastInsertId()
	require.NoError(t, err)

	for base, baseID := range map[string]int64{"crypto": f.baseID, "currency": currencyID} {
		usable := 0
		for _, quoteType := range []string{"close", "adjusted_close", "nav", "official_fixing", "spot_mid", "bid", "ask", "manual", "trade_implied", "valuation_override"} {
			for _, basis := range []string{"raw", "split_adjusted", "dividend_adjusted", "total_return", "not_applicable"} {
				for _, manual := range []bool{true, false} {
					name := fmt.Sprintf("%s %s %s manual=%t", base, quoteType, basis, manual)
					price, err := f.service.CreatePrice(ctx, PriceObservationInput{
						OwnerUserID: 1, BaseCommodityID: baseID, QuoteCommodityID: f.quoteID, QuoteType: quoteType, AdjustmentBasis: basis,
						IsManual: manual, ValuationDate: voidedQuoteDate, PriceValue: 64000,
					})
					require.NoError(t, err, name)
					selected, err := f.service.repository.ListLatestPriceObservationsForPairs(ctx, BookID, [][2]int64{{baseID, f.quoteID}},
						db.ObservationBoundary{AsOf: voidedQuoteDate, RecordedAt: f.now.Format(time.RFC3339)})
					require.NoError(t, err, name)

					own, err := f.service.repository.OwnerPriceOnDate(ctx, BookID, baseID, f.quoteID, voidedQuoteDate)
					if len(selected) == 1 && (manual || quoteType == "valuation_override") {
						usable++
						require.NoError(t, err, name)
						assert.Equal(t, price.ID, own.ID, name)
					} else {
						assert.ErrorIs(t, err, db.ErrNotFound, name)
					}
					_, err = f.service.VoidPrice(ctx, VoidPriceInput{OwnerUserID: 1, ObservationID: price.ID, VoidReason: "next case"})
					require.NoError(t, err, name)
				}
			}
		}
		assert.Positive(t, usable, base)
	}
}
