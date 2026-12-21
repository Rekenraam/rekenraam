package app

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/exact"
)

// The Reports and Planning overviews read their cards from one book snapshot
// on the WAL reader, as Home does
// (https://github.com/Rekenraam/rekenraam/issues/180). The fixture is
// Home's: 2026-10-15, EUR reporting currency, a one-connection read pool, and
// the normal transaction writer on the file's own pool.

// withOverviewStages calls stage after each card an overview reads from its
// snapshot.
func withOverviewStages(stage func(card string)) context.Context {
	return context.WithValue(context.Background(), overviewReadStageKey{}, stage)
}

func requireOverviewCents(t *testing.T, want int64, card ReadCard[ReportHeadline], label string) {
	t.Helper()
	require.NoError(t, card.Err, label)
	require.Equal(t, "ready", card.Summary.State, label)
	require.Len(t, card.Summary.Amounts, 1, label)
	amount := card.Summary.Amounts[0]
	assert.Equal(t, "EUR", amount.Code, label)
	assert.Zero(t, exact.ScaledIntFromCoefficient(amount.Value, amount.Scale).Cmp(exact.ScaledIntFromInt64(want, 2)),
		"%s: got %s at scale %d", label, amount.Value, amount.Scale)
}

func readReportsOverviewForTest(t *testing.T, ctx context.Context, f homeWidgetFixture) ReportsOverview {
	t.Helper()
	overview, err := ReadReportsOverview(ctx, f.transactionService, f.investmentService)
	require.NoError(t, err)
	return overview
}

// An expense committed between the Spending and Cashflow reads would show
// €1,670.00 spent beside a €1,675.00 cash outflow if each card read the live
// book. Both keep the state the read started on while the save commits, and a
// fresh read includes the expense in both.
func TestReportsOverviewReadsEveryCardFromOneSnapshot(t *testing.T) {
	t.Parallel()
	f := newHomeWidgetFixture(t)
	f.octoberSpending(t)
	written := 0
	ctx := withOverviewStages(func(card string) {
		if card == "spending" && written == 0 {
			written++
			// The normal transaction writer commits while the read is paused.
			f.spend(t, "2026-10-14", f.cashAccountID, f.groceries, f.eurCommodityID, 500)
		}
	})

	overview := readReportsOverviewForTest(t, ctx, f)
	require.Equal(t, 1, written)
	requireOverviewCents(t, 167000, overview.Spending, "spending keeps the snapshot")
	requireOverviewCents(t, -167000, overview.Cashflow, "the cash outflow keeps the same snapshot")

	fresh := readReportsOverviewForTest(t, context.Background(), f)
	requireOverviewCents(t, 167500, fresh.Spending, "a fresh read includes the expense")
	requireOverviewCents(t, -167500, fresh.Cashflow, "and so does its cash outflow")
}

// A book that changes after every card still reads as the state the overview
// started on: the whole response equals a read of the quiet book.
func TestReportsOverviewKeepsItsSnapshotWhileTheBookKeepsChanging(t *testing.T) {
	t.Parallel()
	f := newHomeWidgetFixture(t)
	f.octoberSpending(t)
	quiet := readReportsOverviewForTest(t, context.Background(), f)
	writes := 0
	ctx := withOverviewStages(func(string) {
		writes++
		f.spend(t, "2026-10-14", f.cashAccountID, f.groceries, f.eurCommodityID, 500)
	})

	overview := readReportsOverviewForTest(t, ctx, f)
	require.Equal(t, 2, writes)
	assert.Equal(t, quiet, overview, "every card describes the state the read started on")
	requireOverviewCents(t, 168000, readReportsOverviewForTest(t, context.Background(), f).Spending, "a fresh read includes every write")
}

type planningOverviewFixture struct {
	homeWidgetFixture
	settings *SettingsService
	forecast *ForecastService
}

func newPlanningOverviewFixture(t *testing.T) planningOverviewFixture {
	t.Helper()
	f := newHomeWidgetFixture(t)
	now := func() time.Time { return time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC) }
	f.budgets.settings.SetNowForTest(now)
	forecast := NewForecastService(db.NewForecastRepository(f.database))
	forecast.SetNowForTest(now)
	return planningOverviewFixture{homeWidgetFixture: f, settings: f.budgets.settings, forecast: forecast}
}

func (f planningOverviewFixture) read(t *testing.T, ctx context.Context) PlanningOverview {
	t.Helper()
	overview, err := ReadPlanningOverview(ctx, f.settings, f.budgets, f.recurring, f.forecast, 1)
	require.NoError(t, err)
	require.NoError(t, overview.Budget.Err)
	require.NoError(t, overview.Recurring.Err)
	require.NoError(t, overview.Forecast.Err)
	return overview
}

// A save between the budget and recurring reads changes both cards: it adds
// €5.00 to the budgeted spending and generates a recurring draft. The paused
// overview keeps both cards on the earlier state; a fresh read shows both
// changes.
func TestPlanningOverviewReadsBudgetAndRecurringFromOneSnapshot(t *testing.T) {
	t.Parallel()
	f := newPlanningOverviewFixture(t)
	f.octoberSpending(t)
	f.target(t, f.groceries, f.eurCommodityID, 40000)
	postings := []db.RecurringTemplatePostingSpec{
		{AccountID: f.transport, CommodityID: f.eurCommodityID, QuantityValue: exact.New(2500), QuantityScale: 2},
		{AccountID: f.cashAccountID, CommodityID: f.eurCommodityID, QuantityValue: exact.New(-2500), QuantityScale: 2},
	}
	_, err := f.recurring.CreateTemplate(context.Background(), WriteRecurringTemplateInput{OwnerUserID: 1, Patch: RecurringTemplatePatch{
		Name: new("Bus pass"), Frequency: new("monthly"), StartsOn: new("2026-10-15"),
		DayOfMonth: NullablePatch[int]{Set: true, Value: new(15)}, Postings: &postings}})
	require.NoError(t, err)
	quiet := f.read(t, context.Background())
	require.Zero(t, quiet.Recurring.Summary.DraftCount)
	requirePlanningExpenses(t, quiet, -127000, "41750")

	written := 0
	ctx := withOverviewStages(func(card string) {
		if card == "budget" && written == 0 {
			written++
			f.spend(t, "2026-10-14", f.cashAccountID, f.groceries, f.eurCommodityID, 500)
			_, err := f.recurring.GenerateDue(context.Background(), GenerateRecurringInput{OwnerUserID: 1})
			require.NoError(t, err)
		}
	})
	overview := f.read(t, ctx)
	require.Equal(t, 1, written)
	assert.Equal(t, quiet.Budget, overview.Budget, "the budget card keeps the snapshot")
	assert.Equal(t, quiet.Recurring, overview.Recurring, "the recurring card keeps the same snapshot")

	fresh := f.read(t, context.Background())
	requirePlanningExpenses(t, fresh, -127500, "41875")
	assert.Equal(t, 1, fresh.Recurring.Summary.DraftCount, "a fresh read counts the generated draft")
}

// requirePlanningExpenses expects the expense total in EUR, with remaining
// cents and the spent share in basis points. Only groceries has a target
// (€400.00), so October's €1,670.00 of spending is over budget.
func requirePlanningExpenses(t *testing.T, overview PlanningOverview, remaining int64, spentBasisPoints string) {
	t.Helper()
	require.Len(t, overview.Budget.Summary.Totals, 1)
	total := overview.Budget.Summary.Totals[0]
	assert.Equal(t, "EUR", total.Remaining.Code)
	assert.Zero(t, exact.ScaledIntFromCoefficient(total.Remaining.Value, total.Remaining.Scale).Cmp(exact.ScaledIntFromInt64(remaining, 2)),
		"remaining: got %s at scale %d", total.Remaining.Value, total.Remaining.Scale)
	assert.Equal(t, spentBasisPoints, total.SpentBasisPoints)
}

// The services each overview reads through hold no database handle but the
// snapshot: Reports binds its transactions and investments, Planning its
// budgets and recurring schedules. Forecast keeps its own snapshot.
func TestSectionOverviewSnapshotServicesReadOnlyTheSnapshot(t *testing.T) {
	t.Parallel()
	f := newPlanningOverviewFixture(t)
	snapshot := openHomeReadPool(t, f.database)

	reports := newSnapshotViews(snapshot, f.transactionService)
	type reportsServices struct {
		Transactions *TransactionService
		Investments  *InvestmentService
	}
	reportServices := reportsServices{reports.transactions, reports.investments(f.investmentService)}
	require.NotNil(t, reportServices.Investments)
	assert.Greater(t, requireOnlySnapshotHandles(t, snapshot, reportServices, "reports"), 5, "the walk reaches the repositories")

	planning := newSnapshotViews(snapshot, f.recurring.transactions)
	type planningCards struct {
		Budgets   *BudgetService
		Recurring *RecurringService
	}
	planningServices := planningCards{planning.budgets(f.budgets), planning.recurring(f.recurring)}
	require.NotNil(t, planningServices.Budgets)
	require.NotNil(t, planningServices.Recurring)
	assert.Same(t, planning.transactions, planningServices.Recurring.transactions, "recurring shares the bound transactions")
	assert.Greater(t, requireOnlySnapshotHandles(t, snapshot, planningServices, "planning"), 5, "the walk reaches the repositories")
}
