package app

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/exact"
)

// Issue 380 (https://github.com/Rekenraam/rekenraam/issues/380): a price names
// the version of the trade that recorded it. Reconciling, clearing or
// reordering the trade appends a version, so only the transaction id still
// finds the trade.

// historyOf reads the pair's prices, retired ones included, by observation id.
func (f *returnsFixture) historyOf(t *testing.T, baseID, quoteID int64) map[int64]PriceObservation {
	t.Helper()
	history, err := f.pricing.History(context.Background(), baseID, quoteID, true, "", 100)
	require.NoError(t, err)
	require.Empty(t, history.NextCursor)
	prices := map[int64]PriceObservation{}
	for _, price := range history.Prices {
		prices[price.ID] = price
	}
	return prices
}

// priceRecordedBy is the only price the transaction's version recorded.
func (f *returnsFixture) priceRecordedBy(t *testing.T, transaction Transaction) PriceObservation {
	t.Helper()
	found := []PriceObservation{}
	for _, price := range f.historyOf(t, f.stockCommodityID, f.eurCommodityID) {
		if price.SourceTransactionVersionID != nil && *price.SourceTransactionVersionID == transaction.VersionID {
			found = append(found, price)
		}
	}
	require.Len(t, found, 1)
	return found[0]
}

// separateVersionIDs gives an earlier transaction a second version. Until then
// every version has its transaction's id, and either would pass for the other.
func (f *returnsFixture) separateVersionIDs(t *testing.T) {
	t.Helper()
	var first, second int64
	require.NoError(t, f.database.QueryRow(`SELECT MIN(id), MIN(id) + 1 FROM transactions`).Scan(&first, &second))
	f.placeAfter(t, first, second)
	var transactions, versions int64
	require.NoError(t, f.database.QueryRow(`SELECT (SELECT MAX(id) FROM transactions), (SELECT MAX(id) FROM transaction_versions)`).Scan(&transactions, &versions))
	require.Greater(t, versions, transactions)
}

func requireSourceTransaction(t *testing.T, want int64, price PriceObservation) {
	t.Helper()
	require.NotNil(t, price.SourceTransactionID, "price %d names no trade", price.ID)
	require.Equal(t, want, *price.SourceTransactionID)
}

func TestTradePriceNamesItsTradeAfterAVersionThatChangesNoFact(t *testing.T) {
	t.Parallel()
	for name, workflow := range linkWorkflows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReturnsFixture(t)
			f.separateVersionIDs(t)
			trade := f.trade(t, true, f.holdingAccountID, "2026-02-10", "", 2, 22000)
			// An ordinary neighbour of the same day, to reorder against.
			f.post(t, "2026-02-10", f.brokerCashID, f.equityID, 100)
			before := f.priceRecordedBy(t, trade)
			requireSourceTransaction(t, trade.ID, before)

			workflow(t, f, f.brokerCashID, f.brokerCash(t), trade)
			f.requireNewVersion(t, trade)

			require.Equal(t, before, f.priceRecordedBy(t, trade), "the price still names its trade, and its version as evidence")

			// Every reader of prices answers the same.
			impact, err := f.pricing.PreviewPriceImpact(context.Background(), before.ID)
			require.NoError(t, err)
			require.Equal(t, []PriceObservation{before}, impact.Prices)
			latest, err := f.pricing.LatestPricesForPairs(context.Background(), [][2]int64{{f.stockCommodityID, f.eurCommodityID}})
			require.NoError(t, err)
			require.Len(t, latest, 1)
			requireSourceTransaction(t, trade.ID, latest[0])
		})
	}
}

// brokerCash is the balance a statement covering every posting would show.
func (f *returnsFixture) brokerCash(t *testing.T) int64 {
	t.Helper()
	var cents int64
	// Test amounts are small whole cents, so an integer sum is exact here.
	require.NoError(t, f.database.QueryRow(`SELECT SUM(CAST(p.quantity_value AS INTEGER)) FROM posting_versions p
		JOIN journal_entries e ON e.id = p.journal_entry_id
		JOIN current_transaction_versions v ON v.id = e.transaction_version_id
		WHERE p.account_id = ? AND p.quantity_scale = 2 AND v.status = 'posted'`, f.brokerCashID).Scan(&cents))
	return cents
}

func TestCorrectedTradeKeepsEachPriceWithItsOwnTrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnsFixture(t)
	f.separateVersionIDs(t)
	trade := f.trade(t, true, f.holdingAccountID, "2026-02-10", "", 2, 22000)

	corrected, err := acknowledgedReplaceBuy(ctx, f.investmentService, ReplaceInvestmentBuyInput{
		OwnerUserID: f.ownerUserID, TransactionID: trade.ID, Reason: "broker recorded another amount",
		Replacement: InvestmentTradeInput{TransactionDate: "2026-02-10", CommodityID: f.stockCommodityID,
			HoldingAccountID: f.holdingAccountID, CashAccountID: f.brokerCashID, CashCommodityID: f.eurCommodityID,
			QuantityValue: exact.New(2), CashAmountValue: 23000, CashAmountScale: 2},
	})
	require.NoError(t, err)

	retired := f.priceRecordedBy(t, trade)
	require.NotEmpty(t, retired.VoidedAt)
	requireSourceTransaction(t, trade.ID, retired)
	current := f.priceRecordedBy(t, corrected.Replacement.Transaction)
	require.Empty(t, current.VoidedAt)
	requireSourceTransaction(t, corrected.Replacement.Transaction.ID, current)
	require.NotEqual(t, *retired.SourceTransactionID, *current.SourceTransactionID)
}

func TestPriceWithoutATradeNamesNoTransaction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReturnsFixture(t)
	usdID := f.commodity(t, "USD", "currency", 2)
	for name, input := range map[string]PriceObservationInput{
		"manual": {BaseCommodityID: f.stockCommodityID, QuoteCommodityID: f.eurCommodityID, QuoteType: "manual", AdjustmentBasis: "raw", IsManual: true},
		"provider": {BaseCommodityID: f.stockCommodityID, QuoteCommodityID: f.eurCommodityID, QuoteType: "close", AdjustmentBasis: "raw",
			ProviderObservationID: "TEST:2026-03-01"},
		"derived rate": {BaseCommodityID: usdID, QuoteCommodityID: f.eurCommodityID, QuoteType: "official_fixing", AdjustmentBasis: "not_applicable",
			IsDerived: true, DerivationJSON: `{"legs":[]}`},
	} {
		input.OwnerUserID, input.ValuationDate, input.PriceValue, input.PriceScale = f.ownerUserID, "2026-03-01", 9000, 2
		created, err := f.pricing.CreatePrice(ctx, input)
		require.NoError(t, err, name)
		price, known := f.historyOf(t, input.BaseCommodityID, input.QuoteCommodityID)[created.ID]
		require.True(t, known, name)
		require.Nil(t, price.SourceTransactionID, name)
		require.Nil(t, price.SourceTransactionVersionID, name)
	}
}
