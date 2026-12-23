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

func recurringFixture(t *testing.T) (*investmentsTestFixture, *RecurringService, WriteRecurringTemplateInput) {
	t.Helper()
	f := newInvestmentsTestFixture(t)
	s := NewRecurringService(db.NewRecurringRepository(f.database), f.transactionService, NewSettingsService(db.NewSettingsRepository(f.database)))
	s.now = func() time.Time { return time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC) }
	postings := []db.RecurringTemplatePostingSpec{
		{AccountID: f.cashAccountID, CommodityID: f.eurCommodityID, QuantityValue: exact.New(12500), QuantityScale: 2},
		{AccountID: f.incomeAccountID, CommodityID: f.eurCommodityID, QuantityValue: exact.New(-1250), QuantityScale: 1},
	}
	return f, s, WriteRecurringTemplateInput{OwnerUserID: f.ownerUserID, Patch: RecurringTemplatePatch{
		Name: new("Salary"), Frequency: new("monthly"),
		StartsOn: new("2019-01-01"), DayOfMonth: NullablePatch[int]{Set: true, Value: new(1)},
		Postings: &postings,
	}}
}

func TestUpdateRecurringTemplateLeavesOmittedFieldsAlone(t *testing.T) {
	t.Parallel()
	_, service, input := recurringFixture(t)
	input.Patch.Enabled = new(false)
	input.Patch.LeadDays = new(0)
	input.Patch.Description = new("Keep this description")
	input.Patch.NoteMarkdown = new("Keep this note")
	input.Patch.PayeeName = new("Example employer")
	input.Patch.EndsOn = NullablePatch[string]{Set: true, Value: new("2028-12-31")}
	created, err := service.CreateTemplate(context.Background(), input)
	require.NoError(t, err)
	updated, err := service.UpdateTemplate(context.Background(), WriteRecurringTemplateInput{
		OwnerUserID: input.OwnerUserID, TemplateID: created.ID, Patch: RecurringTemplatePatch{Name: new("Renamed")},
	})
	require.NoError(t, err)
	expected := created.Spec
	expected.Name = "Renamed"
	assert.Equal(t, expected, updated.Spec)
	assert.Equal(t, created.Revision+1, updated.Revision)
}

func TestRecurringTemplateValidatesBalancePerCommodityAndScale(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name           string
		first, second  string
		scale1, scale2 int
		otherCommodity bool
		wantError      bool
	}{
		{"different scales balance", "12500", "-1250", 2, 1, false, false},
		{"38 digit quantities remain exact", "99999999999999999999999999999999999999", "-99999999999999999999999999999999999999", 2, 2, false, false},
		{"mismatch refused", "12501", "-1250", 2, 1, false, true},
		{"unlike commodities cannot cancel", "12500", "-12500", 2, 2, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, service, input := recurringFixture(t)
			postings := *input.Patch.Postings
			postings[0].QuantityValue, postings[1].QuantityValue = exact.MustParse(test.first), exact.MustParse(test.second)
			postings[0].QuantityScale, postings[1].QuantityScale = test.scale1, test.scale2
			if test.otherCommodity {
				postings[1].CommodityID = f.eurCommodityID + 10000
			}
			_, err := service.CreateTemplate(context.Background(), input)
			if test.wantError {
				require.ErrorIs(t, err, ErrRecurringTemplateUnbalanced)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestRecurringTemplateSaveHasNoLedgerSideEffects(t *testing.T) {
	t.Parallel()
	f, service, input := recurringFixture(t)
	tables := []string{"transactions", "transaction_versions", "posting_versions", "investment_lots", "investment_lot_events", "background_work_items", "reconciliation_checkpoints"}
	before := map[string]int{}
	for _, table := range tables {
		var count int
		require.NoError(t, f.database.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
		before[table] = count
	}
	created, err := service.CreateTemplate(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, "2026-08-30", created.Spec.GenerateFrom, "phase anchor must not backfill history")
	assert.Equal(t, "2026-09-01", created.NextDueOn)
	for _, table := range tables {
		var count int
		require.NoError(t, f.database.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
		assert.Equal(t, before[table], count, table)
	}
}

func TestRecurringTemplateWatermarkUsesOwnerLocalDate(t *testing.T) {
	t.Parallel()
	_, service, input := recurringFixture(t)
	_, err := service.settings.SavePreferences(context.Background(), SaveUserPreferencesInput{UserID: input.OwnerUserID, TimeZone: "Europe/Amsterdam"})
	require.NoError(t, err)
	service.now = func() time.Time { return time.Date(2026, 8, 30, 23, 30, 0, 0, time.UTC) }
	created, err := service.CreateTemplate(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, "2026-08-31", created.Spec.GenerateFrom)
}

func TestRecurringTemplateRejectsInvalidSchedules(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		patch func(*RecurringTemplatePatch)
	}{
		{"invalid date", func(p *RecurringTemplatePatch) { p.StartsOn = new("2026-02-30") }},
		{"wrong frequency fields", func(p *RecurringTemplatePatch) { p.Frequency = new("daily") }},
		{"day and last day together", func(p *RecurringTemplatePatch) { p.LastDayOfMonth = new(true) }},
		{"zero maximum is not unlimited", func(p *RecurringTemplatePatch) {
			p.MaxOccurrences = NullablePatch[int]{Set: true, Value: new(0)}
		}},
		{"lead limit", func(p *RecurringTemplatePatch) { p.LeadDays = new(91) }},
		{"interval overflow input", func(p *RecurringTemplatePatch) { p.IntervalCount = new(10001) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, service, input := recurringFixture(t)
			test.patch(&input.Patch)
			_, err := service.CreateTemplate(context.Background(), input)
			require.ErrorIs(t, err, ErrRecurringScheduleInvalid)
		})
	}
}

func TestRecurringTemplateRejectsInvestmentPostingsDespiteOrdinaryKind(t *testing.T) {
	t.Parallel()
	f, service, input := recurringFixture(t)
	// A kind label alone cannot make a security holding safe for a producer
	// that has no investment lot workflow.
	*input.Patch.Postings = []db.RecurringTemplatePostingSpec{
		{AccountID: f.holdingAccountID, CommodityID: f.stockCommodityID, QuantityValue: exact.New(1)},
		{AccountID: f.holdingAccountID, CommodityID: f.stockCommodityID, QuantityValue: exact.New(-1)},
	}
	_, err := service.CreateTemplate(context.Background(), input)
	var validation ValidationError
	require.ErrorAs(t, err, &validation)
}

func TestRecurringTemplateScheduleEditPreservesMaterializedOccurrences(t *testing.T) {
	t.Parallel()
	_, service, input := recurringFixture(t)
	ctx := context.Background()
	created, err := service.CreateTemplate(ctx, input)
	require.NoError(t, err)
	occurrence, err := service.repository.CreateRecurringOccurrence(ctx, db.CreateRecurringOccurrenceParams{
		BookID: BookID, TemplateID: created.ID, OccurrenceDate: "2026-09-01", Status: "skipped", SkipReason: "Example", MaterializedAt: "2026-08-30T12:00:00Z",
	})
	require.NoError(t, err)
	require.NoError(t, service.repository.AdvanceRecurringGeneration(ctx, BookID, created.ID, created.Revision, "2026-10-01", "2026-08-30T12:00:01Z"))
	updated, err := service.UpdateTemplate(ctx, WriteRecurringTemplateInput{OwnerUserID: input.OwnerUserID, TemplateID: created.ID,
		Patch: RecurringTemplatePatch{DayOfMonth: NullablePatch[int]{Set: true, Value: new(15)}}})
	require.NoError(t, err)
	assert.Equal(t, "2026-08-30", updated.Spec.GenerateFrom)
	assert.Equal(t, "2026-09-15", updated.NextDueOn)
	after, err := service.repository.RecurringOccurrenceByID(ctx, BookID, occurrence.ID)
	require.NoError(t, err)
	assert.Equal(t, occurrence, after)
}

func TestRecurringTemplateProducesInputAcceptedByRealTransactionService(t *testing.T) {
	t.Parallel()
	f, service, input := recurringFixture(t)
	ctx := context.Background()
	created, err := service.CreateTemplate(ctx, input)
	require.NoError(t, err)
	postings := []PostingInput{}
	for _, posting := range created.Spec.Postings {
		postings = append(postings, PostingInput{AccountID: posting.AccountID, CommodityID: posting.CommodityID, QuantityValue: posting.QuantityValue, QuantityScale: posting.QuantityScale, Memo: posting.Memo})
	}
	transaction, err := f.transactionService.CreateTransaction(ctx, CreateTransactionInput{OwnerUserID: input.OwnerUserID, OriginType: "scheduled", Spec: TransactionInput{
		Status: "draft", TransactionDate: created.NextDueOn, TransactionKind: created.Spec.TransactionKind, PayeeID: created.Spec.PayeeID,
		PayeeName: created.Spec.PayeeName, Description: created.Spec.Description, NoteMarkdown: created.Spec.NoteMarkdown,
		TagIDs: created.Spec.TagIDs, JournalEntries: []JournalEntryInput{{EntryKind: "ordinary", Postings: postings}},
	}})
	require.NoError(t, err)
	assert.Equal(t, "draft", transaction.Status)
}

func TestRecurringTemplateNextDueIncludesUnmaterializedOverdueDates(t *testing.T) {
	t.Parallel()
	_, service, input := recurringFixture(t)
	created, err := service.CreateTemplate(context.Background(), input)
	require.NoError(t, err)
	service.now = func() time.Time { return time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC) }
	read, err := service.Template(context.Background(), input.OwnerUserID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "2026-09-01", read.NextDueOn, "reading must not hide overdue work or advance the watermark")
	assert.Equal(t, created.Spec.GenerateFrom, read.Spec.GenerateFrom)
}

func TestRecurringTemplateAllowsCurrencyClearingWithoutInvestmentEffects(t *testing.T) {
	t.Parallel()
	f, service, input := recurringFixture(t)
	tradingID, err := db.NewInvestmentRepository(f.database).CommodityTradingAccountID(context.Background(), BookID)
	require.NoError(t, err)
	input.Patch.TransactionKind = new("transfer")
	(*input.Patch.Postings)[1].AccountID = tradingID
	_, err = service.CreateTemplate(context.Background(), input)
	require.NoError(t, err, "currency exchange clearing is not an investment lot effect")
}

func TestRecurringTemplateWithArchivedAccountCanBePausedAndRenamedButNotEnabled(t *testing.T) {
	t.Parallel()
	f, service, input := recurringFixture(t)
	ctx := context.Background()
	created, err := service.CreateTemplate(ctx, input)
	require.NoError(t, err)
	lifecycle := AccountLifecycleInput{OwnerUserID: input.OwnerUserID, OriginType: "browser_api", AccountID: f.cashAccountID,
		EffectiveFrom: "2026-08-30", ClosedOn: "2026-08-30"}
	_, err = f.accountService.CloseAccount(ctx, lifecycle)
	require.NoError(t, err)
	_, err = f.accountService.ArchiveAccount(ctx, lifecycle)
	require.NoError(t, err)
	patch := func(p RecurringTemplatePatch) (RecurringTemplate, error) {
		return service.UpdateTemplate(ctx, WriteRecurringTemplateInput{OwnerUserID: input.OwnerUserID, TemplateID: created.ID, Patch: p})
	}

	paused, err := patch(RecurringTemplatePatch{Enabled: new(false)})
	require.NoError(t, err)
	assert.False(t, paused.Spec.Enabled)
	renamed, err := patch(RecurringTemplatePatch{Name: new("  Old salary  ")})
	require.NoError(t, err)
	expected := created.Spec
	expected.Name, expected.Enabled = "Old salary", false
	assert.Equal(t, expected, renamed.Spec)
	_, err = patch(RecurringTemplatePatch{Name: new("   ")})
	require.ErrorContains(t, err, "template name is required")

	// Any other edit keeps the line that already posts to the account
	// (https://github.com/Rekenraam/rekenraam/issues/79).
	described, err := patch(RecurringTemplatePatch{Enabled: new(false), Description: new("x")})
	require.NoError(t, err)
	expected.Description = "x"
	assert.Equal(t, expected, described.Spec)

	// Enabling checks every posting, and a refusal writes nothing.
	_, err = patch(RecurringTemplatePatch{Enabled: new(true)})
	require.ErrorContains(t, err, "posting account is not active for postings")
	_, err = patch(RecurringTemplatePatch{Enabled: new(true), Description: new("y"), Postings: &described.Spec.Postings})
	require.ErrorContains(t, err, "posting account is not active for postings")
	unchanged, err := service.Template(ctx, input.OwnerUserID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, described, unchanged)
}

// recurringRetirement is a template between a cash account and a category,
// with the ways either can stop accepting postings.
type recurringRetirement struct {
	f          *investmentsTestFixture
	service    *RecurringService
	categories *CategoryService
	template   RecurringTemplate
	cash       db.RecurringTemplatePostingSpec
	category   db.RecurringTemplatePostingSpec
	spareCash  int64
	spare      int64
}

func newRecurringRetirement(t *testing.T) *recurringRetirement {
	t.Helper()
	f, service, input := recurringFixture(t)
	ctx := context.Background()
	r := &recurringRetirement{f: f, service: service, categories: NewCategoryService(db.NewCategoryRepository(f.database), nil)}
	r.categories.SetNowForTest(func() time.Time { return service.now() })
	newCategory := func(name string) int64 {
		category, err := r.categories.CreateCategory(ctx, CreateCategoryInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api",
			Operation: "category.create", Name: name, CategoryType: "income"})
		require.NoError(t, err)
		return category.ID
	}
	categoryID := newCategory("Side work")
	r.spare = newCategory("Other work")
	spareCash, err := f.accountService.CreateAccount(ctx, CreateAccountInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "account.create",
		Name: "Spare cash", AccountClass: "asset", AccountKind: "checking", DefaultCommodityID: &f.eurCommodityID, OpenedOn: "2026-01-01", EffectiveFrom: "2026-01-01"})
	require.NoError(t, err)
	r.spareCash = spareCash.ID
	(*input.Patch.Postings)[1].AccountID = categoryID
	created, err := service.CreateTemplate(ctx, input)
	require.NoError(t, err)
	r.template, r.cash, r.category = created, created.Spec.Postings[0], created.Spec.Postings[1]
	return r
}

func (r *recurringRetirement) nextDay() {
	next := r.service.now().AddDate(0, 0, 1)
	r.service.now = func() time.Time { return next }
}

func (r *recurringRetirement) closeAccount(t *testing.T, archive bool) {
	t.Helper()
	lifecycle := AccountLifecycleInput{OwnerUserID: r.f.ownerUserID, OriginType: "browser_api", AccountID: r.cash.AccountID,
		EffectiveFrom: "2026-08-30", ClosedOn: "2026-08-30"}
	_, err := r.f.accountService.CloseAccount(context.Background(), lifecycle)
	require.NoError(t, err)
	if archive {
		_, err = r.f.accountService.ArchiveAccount(context.Background(), lifecycle)
		require.NoError(t, err)
	}
}

func (r *recurringRetirement) disableCategory(t *testing.T) {
	t.Helper()
	_, err := r.categories.DisableCategory(context.Background(), CategoryLifecycleInput{OwnerUserID: r.f.ownerUserID, OriginType: "browser_api",
		CategoryID: r.category.AccountID, EffectiveFrom: "2026-08-30"})
	require.NoError(t, err)
}

func (r *recurringRetirement) update(patch RecurringTemplatePatch) (RecurringTemplate, error) {
	return r.service.UpdateTemplate(context.Background(), WriteRecurringTemplateInput{OwnerUserID: r.f.ownerUserID, TemplateID: r.template.ID, Patch: patch})
}

// editorPatch restates the whole stored template, as the editor does: an
// enabled template is sent enabled again and every line carries its key.
func (r *recurringRetirement) editorPatch(postings ...db.RecurringTemplatePostingSpec) RecurringTemplatePatch {
	spec := r.template.Spec
	return RecurringTemplatePatch{Name: &spec.Name, Enabled: &spec.Enabled, TransactionKind: &spec.TransactionKind,
		PayeeID: NullablePatch[int64]{Set: true}, PayeeName: &spec.PayeeName, Description: new("Edited"), NoteMarkdown: new("Edited note"),
		LeadDays: &spec.LeadDays, TagIDs: &spec.TagIDs, Postings: &postings}
}

// TestRecurringTemplateKeepsRetiredTargetsOnUnrelatedEdits pins
// https://github.com/Rekenraam/rekenraam/issues/79: a line that restates the
// account or category it already posts to is kept, however that target
// stopped accepting postings.
func TestRecurringTemplateKeepsRetiredTargetsOnUnrelatedEdits(t *testing.T) {
	t.Parallel()
	for name, retire := range map[string]func(*testing.T, *recurringRetirement){
		"closed account":   func(t *testing.T, r *recurringRetirement) { r.closeAccount(t, false) },
		"archived account": func(t *testing.T, r *recurringRetirement) { r.closeAccount(t, true) },
		"disabled category": func(t *testing.T, r *recurringRetirement) {
			r.disableCategory(t)
		},
		"category without postings": func(t *testing.T, r *recurringRetirement) {
			_, err := r.categories.UpdateCategory(context.Background(), UpdateCategoryInput{OwnerUserID: r.f.ownerUserID, OriginType: "browser_api",
				Operation: "category.update", CategoryID: r.category.AccountID, AllowsPostings: new(false)})
			require.NoError(t, err)
		},
		"both": func(t *testing.T, r *recurringRetirement) {
			r.closeAccount(t, true)
			r.disableCategory(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRecurringRetirement(t)
			retire(t, r)
			r.nextDay()

			// The negative control: the same lines are refused as new choices.
			_, err := r.service.CreateTemplate(context.Background(), WriteRecurringTemplateInput{OwnerUserID: r.f.ownerUserID, Patch: RecurringTemplatePatch{
				Name: new("Copy"), Frequency: new("daily"), StartsOn: new("2026-08-31"), Postings: &r.template.Spec.Postings}})
			require.ErrorContains(t, err, "posting account is not active for postings")

			described, err := r.update(RecurringTemplatePatch{Description: new("Only this")})
			require.NoError(t, err)
			assert.Equal(t, r.template.Spec.Postings, described.Spec.Postings)

			edited, err := r.update(r.editorPatch(r.cash, r.category))
			require.NoError(t, err)
			assert.True(t, edited.Spec.Enabled)
			assert.Equal(t, "Edited note", edited.Spec.NoteMarkdown)
			assert.Equal(t, r.template.Spec.Postings, edited.Spec.Postings)

			rescheduled, err := r.update(RecurringTemplatePatch{DayOfMonth: NullablePatch[int]{Set: true, Value: new(9)}, StartsOn: new("2027-01-01")})
			require.NoError(t, err)
			assert.Equal(t, r.template.Spec.Postings, rescheduled.Spec.Postings)

			cash, category := r.cash, r.category
			cash.QuantityValue, category.QuantityValue, category.Memo = exact.New(20000), exact.New(-2000), "Raised"
			raised, err := r.update(RecurringTemplatePatch{Postings: &[]db.RecurringTemplatePostingSpec{cash, category}})
			require.NoError(t, err)
			assert.Equal(t, []db.RecurringTemplatePostingSpec{cash, category}, raised.Spec.Postings)
		})
	}
}

// TestRecurringTemplateRefusesARetiredTargetAsANewChoice covers every way a
// retired target can be named without being the line's stored assignment.
func TestRecurringTemplateRefusesARetiredTargetAsANewChoice(t *testing.T) {
	t.Parallel()
	r := newRecurringRetirement(t)
	r.closeAccount(t, true)
	r.disableCategory(t)
	r.nextDay()

	line := func(from db.RecurringTemplatePostingSpec, key string, accountID int64) db.RecurringTemplatePostingSpec {
		from.LineKey, from.AccountID = key, accountID
		return from
	}
	half := func(from db.RecurringTemplatePostingSpec, key string) db.RecurringTemplatePostingSpec {
		from.LineKey, from.QuantityValue, from.QuantityScale = key, exact.New(-62500), 3
		return from
	}
	for name, postings := range map[string][]db.RecurringTemplatePostingSpec{
		"swapped between lines":      {line(r.cash, r.cash.LineKey, r.category.AccountID), line(r.category, r.category.LineKey, r.cash.AccountID)},
		"on another line":            {r.cash, line(r.category, r.category.LineKey, r.cash.AccountID)},
		"on an added line":           {r.cash, half(r.category, r.category.LineKey), half(r.category, "")},
		"on an added line, own key":  {r.cash, half(r.category, r.category.LineKey), half(r.category, "added")},
		"without the line's own key": {line(r.cash, "", r.cash.AccountID), r.category},
	} {
		_, err := r.update(RecurringTemplatePatch{Postings: &postings})
		require.ErrorContains(t, err, "posting account is not active for postings", name)
	}
	stored, err := r.service.Template(context.Background(), r.f.ownerUserID, r.template.ID)
	require.NoError(t, err)
	assert.Equal(t, r.template.Revision, stored.Revision, "a refused edit writes no revision")
	assert.Equal(t, r.template.Spec, stored.Spec)

	// Replacing one retired target keeps the other.
	replaced, err := r.update(r.editorPatch(line(r.cash, r.cash.LineKey, r.spareCash), r.category))
	require.NoError(t, err)
	assert.Equal(t, r.spareCash, replaced.Spec.Postings[0].AccountID)
	assert.Equal(t, r.category, replaced.Spec.Postings[1])

	// The replaced one is no longer the line's assignment.
	_, err = r.update(r.editorPatch(r.cash, r.category))
	require.ErrorContains(t, err, "posting account is not active for postings")

	// The other checks still apply to a kept line.
	unbalanced := r.category
	unbalanced.QuantityValue = exact.New(-1)
	_, err = r.update(r.editorPatch(replaced.Spec.Postings[0], unbalanced))
	require.ErrorIs(t, err, ErrRecurringTemplateUnbalanced)

	// A paused template with a kept target stays editable, but enabling it
	// through the editor's full payload is a new enable.
	_, err = r.update(RecurringTemplatePatch{Enabled: new(false)})
	require.NoError(t, err)
	_, err = r.update(r.editorPatch(replaced.Spec.Postings...))
	require.ErrorContains(t, err, "posting account is not active for postings")
	enabled, err := r.update(r.editorPatch(replaced.Spec.Postings[0], line(r.category, r.category.LineKey, r.spare)))
	require.NoError(t, err)
	assert.True(t, enabled.Spec.Enabled)
}
