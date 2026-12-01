package app

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// Rekenraam/rekenraam#78. An unvoid or restore puts a stored journal back in the ledger, so the
// accounts must accept its postings on their own entry dates. The service asks
// before the reconciliation guard, as the lifecycle preview does; the write
// asks again inside its transaction, so an account change that lands after
// the preview (or after the service's own check) is caught at commit.

func closeCashAccount(t *testing.T, f *investmentsTestFixture, closedOn string) {
	t.Helper()
	_, err := f.accountService.CloseAccount(context.Background(), AccountLifecycleInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: f.cashAccountID,
		ClosedOn: closedOn, EffectiveFrom: closedOn,
	})
	require.NoError(t, err)
}

func softDeleteTransaction(t *testing.T, f *investmentsTestFixture, id int64) {
	t.Helper()
	_, err := f.transactionService.SoftDeleteTransaction(context.Background(), TransactionLifecycleInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", TransactionID: id, ChangeReason: "deleted",
	})
	require.NoError(t, err)
}

func TestReentryEligibilityChangedAfterPreviewIsCheckedAtCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	for _, tc := range []struct {
		name  string
		park  func(t *testing.T, f *investmentsTestFixture, id int64)
		write func(f *investmentsTestFixture, id int64, versionID int64) error
		state func(t *testing.T, record db.TransactionRecord)
	}{
		{
			name: "unvoid",
			park: func(t *testing.T, f *investmentsTestFixture, id int64) { voidTransaction(t, f, id) },
			write: func(f *investmentsTestFixture, id int64, versionID int64) error {
				_, err := f.transactionService.repository.UnvoidTransaction(ctx, db.TransactionLifecycleParams{
					BookID: BookID, TransactionID: id, ActorUserID: f.ownerUserID, OriginType: "browser_api",
					Operation: "transaction.unvoid", RecordedAt: "2026-09-13T12:00:00Z", ChangeReason: "unvoided",
					ExpectedVersionID: versionID,
				})
				return err
			},
			state: func(t *testing.T, record db.TransactionRecord) {
				assert.Equal(t, "voided", record.Status, "a refused unvoid leaves the entry voided")
			},
		},
		{
			name: "restore",
			park: func(t *testing.T, f *investmentsTestFixture, id int64) { softDeleteTransaction(t, f, id) },
			write: func(f *investmentsTestFixture, id int64, versionID int64) error {
				_, err := f.transactionService.repository.SetTransactionDeleted(ctx, db.SetTransactionDeletedParams{
					BookID: BookID, TransactionID: id, ActorUserID: f.ownerUserID, OriginType: "browser_api",
					Operation: "transaction.restore", RecordedAt: "2026-09-13T12:00:00Z", ChangeReason: "restored",
					ExpectedVersionID: versionID, Deleted: false,
				})
				return err
			},
			state: func(t *testing.T, record db.TransactionRecord) {
				assert.True(t, record.DeletedAt.Valid, "a refused restore leaves the entry soft-deleted")
				assert.Equal(t, "posted", record.Status)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newInvestmentsTestFixture(t)
			posted := postEUR(t, f, "2026-03-10", 10)
			tc.park(t, f, posted.ID)

			action := LifecycleUnvoid
			if tc.name == "restore" {
				action = LifecycleRestore
			}
			_, err := f.transactionService.ReconciliationImpactForLifecycle(ctx, f.ownerUserID, posted.ID, action)
			require.NoError(t, err, "the preview admits the re-entry while the account is open")
			parked, err := f.transactionService.repository.TransactionByIDIncludingDeleted(ctx, BookID, posted.ID)
			require.NoError(t, err)
			auditsBefore := auditEventCount(t, f)

			// Between the preview and the write the account closes before the
			// posting's date, which no voided or deleted entry prevents.
			closeCashAccount(t, f, "2026-03-01")

			err = tc.write(f, posted.ID, parked.VersionID)
			refusal, ok := errors.AsType[db.PostingReentryIneligibleError](err)
			require.Truef(t, ok, "the write refuses the re-entry itself, got %v", err)
			assert.Equal(t, f.cashAccountID, refusal.Blocker.AccountID)
			assert.Equal(t, "2026-03-10", refusal.Blocker.EntryDate)
			assert.Equal(t, db.PostingReentryAccountClosed, refusal.Blocker.Rule)
			assert.Equal(t, "2026-03-01", refusal.Blocker.LatestEffectiveFrom)

			after, err := f.transactionService.repository.TransactionByIDIncludingDeleted(ctx, BookID, posted.ID)
			require.NoError(t, err)
			assert.Equal(t, parked.VersionID, after.VersionID, "no version is appended")
			tc.state(t, after)
			assert.Equal(t, auditsBefore+1, auditEventCount(t, f), "only the account close was audited")
		})
	}
}

func TestRestoringADeletedVoidedEntryKeepsItVoidedWhateverItsAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newInvestmentsTestFixture(t)
	posted := postEUR(t, f, "2026-03-10", 10)
	voidTransaction(t, f, posted.ID)
	softDeleteTransaction(t, f, posted.ID)
	closeCashAccount(t, f, "2026-03-01")

	impact, err := f.transactionService.ReconciliationImpactForLifecycle(ctx, f.ownerUserID, posted.ID, LifecycleRestore)
	require.NoError(t, err)
	assert.Empty(t, impact.AffectedCheckpoints)
	restored, err := f.transactionService.RestoreTransaction(ctx, TransactionLifecycleInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", TransactionID: posted.ID, ChangeReason: "restored",
	})
	require.NoError(t, err, "a voided record puts nothing back in the ledger")
	assert.Equal(t, "voided", restored.Status)
	assert.Empty(t, restored.DeletedAt)

	// The unvoid that would put it back is the step refused, with its repair.
	_, err = f.transactionService.UnvoidTransaction(ctx, TransactionLifecycleInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", TransactionID: posted.ID, ChangeReason: "unvoided",
	})
	refusal, ok := errors.AsType[PostingReentryIneligibleError](err)
	require.Truef(t, ok, "got %v", err)
	assert.Equal(t, "2026-03-10", refusal.RepairOn)
}

// The service checks eligibility before the reconciliation guard, outside
// the write. It must answer for the version the request reviewed: when
// another request has unvoided, re-voided and closed the account in between,
// the caller needs the stale-version answer that makes the browser reload,
// not a refusal about a version it never saw.
func TestReentryPrecheckIsBoundToTheReviewedVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newInvestmentsTestFixture(t)
	posted := postEUR(t, f, "2026-03-10", 10)
	voidTransaction(t, f, posted.ID)
	reviewed, err := f.transactionService.repository.TransactionByIDIncludingDeleted(ctx, BookID, posted.ID)
	require.NoError(t, err)

	// Meanwhile another request unvoids, voids again and closes the account.
	unvoidTransaction(t, f, posted.ID)
	voidTransaction(t, f, posted.ID)
	closeCashAccount(t, f, "2026-03-01")

	err = f.transactionService.requireReentryEligible(ctx, posted.ID, reviewed.VersionID, LifecycleUnvoid)
	require.ErrorIs(t, err, ErrTransactionVersionStale)
	_, ineligible := errors.AsType[PostingReentryIneligibleError](err)
	assert.False(t, ineligible, "a stale request is told to reload, not given another version's refusal")

	current, err := f.transactionService.repository.TransactionByIDIncludingDeleted(ctx, BookID, posted.ID)
	require.NoError(t, err)
	err = f.transactionService.requireReentryEligible(ctx, posted.ID, current.VersionID, LifecycleUnvoid)
	_, ineligible = errors.AsType[PostingReentryIneligibleError](err)
	assert.Truef(t, ineligible, "the current version still gets the eligibility refusal, got %v", err)
}
