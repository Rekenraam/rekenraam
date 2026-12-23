package app

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

func recurringSeamTag(t *testing.T, f *investmentsTestFixture, ownerID int64) (int64, func(archive bool)) {
	t.Helper()
	ctx := context.Background()
	tags := NewTagService(db.NewTagRepository(f.database))
	tag, err := tags.CreateTag(ctx, CreateTagInput{OwnerUserID: ownerID, OriginType: "browser_api", Operation: "tag.create", Name: "Travel", Kind: "flag"})
	require.NoError(t, err)
	return tag.ID, func(archive bool) {
		t.Helper()
		lifecycle := TagLifecycleInput{OwnerUserID: ownerID, OriginType: "browser_api", TagID: tag.ID}
		var err error
		if archive {
			_, err = tags.ArchiveTag(ctx, lifecycle)
		} else {
			_, err = tags.RestoreTag(ctx, lifecycle)
		}
		require.NoError(t, err)
	}
}

// TestTagArchivedBetweenPrepareAndCommitBlocksTheOccurrence pins the race in
// https://github.com/Rekenraam/rekenraam/issues/120: a tag
// archived after an occurrence was validated is refused by the writer's
// trigger. The same tick records the named block and still generates the other
// templates; the same race on an explicit retry keeps the occurrence blocked.
func TestTagArchivedBetweenPrepareAndCommitBlocksTheOccurrence(t *testing.T) {
	t.Parallel()
	f, s, input := recurringFixture(t)
	ctx := context.Background()
	tagID, setArchived := recurringSeamTag(t, f, input.OwnerUserID)
	input.Patch.TagIDs = &[]int64{tagID}
	template, err := s.CreateTemplate(ctx, input)
	require.NoError(t, err)
	input.Patch.TagIDs, input.Patch.Name = nil, new("Untagged")
	_, err = s.CreateTemplate(ctx, input)
	require.NoError(t, err)

	attempts := 0
	archiveOnce := func() {
		if attempts++; attempts == 1 {
			setArchived(true)
		}
	}
	s.SetOccurrencePreparedForTest(archiveOnce)
	result, err := s.GenerateDue(ctx, GenerateRecurringInput{OwnerUserID: input.OwnerUserID})
	require.NoError(t, err)
	assert.Equal(t, RecurringGenerationResult{Generated: 1, Blocked: 1}, result)
	assert.Equal(t, 3, attempts, "only the refused occurrence is prepared again")

	requireTagBlock := func() RecurringDueItem {
		t.Helper()
		page, err := s.Due(ctx, input.OwnerUserID, "", 50)
		require.NoError(t, err)
		require.Len(t, page.Items, 2)
		for _, item := range page.Items {
			if item.TemplateID == template.ID {
				assert.Equal(t, "blocked", item.Status)
				assert.Equal(t, db.RecurringBlockArchivedTag, item.BlockReason)
				assert.Equal(t, []db.RecurringBlockedTag{{ID: tagID, Name: "Travel"}}, item.BlockedTags)
				return item
			}
		}
		require.FailNow(t, "no due item for template")
		return RecurringDueItem{}
	}
	item := requireTagBlock()
	assert.Equal(t, 1, recurringCounts(t, f.database)["transactions"], "the refused draft is rolled back")

	setArchived(false)
	attempts = 0
	result, err = s.RetryOccurrence(ctx, ReviewRecurringInput{OwnerUserID: input.OwnerUserID, TemplateID: template.ID, OccurrenceDate: item.OccurrenceDate})
	require.NoError(t, err)
	assert.Equal(t, RecurringGenerationResult{Blocked: 1}, result)
	assert.Equal(t, 2, attempts)
	assert.Equal(t, item.ID, requireTagBlock().ID, "the retry keeps the occurrence identity")
	assert.Equal(t, 1, recurringCounts(t, f.database)["transactions"])
}

// TestRecurringAttemptGivesUpWhenTheTagKeepsChanging bounds the re-preparation:
// a tag that is active at every check and archived at every write ends in the
// tag refusal the API already maps, with nothing written.
func TestRecurringAttemptGivesUpWhenTheTagKeepsChanging(t *testing.T) {
	t.Parallel()
	f, s, input := recurringFixture(t)
	ctx := context.Background()
	tagID, _ := recurringSeamTag(t, f, input.OwnerUserID)
	input.Patch.TagIDs = &[]int64{tagID}
	_, err := s.CreateTemplate(ctx, input)
	require.NoError(t, err)
	// Archived inside the write transaction, so the rollback restores it.
	_, err = f.database.ExecContext(ctx, `CREATE TRIGGER archive_during_write AFTER INSERT ON transactions
		BEGIN UPDATE tags SET status = 'archived' WHERE book_id = NEW.book_id; END`)
	require.NoError(t, err)
	before := recurringCounts(t, f.database)
	attempts := 0
	s.SetOccurrencePreparedForTest(func() { attempts++ })
	_, err = s.GenerateDue(ctx, GenerateRecurringInput{OwnerUserID: input.OwnerUserID})
	require.ErrorIs(t, err, ErrTransactionTag)
	assert.Equal(t, maxOccurrenceAttempts, attempts)
	assert.Equal(t, before, recurringCounts(t, f.database))
}

// TestAccountChangedBetweenPrepareAndCommitIsPreparedAgain is the same seam for
// a posting account: an account version committed after validation makes the
// writer refuse the draft, and the attempt is decided again on the new facts.
func TestAccountChangedBetweenPrepareAndCommitIsPreparedAgain(t *testing.T) {
	t.Parallel()
	f, s, input := recurringFixture(t)
	ctx := context.Background()
	_, err := s.CreateTemplate(ctx, input)
	require.NoError(t, err)
	attempts := 0
	s.SetOccurrencePreparedForTest(func() {
		if attempts++; attempts > 1 {
			return
		}
		_, err := f.accountService.CloseAccount(ctx, AccountLifecycleInput{OwnerUserID: input.OwnerUserID, OriginType: "browser_api",
			AccountID: f.cashAccountID, EffectiveFrom: "2026-08-31", ClosedOn: "2026-08-31"})
		require.NoError(t, err)
	})
	result, err := s.GenerateDue(ctx, GenerateRecurringInput{OwnerUserID: input.OwnerUserID})
	require.NoError(t, err)
	assert.Equal(t, RecurringGenerationResult{Blocked: 1}, result)
	assert.Equal(t, 2, attempts)
	assert.Zero(t, recurringCounts(t, f.database)["transactions"])
}
