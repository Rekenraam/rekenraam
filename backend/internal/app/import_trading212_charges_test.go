package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/onlinesource/trading212"
)

const testFillTaxes = `[{"name":"STAMP_DUTY_RESERVE_TAX","quantity":0.10,"currency":"EUR","chargedAt":"2026-06-01T10:00:00Z"},` +
	`{"name":"SOME_NEW_LEVY","quantity":1.5,"currency":"GBP","chargedAt":"2026-06-01T10:00:00Z"}]`

func (f *investTestFixture) onlyStagedRow(t *testing.T, batchID int64) db.ImportStagedRowRecord {
	t.Helper()
	rows, err := f.importRepo.ListAllImportStagedRows(context.Background(), batchID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	return rows[0]
}

func rawValues(t *testing.T, row db.ImportStagedRowRecord) map[string]string {
	t.Helper()
	var raw map[string]string
	require.NoError(t, json.Unmarshal([]byte(row.RawJSON), &raw))
	return raw
}

func TestTrading212FillChargesAreKeptWithTheImportRow(t *testing.T) {
	t.Parallel()
	f := newInvestTestFixture(t)
	conn := f.createConnection(t, &f.cashAccountID)
	stage := func(id, fxRate, taxes string) db.ImportStagedRowRecord {
		fills := toAdapterOrderFills([]trading212.OrderFill{{FillType: "TRADE", FillID: id, Side: "BUY", Quantity: "1",
			FilledAt: "2026-06-01T10:00:00Z", NetValue: "-10.00", NetValueCurrency: "EUR", FXRate: fxRate, Taxes: taxes}})
		batchID, _ := f.stageOrderFillRow(t, conn.ID, fills[0])
		return f.onlyStagedRow(t, batchID)
	}

	sent := stage("sent", "1.17250", testFillTaxes)
	require.Equal(t, testFillTaxes, rawValues(t, sent)["taxes"], "every field stays exactly as sent")
	require.Equal(t, "1.17250", rawValues(t, sent)["fx_rate"])
	require.Equal(t, []ImportSourceCharge{
		{Name: "STAMP_DUTY_RESERVE_TAX", Amount: "0.10", Currency: "EUR"},
		{Name: "SOME_NEW_LEVY", Amount: "1.5", Currency: "GBP"},
	}, toImportStagedRow(sent).SourceCharges)

	empty := stage("empty", "", "[]")
	require.Equal(t, "[]", rawValues(t, empty)["taxes"])
	require.NotNil(t, toImportStagedRow(empty).SourceCharges, "an empty breakdown means no fees")
	require.Empty(t, toImportStagedRow(empty).SourceCharges)

	missing := stage("missing", "", "")
	require.NotContains(t, rawValues(t, missing), "taxes")
	require.NotContains(t, rawValues(t, missing), "fx_rate")
	require.Nil(t, toImportStagedRow(missing).SourceCharges, "no breakdown means not known")
}

func TestTrading212SourceChargesToleratesUnexpectedShapes(t *testing.T) {
	t.Parallel()
	row := func(taxes string) string {
		encoded, err := json.Marshal(map[string]string{"kind": trading212RawKindOrderFill, "taxes": taxes})
		require.NoError(t, err)
		return string(encoded)
	}
	assert.Nil(t, trading212SourceCharges(row(`{"later":"shape"}`)))
	assert.Nil(t, trading212SourceCharges(row(`[1]`)))
	assert.Nil(t, trading212SourceCharges(`not json`))
	assert.Nil(t, trading212SourceCharges(`{"kind":"trading212_dividend","taxes":"[]"}`))
	assert.Equal(t, []ImportSourceCharge{{Name: "", Amount: "-0.10", Currency: ""}},
		trading212SourceCharges(row(`[{"name":null,"quantity":"-0.10","currency":{}}]`)))
}

// Fees are evidence only: the trade they came with posts exactly like the
// same trade without them.
func TestTrading212FillChargesChangeNoLedgerFact(t *testing.T) {
	t.Parallel()
	facts := func(t *testing.T, taxes, fxRate string) map[string]string {
		f := newInvestTestFixture(t)
		conn := f.createConnection(t, &f.cashAccountID)
		commitSourceFill(t, f, conn.ID, trading212OrderFill{FillType: "TRADE", FillID: "fee-buy", OrderID: "fee-order", Ticker: "AAPL_US_EQ",
			ISIN: "US0378331005", Side: "BUY", Quantity: "2", Price: "150.00", Currency: "EUR", FilledAt: "2026-06-01T10:00:00Z",
			NetValue: "-301.60", NetValueCurrency: "EUR", Taxes: taxes, FXRate: fxRate})
		result := map[string]string{}
		for name, query := range map[string]string{
			"postings":   `SELECT group_concat(fact, ';') FROM (SELECT account_id || '|' || commodity_id || '|' || quantity_value || '|' || quantity_scale AS fact FROM posting_versions ORDER BY id)`,
			"lots":       `SELECT group_concat(remaining_quantity_value || '|' || remaining_cost_basis_value || '|' || remaining_cost_basis_scale, ';') FROM investment_lot_state`,
			"components": `SELECT group_concat(component_kind || '|' || amount_value || '|' || amount_scale || '|' || gross_unknown, ';') FROM investment_operation_components`,
		} {
			var value string
			require.NoError(t, f.database.QueryRow(query).Scan(&value), name)
			result[name] = value
		}
		return result
	}
	without := facts(t, "", "")
	require.Equal(t, "2|30160|2", without["lots"], "the purchase opens a lot at its net cost")
	require.Equal(t, without, facts(t, testFillTaxes, "1.1725"))
}

func TestTrading212FillImportedBeforeChargesIsNotReportedAsChanged(t *testing.T) {
	t.Parallel()
	f := newSourceSaleFixture(t) // its rows carry no fee evidence
	withCharges := f.fill
	withCharges.Taxes, withCharges.FXRate = testFillTaxes, "1.1725"
	batchID, _ := f.stageOrderFillRow(t, f.connectionID, withCharges)
	row := f.onlyStagedRow(t, batchID)
	require.Equal(t, "duplicate", row.DedupeStatus)
	require.False(t, row.SourceChanged)
	require.False(t, row.SourceChargesChanged)

	// A real revision of the same old trade still works, and its row becomes
	// the baseline the next fees are compared with.
	withCharges.NetValue = "301.00"
	_, err := acknowledgedCorrectTrading212Sale(context.Background(), f.importService, f.revision(t, withCharges))
	require.NoError(t, err)
	repeatID, _ := f.stageOrderFillRow(t, f.connectionID, withCharges)
	repeat := f.onlyStagedRow(t, repeatID)
	require.Equal(t, "duplicate", repeat.DedupeStatus)
	require.False(t, repeat.SourceChanged)
	require.False(t, repeat.SourceChargesChanged)
	withCharges.Taxes = "[]"
	laterID, _ := f.stageOrderFillRow(t, f.connectionID, withCharges)
	require.True(t, f.onlyStagedRow(t, laterID).SourceChargesChanged)
}

// Accepting a fee-only change as a correction would reverse the trade and
// post the same one again, so it is reported without becoming a revision.
func TestTrading212ChargeOnlyChangeIsReportedWithoutOfferingACorrection(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*trading212OrderFill){
		"fees":          func(fill *trading212OrderFill) { fill.Taxes = "[]" },
		"exchange rate": func(fill *trading212OrderFill) { fill.FXRate = "1.2" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newInvestTestFixture(t)
			ctx := context.Background()
			conn := f.createConnection(t, &f.cashAccountID)
			fill := trading212OrderFill{FillType: "TRADE", FillID: "fee-fill", OrderID: "fee-order", Ticker: "AAPL_US_EQ", ISIN: "US0378331005",
				Side: "BUY", Quantity: "2", Price: "150.00", Currency: "EUR", FilledAt: "2026-06-01T10:00:00Z",
				NetValue: "-300.00", NetValueCurrency: "EUR", Taxes: testFillTaxes, FXRate: "1.1725"}
			original := commitSourceFill(t, f, conn.ID, fill)
			require.False(t, original.SourceChargesChanged)

			change(&fill)
			batchID, rowID := f.stageOrderFillRow(t, conn.ID, fill)
			row := f.onlyStagedRow(t, batchID)
			require.Equal(t, "duplicate", row.DedupeStatus)
			require.False(t, row.SourceChanged)
			require.True(t, row.SourceChargesChanged)

			_, err := f.importService.CorrectTrading212Buy(ctx, CorrectTrading212BuyInput{OwnerUserID: f.ownerUserID, BatchID: batchID, RowID: rowID, Reason: "fees changed"})
			require.ErrorIs(t, err, ErrImportSourceCorrectionConflict)
			result, err := f.importService.CommitImportBatch(ctx, CommitImportBatchInput{OwnerUserID: f.ownerUserID, BatchID: batchID})
			require.NoError(t, err)
			require.Zero(t, result.CommittedCount)

			fill.NetValue = "-302.00"
			revisedID, _ := f.stageOrderFillRow(t, conn.ID, fill)
			revised := f.onlyStagedRow(t, revisedID)
			require.True(t, revised.SourceChanged, "a changed net amount is still a source revision")
			require.Equal(t, "needs_attention", revised.DedupeStatus)
		})
	}
}
