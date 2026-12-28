package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// https://github.com/Rekenraam/rekenraam/issues/314. A lifecycle command writes
// a new version from this copy, so a field it leaves out is erased by closing
// and reopening the account.
func TestAccountSpecFromStoredCopiesEveryField(t *testing.T) {
	t.Parallel()
	var account Account
	fields := reflect.ValueOf(&account).Elem()
	for i := range fields.NumField() {
		switch field := fields.Field(i); field.Kind() {
		case reflect.String:
			field.SetString("set")
		case reflect.Bool:
			field.SetBool(true)
		case reflect.Int64:
			field.SetInt(7)
		case reflect.Pointer:
			field.Set(reflect.New(field.Type().Elem()))
			field.Elem().SetInt(7)
		default:
			t.Fatalf("fill Account.%s", fields.Type().Field(i).Name)
		}
	}
	spec := reflect.ValueOf(accountSpecFromStored(account))
	for i := range spec.NumField() {
		// A currency to create is an instruction, not a stored field.
		if name := spec.Type().Field(i).Name; name != "EnsureDefaultCurrency" {
			assert.False(t, spec.Field(i).IsZero(), "accountSpecFromStored leaves out %s", name)
		}
	}
}

func keepingUpdate(f *investmentsTestFixture, account Account, name, date string) UpdateAccountInput {
	allowsPostings := account.AllowsPostings
	return UpdateAccountInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "account.update", AccountID: account.ID,
		Name: name, AccountClass: account.AccountClass, AccountKind: account.AccountKind,
		DefaultCommodityID: account.DefaultCommodityID, AllowsPostings: &allowsPostings, EffectiveFrom: date,
	}
}

func TestAccountBackdatedUpdateKeepsOmittedFieldsOfItsDate(t *testing.T) {
	t.Parallel()
	f := newReferenceBackdatingFixture(t, "account")
	ctx := context.Background()
	current := func() Account {
		t.Helper()
		account, err := f.accountService.Account(ctx, f.id)
		require.NoError(t, err)
		return account
	}
	first := keepingUpdate(f.investmentsTestFixture, current(), "February", "2026-02-01")
	first.ExternalRefHint, first.MetadataJSON = NullableValue("old-ref"), NullableValue(`{"v":1}`)
	first.CostBasisMethod = NullableValue("lifo")
	_, err := f.accountService.UpdateAccount(ctx, first)
	require.NoError(t, err)
	second := keepingUpdate(f.investmentsTestFixture, current(), "May", "2026-05-01")
	second.QuantityScaleOverride, second.ExternalRefHint = NullableValue(2), NullableValue("new-ref")
	second.MetadataJSON, second.CostBasisMethod = NullableValue(`{"v":2}`), NullableValue("average_cost")
	_, err = f.accountService.UpdateAccount(ctx, second)
	require.NoError(t, err)
	// With a posting the structure is locked: neither rename may count as a
	// change of the scale, whose value in March is not today's.
	entry := ordinaryEntry(f.id, f.incomeAccountID, f.eurCommodityID, 10)
	entry.TransactionDate = "2026-05-02"
	_, err = f.transactionService.CreateTransaction(ctx, CreateTransactionInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Spec: entry})
	require.NoError(t, err)
	today := current()

	answer, err := f.accountService.UpdateAccount(ctx, keepingUpdate(f.investmentsTestFixture, today, "March", "2026-03-01"))
	require.NoError(t, err)
	assert.Equal(t, today, answer, "today's account does not change")
	record, err := db.NewAccountRepository(f.database).CurrentAccountByID(db.WithReferenceDate(ctx, "2026-04-01"), BookID, f.id)
	require.NoError(t, err)
	march := toAccount(record)
	assert.Equal(t, "March", march.Name)
	assert.Nil(t, march.QuantityScaleOverride)
	assert.Equal(t, "old-ref", march.ExternalRefHint)
	assert.JSONEq(t, `{"v":1}`, march.MetadataJSON)
	assert.Equal(t, "lifo", march.CostBasisMethod)

	renamed, err := f.accountService.UpdateAccount(ctx, keepingUpdate(f.investmentsTestFixture, today, "Today", ""))
	require.NoError(t, err)
	assert.Equal(t, new(2), renamed.QuantityScaleOverride)
	assert.Equal(t, "new-ref", renamed.ExternalRefHint)
	assert.Equal(t, "average_cost", renamed.CostBasisMethod)

	// Clearing the limit is still a change of the locked structure.
	clearing := keepingUpdate(f.investmentsTestFixture, renamed, "Today", "")
	clearing.QuantityScaleOverride = NullablePatch[int]{Set: true}
	_, err = f.accountService.UpdateAccount(ctx, clearing)
	require.ErrorIs(t, err, ErrAccountStructureLocked)
}

// Another correction for the same past date can commit between the read that
// fills the omitted fields and the write. Today's version stays the same, so
// only the version of that date shows it.
func TestAccountBackdatedUpdateRefusesFieldsFilledFromAReplacedVersion(t *testing.T) {
	t.Parallel()
	f := newReferenceBackdatingFixture(t, "account")
	ctx := context.Background()
	updateAccountVersion(t, f.referenceVersionFixture, f.id, "May", "2026-05-01")
	today, err := f.accountService.Account(ctx, f.id)
	require.NoError(t, err)
	stale := keepingUpdate(f.investmentsTestFixture, today, "Stale", "2026-03-01")
	stale.ExpectedVersionID = &today.VersionID // still today's version, so not stale

	clock, reads := f.accountService.now, 0
	f.accountService.now = func() time.Time { reads++; return clock() }
	probe := stale
	probe.OpenedOn = "2026-03-02" // refused after the last clock reading, writing nothing
	_, err = f.accountService.UpdateAccount(ctx, probe)
	require.ErrorContains(t, err, "must not be before opened date")
	last := reads

	reads = 0
	var before [2]int
	f.accountService.now = func() time.Time {
		if reads++; reads == last {
			f.accountService.now = clock
			concurrent := keepingUpdate(f.investmentsTestFixture, today, "Concurrent", "2026-03-01")
			concurrent.MetadataJSON = NullableValue(`{"concurrent":true}`)
			_, err := f.accountService.UpdateAccount(ctx, concurrent)
			require.NoError(t, err)
			before = f.counts(t)
		}
		return clock()
	}
	_, err = f.accountService.UpdateAccount(ctx, stale)
	require.ErrorIs(t, err, ErrReferenceVersionChanged)
	assert.Equal(t, before, f.counts(t), "no version or audit event is written")

	// Sending the same save again works.
	_, err = f.accountService.UpdateAccount(ctx, stale)
	require.NoError(t, err)
}

// A limit chosen for one commodity would refuse amounts in another: the scale 0
// of a whole-share holding refuses cents.
func TestAccountUpdateClearsAnOmittedScaleWithItsCommodity(t *testing.T) {
	t.Parallel()
	f := newInvestmentsTestFixture(t)
	ctx := context.Background()
	// The security takes 12 places here and the euro 6.
	_, err := f.database.Exec(`INSERT INTO commodity_versions (commodity_id,version_seq,effective_from,recorded_at,changed_by_user_id,change_reason,status,symbol,display_symbol,name,standard_scale,max_quantity_scale)
		VALUES (?,2,'2026-01-01','2026-01-02T00:00:00Z',1,'test','active','TEST','TEST','Test Security',0,12)`, f.stockCommodityID)
	require.NoError(t, err)
	create := func(scale int) Account {
		t.Helper()
		account, err := f.accountService.CreateAccount(ctx, CreateAccountInput{
			OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "account.create", Name: "Unused",
			AccountClass: "asset", AccountKind: "receivable", DefaultCommodityID: &f.stockCommodityID, QuantityScaleOverride: &scale,
			OpenedOn: "2026-01-01", EffectiveFrom: "2026-01-01",
		})
		require.NoError(t, err)
		return account
	}
	for _, change := range []struct {
		name      string
		scale     int
		commodity *int64
		want      *int
	}{
		{"same commodity", 0, &f.stockCommodityID, new(0)},
		{"smaller than the new currency takes", 0, &f.eurCommodityID, nil},
		{"too fine", 8, &f.eurCommodityID, nil},
		{"no currency", 6, nil, nil},
	} {
		input := keepingUpdate(f, create(change.scale), "Unused", "")
		input.DefaultCommodityID = change.commodity
		updated, err := f.accountService.UpdateAccount(ctx, input)
		require.NoError(t, err, change.name)
		assert.Equal(t, change.want, updated.QuantityScaleOverride, change.name)

		if change.want == nil && change.scale > 0 {
			input = keepingUpdate(f, create(change.scale), "Unused", "")
			input.DefaultCommodityID, input.QuantityScaleOverride = change.commodity, NullableValue(change.scale)
			_, err = f.accountService.UpdateAccount(ctx, input)
			var invalid ValidationError
			require.ErrorAs(t, err, &invalid, "%s: a scale the caller sends is refused", change.name)
		}
	}
}

// A currency named by code reaches the comparison by another route than an ID.
// The lock on an account with postings does not see a scale that was dropped,
// so only this comparison keeps it.
func TestAccountUpdateNamingItsOwnCurrencyByCodeKeepsAnOmittedScale(t *testing.T) {
	t.Parallel()
	f := newInvestmentsTestFixture(t)
	ctx := context.Background()
	create := func() Account {
		t.Helper()
		account, err := f.accountService.CreateAccount(ctx, CreateAccountInput{
			OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "account.create", Name: "Euro",
			AccountClass: "asset", AccountKind: "checking", DefaultCommodityID: &f.eurCommodityID, QuantityScaleOverride: new(2),
			OpenedOn: "2026-01-01", EffectiveFrom: "2026-01-01",
		})
		require.NoError(t, err)
		return account
	}
	byCode := func(account Account, code string) Account {
		t.Helper()
		input := keepingUpdate(f, account, "Renamed", "")
		input.DefaultCommodityID, input.DefaultCommodityCode = nil, code
		updated, err := f.accountService.UpdateAccount(ctx, input)
		require.NoError(t, err)
		return updated
	}

	posted := create()
	_, err := f.transactionService.CreateTransaction(ctx, CreateTransactionInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", Spec: ordinaryEntry(posted.ID, f.incomeAccountID, f.eurCommodityID, 10),
	})
	require.NoError(t, err)
	same := byCode(posted, "EUR")
	assert.Equal(t, &f.eurCommodityID, same.DefaultCommodityID)
	assert.Equal(t, new(2), same.QuantityScaleOverride)

	other := byCode(create(), "GBP")
	assert.NotEqual(t, &f.eurCommodityID, other.DefaultCommodityID)
	assert.Nil(t, other.QuantityScaleOverride)
}

func TestSaleAfterCloseAndReopenUsesTheAccountsMethod(t *testing.T) {
	t.Parallel()
	f := newInvestmentsTestFixture(t)
	ctx := context.Background()
	useServiceCreatedHoldingAccount(t, f)
	holding, err := f.accountService.Account(ctx, f.holdingAccountID)
	require.NoError(t, err)
	input := keepingUpdate(f, holding, holding.Name, "2026-01-01")
	input.CostBasisMethod = NullableValue("average_cost")
	_, err = f.accountService.UpdateAccount(ctx, input)
	require.NoError(t, err)
	buyOn(t, f, "2026-02-01", 1, 1000)
	buyOn(t, f, "2026-02-02", 1, 2000)
	lifecycle := AccountLifecycleInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: holding.ID, EffectiveFrom: "2026-03-01"}
	_, err = f.accountService.CloseAccount(ctx, lifecycle)
	require.NoError(t, err)
	_, err = f.accountService.ReopenAccount(ctx, lifecycle)
	require.NoError(t, err)

	_, err = f.investmentService.Sell(ctx, sellInput(f, "2026-03-10", 1))
	require.NoError(t, err)
	var method, basis string
	require.NoError(t, f.database.QueryRow(`SELECT cost_basis_method, disposed_basis_value || 'e-' || disposed_basis_scale FROM investment_disposal_decisions`).Scan(&method, &basis))
	assert.Equal(t, "average_cost", method)
	assert.Equal(t, "15000000e-6", basis, "the average of 10.00 and 20.00; FIFO gives 10.00")
}
