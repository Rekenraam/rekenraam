package db

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/exact"
)

// Rekenraam/rekenraam#78 review. The re-entry check verifies the version a
// request reviewed and then chooses the journal an unvoid restores in a later
// read. Chosen as "the latest non-voided version", versions another request
// appended in between (unvoid, edit, void again) won, and the refusal
// described a journal the request never saw. The source is now the latest
// non-voided version before the verified one: versions are append-only, so it
// is a fixed row for that version whenever it is read.
func TestUnvoidSourceIsBoundToTheVerifiedVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository, created, lifecycle := reentryVersionFixture(t)
	reviewed := lifecycle(repository.VoidTransaction, "transaction.void", created.VersionID)
	// Another request appends versions after the reviewed one.
	unvoided := lifecycle(repository.UnvoidTransaction, "transaction.unvoid", reviewed.VersionID)
	lifecycle(repository.VoidTransaction, "transaction.void", unvoided.VersionID)

	source, ok, err := reentryVersionID(ctx, repository.database, reviewed, ReentryUnvoid)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, created.VersionID, source, "the journal before the reviewed version, not the newest non-voided one")
	require.NotEqual(t, unvoided.VersionID, source)
}

type reentryLifecycle func(write func(context.Context, TransactionLifecycleParams) (TransactionRecord, error), operation string, expected int64) TransactionRecord

// reentryVersionFixture posts one balanced transaction and returns a helper
// that applies a lifecycle write to it.
func reentryVersionFixture(t *testing.T) (*TransactionRepository, TransactionRecord, reentryLifecycle) {
	t.Helper()
	ctx := context.Background()
	database, ownerID, currencyID := migratedInvestmentTestDatabase(t)
	accounts := []int64{createInvestmentTestAccount(t, database, currencyID), createInvestmentTestAccount(t, database, currencyID)}
	repository := NewTransactionRepository(database)
	created, err := repository.CreateTransaction(ctx, CreateTransactionParams{
		BookID: 1, ActorUserID: ownerID, OriginType: "browser_api", Operation: "transaction.create",
		CreatedAt: "2026-06-15T10:00:00Z", ChangeReason: "source bound",
		Spec: TransactionSpec{Status: "posted", TransactionKind: "ordinary", TransactionDate: "2026-06-15",
			MetadataJSON: "{}", JournalEntries: []JournalEntrySpec{{EntryDate: "2026-06-15", EntryKind: "ordinary",
				Postings: []PostingSpec{
					{LineKey: "a", AccountID: accounts[0], QuantityValue: exact.New(100), QuantityScale: 2, CommodityID: currencyID, ReconciliationStatus: "uncleared", MetadataJSON: "{}"},
					{LineKey: "b", AccountID: accounts[1], QuantityValue: exact.New(-100), QuantityScale: 2, CommodityID: currencyID, ReconciliationStatus: "uncleared", MetadataJSON: "{}"},
				}}}},
		AccountRuleDependencies: accountRuleDependenciesFor(t, database, accounts...),
	})
	require.NoError(t, err)
	lifecycle := reentryLifecycle(func(write func(context.Context, TransactionLifecycleParams) (TransactionRecord, error), operation string, expected int64) TransactionRecord {
		record, err := write(ctx, TransactionLifecycleParams{BookID: 1, TransactionID: created.ID, ActorUserID: ownerID,
			OriginType: "browser_api", Operation: operation, RecordedAt: "2026-06-15T11:00:00Z", ChangeReason: "probe",
			ExpectedVersionID: expected})
		require.NoError(t, err)
		return record
	})
	return repository, created, lifecycle
}

// Rekenraam/rekenraam#78 review. The reviewed version's journal is fixed, but whether it is
// still the version a request would restore is not. When another request
// moved the posting to an eligible date and voided it again after the version
// check, a refusal about the reviewed journal advised a needless repair; it
// now answers stale, so the browser reloads the newer version.
func TestReentryRefusalForAnOvertakenVersionIsStale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repository, created, lifecycle := reentryVersionFixture(t)
	reviewed := lifecycle(repository.VoidTransaction, "transaction.void", created.VersionID)
	refusal := PostingReentryIneligibleError{Blocker: PostingReentryBlocker{AccountID: 1, EntryDate: "2026-06-15", Rule: PostingReentryAccountClosed}}

	// While the reviewed version is current, the refusal stands.
	err := repository.confirmRefusalStillCurrent(ctx, reviewed, refusal)
	_, refused := errors.AsType[PostingReentryIneligibleError](err)
	require.True(t, refused, "a refusal about the current version is returned")

	unvoided := lifecycle(repository.UnvoidTransaction, "transaction.unvoid", reviewed.VersionID)
	lifecycle(repository.VoidTransaction, "transaction.void", unvoided.VersionID)
	require.ErrorIs(t, repository.confirmRefusalStillCurrent(ctx, reviewed, refusal), ErrTransactionVersionStale,
		"a refusal about an overtaken version answers stale")

	other := errors.New("read failed")
	require.Equal(t, other, repository.confirmRefusalStillCurrent(ctx, reviewed, other), "other errors pass through")
	require.NoError(t, repository.confirmRefusalStillCurrent(ctx, reviewed, nil), "a pass needs no extra read")
}
