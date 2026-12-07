package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// #88. A withholding amount the form filled in from the stored default is the
// default's figure, not the owner's: like a default account (#664 review), the
// write requires the default to still supply it, inside the commit
// transaction, and refuses with ErrDividendDefaultChanged when the stored
// amount changed after the form showed it. An amount the owner typed is never
// refused for this reason.
func TestDividendWithholdingAmountFromDefaultIsCheckedAtCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newInvestmentsTestFixture(t)
	now := func() time.Time { return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC) }
	categories := NewCategoryService(db.NewCategoryRepository(f.database), nil)
	categories.SetNowForTest(now)
	f.investmentService.SetNowForTest(now)
	tax, err := categories.CreateCategory(ctx, CreateCategoryInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "category.create", Name: "Dividend tax", CategoryType: "expense"})
	require.NoError(t, err)

	scale2 := 2
	saved, err := f.investmentService.SaveDividendDefault(ctx, DividendDefaultInput{
		OwnerUserID: f.ownerUserID, CommodityID: &f.stockCommodityID, IncomeAccountID: f.incomeAccountID,
		DefaultWithholdingValue: new(int64(125)), DefaultWithholdingScale: &scale2, Status: "active", EffectiveFrom: "2026-01-01",
	})
	require.NoError(t, err)
	setAmount := func(value *int64) {
		t.Helper()
		var scale *int
		if value != nil {
			scale = &scale2
		}
		_, err := f.investmentService.SaveDividendDefault(ctx, DividendDefaultInput{DefaultID: saved.ID,
			OwnerUserID: f.ownerUserID, CommodityID: &f.stockCommodityID, IncomeAccountID: f.incomeAccountID,
			DefaultWithholdingValue: value, DefaultWithholdingScale: scale, Status: "active", EffectiveFrom: "2026-01-01",
		})
		require.NoError(t, err)
	}
	// The form sends the default's 1.25 as typed by formatEditableAmount; a
	// deeper scale for the same amount is the same figure.
	cash := func(value int64, scale int, marked bool) DividendInput {
		return DividendInput{OwnerUserID: f.ownerUserID, TransactionDate: "2026-02-28", CommodityID: NullableValue(f.stockCommodityID),
			CashAccountID: f.cashAccountID, CashCommodityID: f.eurCommodityID, IncomeAccountID: &f.incomeAccountID,
			AmountValue: 1000, AmountScale: 2, WithholdingValue: &value, WithholdingScale: &scale, WithholdingAccountID: &tax.ID,
			WithholdingAmountFromDefault: marked}
	}

	t.Run("the shown amount still supplied is accepted at any scale", func(t *testing.T) {
		setAmount(new(int64(125)))
		params, err := f.investmentService.prepareDividendWrite(ctx, cash(1250, 3, true))
		require.NoError(t, err)
		require.NotNil(t, params.DividendDefault, "the write carries the amount for the commit to check")
		_, err = f.transactionService.repository.CreateTransactionWithPostWrite(ctx, params, nil)
		require.NoError(t, err)
	})

	t.Run("an amount changed between display and commit is refused", func(t *testing.T) {
		setAmount(new(int64(125)))
		params, err := f.investmentService.prepareDividendWrite(ctx, cash(125, 2, true))
		require.NoError(t, err)
		setAmount(new(int64(275)))
		_, err = f.transactionService.repository.CreateTransactionWithPostWrite(ctx, params, nil)
		require.ErrorIs(t, err, ErrDividendDefaultChanged)
	})

	t.Run("an amount the default no longer supplies is refused before the write", func(t *testing.T) {
		setAmount(new(int64(275)))
		_, err := f.investmentService.Dividend(ctx, cash(125, 2, true))
		require.ErrorIs(t, err, ErrDividendDefaultChanged)
		_, err = f.investmentService.DividendReconciliationImpact(ctx, cash(125, 2, true))
		require.ErrorIs(t, err, ErrDividendDefaultChanged, "the preview answers as the write will")
		setAmount(nil)
		_, err = f.investmentService.Dividend(ctx, cash(125, 2, true))
		require.ErrorIs(t, err, ErrDividendDefaultChanged, "a default without an amount supplies none")
	})

	t.Run("a typed amount is never refused for the default", func(t *testing.T) {
		setAmount(new(int64(125)))
		params, err := f.investmentService.prepareDividendWrite(ctx, cash(125, 2, false))
		require.NoError(t, err)
		assert.Nil(t, params.DividendDefault, "nothing came from the default")
		setAmount(new(int64(275)))
		_, err = f.transactionService.repository.CreateTransactionWithPostWrite(ctx, params, nil)
		require.NoError(t, err)
	})

	t.Run("a marked amount needs an amount to check", func(t *testing.T) {
		input := cash(125, 2, true)
		input.WithholdingValue, input.WithholdingScale = nil, nil
		input.WithholdingAccountID = nil
		_, err := f.investmentService.Dividend(ctx, input)
		var validation ValidationError
		require.ErrorAs(t, err, &validation)
		assert.ErrorContains(t, err, "withholding_amount_from_default")
		// Separate withholding has no combined amount for a default to fill.
		withholdingOnly := cash(125, 2, true)
		withholdingOnly.WithholdingOnly = true
		withholdingOnly.IncomeAccountID, withholdingOnly.WithholdingValue, withholdingOnly.WithholdingScale = nil, nil, nil
		_, err = f.investmentService.Dividend(ctx, withholdingOnly)
		require.ErrorAs(t, err, &validation)
		assert.ErrorContains(t, err, "withholding_amount_from_default")
	})
}

// #88 look-around. A default's fixed withholding amount is a value and a
// scale together, and never negative: the form and the commit check apply
// only a complete amount, so a half-stored or negative one could never be
// used and only looked configured.
func TestDividendDefaultWithholdingAmountNeedsValueAndScale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newInvestmentsTestFixture(t)
	scale := 2
	for _, test := range []struct {
		name  string
		value *int64
		scale *int
	}{
		{"a value without a scale", new(int64(125)), nil},
		{"a scale without a value", nil, &scale},
		{"a negative value", new(int64(-125)), &scale},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := f.investmentService.SaveDividendDefault(ctx, DividendDefaultInput{
				OwnerUserID: f.ownerUserID, CommodityID: &f.stockCommodityID, IncomeAccountID: f.incomeAccountID,
				DefaultWithholdingValue: test.value, DefaultWithholdingScale: test.scale, Status: "active", EffectiveFrom: "2026-01-01",
			})
			var validation ValidationError
			require.ErrorAs(t, err, &validation)
		})
	}
	_, err := f.investmentService.SaveDividendDefault(ctx, DividendDefaultInput{
		OwnerUserID: f.ownerUserID, CommodityID: &f.stockCommodityID, IncomeAccountID: f.incomeAccountID,
		DefaultWithholdingValue: new(int64(0)), DefaultWithholdingScale: &scale, Status: "active", EffectiveFrom: "2026-01-01",
	})
	require.NoError(t, err, "a zero amount is a complete amount")
}
