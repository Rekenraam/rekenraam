package db

import (
	"context"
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
	lifecycle := func(write func(context.Context, TransactionLifecycleParams) (TransactionRecord, error), operation string, expected int64) TransactionRecord {
		record, err := write(ctx, TransactionLifecycleParams{BookID: 1, TransactionID: created.ID, ActorUserID: ownerID,
			OriginType: "browser_api", Operation: operation, RecordedAt: "2026-06-15T11:00:00Z", ChangeReason: "probe",
			ExpectedVersionID: expected})
		require.NoError(t, err)
		return record
	}

	reviewed := lifecycle(repository.VoidTransaction, "transaction.void", created.VersionID)
	// Another request appends versions after the reviewed one.
	unvoided := lifecycle(repository.UnvoidTransaction, "transaction.unvoid", reviewed.VersionID)
	lifecycle(repository.VoidTransaction, "transaction.void", unvoided.VersionID)

	source, ok, err := reentryVersionID(ctx, database, reviewed, ReentryUnvoid)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, created.VersionID, source, "the journal before the reviewed version, not the newest non-voided one")
	require.NotEqual(t, unvoided.VersionID, source)
}
