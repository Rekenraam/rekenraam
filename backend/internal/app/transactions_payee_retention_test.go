package app

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// Archiving or renaming a payee stops new use, never an edit that keeps the
// transaction's assignment (https://github.com/Rekenraam/rekenraam/issues/66).
// Draft promotion and the imported-dividend repair restate the stored link,
// so they keep the saved snapshot too. The request table itself is
// TestTransactionEditKeepsItsPayeeSnapshot (api).

func renameAndArchivePayee(t *testing.T, payees *PayeeService, ownerUserID, payeeID int64) {
	t.Helper()
	ctx := context.Background()
	renamed := "Renamed after use"
	_, err := payees.UpdatePayee(ctx, UpdatePayeeInput{OwnerUserID: ownerUserID, OriginType: "browser_api", Operation: "payee.update", PayeeID: payeeID, Name: &renamed})
	require.NoError(t, err)
	_, err = payees.ArchivePayee(ctx, PayeeLifecycleInput{OwnerUserID: ownerUserID, OriginType: "browser_api", PayeeID: payeeID})
	require.NoError(t, err)
}

func TestDraftPromotionKeepsItsPayeeSnapshot(t *testing.T) {
	t.Parallel()
	f := newInvestmentsTestFixture(t)
	ctx := context.Background()
	payees := NewPayeeService(db.NewPayeeRepository(f.database), db.NewAccountRepository(f.database))
	payee, err := payees.CreatePayee(ctx, CreatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.create", Name: "Scheduled Landlord"})
	require.NoError(t, err)
	draftSpec := ordinaryEntry(f.cashAccountID, f.incomeAccountID, f.eurCommodityID, 5)
	draftSpec.Status = "draft"
	draftSpec.PayeeID = &payee.ID
	draft, err := f.transactionService.CreateTransaction(ctx, CreateTransactionInput{OwnerUserID: f.ownerUserID, OriginType: "scheduled", Spec: draftSpec})
	require.NoError(t, err)
	renameAndArchivePayee(t, payees, f.ownerUserID, payee.ID)

	_, err = f.transactionService.ReconciliationImpactForPost(ctx, f.ownerUserID, draft.ID)
	require.NoError(t, err, "the promotion preview restates the draft's own payee")
	posted, err := f.transactionService.PostTransaction(ctx, PostTransactionInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", TransactionID: draft.ID, ChangeReason: "promoted by the user",
	})
	require.NoError(t, err)
	require.Equal(t, "posted", posted.Status)
	require.NotNil(t, posted.PayeeID)
	require.Equal(t, payee.ID, *posted.PayeeID)
	require.Equal(t, "Scheduled Landlord", posted.PayeeName, "the draft's recorded name, not the renamed payee's")
}

func TestImportedDividendRepairKeepsItsPayeeSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var payees *PayeeService
	var payee Payee
	f, batch, rowID, transactionID, _ := legacyDividendFallbackWith(t, "100.00", true, func(f *investTestFixture, spec *TransactionInput) {
		payees = NewPayeeService(db.NewPayeeRepository(f.database), db.NewAccountRepository(f.database))
		var err error
		payee, err = payees.CreatePayee(ctx, CreatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.create", Name: "Broker Payer"})
		require.NoError(t, err)
		spec.PayeeID, spec.PayeeName = &payee.ID, ""
	})
	renameAndArchivePayee(t, payees, f.ownerUserID, payee.ID)

	current, err := f.importService.transactionService.Transaction(ctx, transactionID)
	require.NoError(t, err)
	require.Equal(t, "Broker Payer", current.PayeeName)
	input := ReviewImportDividendInput{OwnerUserID: f.ownerUserID, BatchID: batch, RowID: rowID, ExpectedTransactionVersionID: current.VersionID, Reason: "payer attribution only", Resolution: reviewedDividendResolution(f, "100.00", "0")}
	_, err = f.importService.ImportDividendReviewImpact(ctx, input)
	require.NoError(t, err)
	repaired, err := f.importService.ReviewImportDividend(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, repaired.PayeeID)
	require.Equal(t, payee.ID, *repaired.PayeeID)
	require.Equal(t, "Broker Payer", repaired.PayeeName)
}

// A draft saved with a free-text payee, whose name an active payee takes
// later, posts with the text it was saved with: promotion restates the draft,
// it does not match its name again (PR #111 review).
func TestDraftPromotionKeepsAFreeTextPayeeUnlinked(t *testing.T) {
	t.Parallel()
	f := newInvestmentsTestFixture(t)
	ctx := context.Background()
	draftSpec := ordinaryEntry(f.cashAccountID, f.incomeAccountID, f.eurCommodityID, 5)
	draftSpec.Status = "draft"
	draftSpec.PayeeName = "Corner Garage"
	draft, err := f.transactionService.CreateTransaction(ctx, CreateTransactionInput{OwnerUserID: f.ownerUserID, OriginType: "scheduled", Spec: draftSpec})
	require.NoError(t, err)
	require.Nil(t, draft.PayeeID)
	payees := NewPayeeService(db.NewPayeeRepository(f.database), db.NewAccountRepository(f.database))
	_, err = payees.CreatePayee(ctx, CreatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.create", Name: "corner garage"})
	require.NoError(t, err)

	posted, err := f.transactionService.PostTransaction(ctx, PostTransactionInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", TransactionID: draft.ID, ChangeReason: "promoted by the user",
	})
	require.NoError(t, err)
	require.Nil(t, posted.PayeeID, "promotion must not link the draft's free text to an active namesake")
	require.Equal(t, "Corner Garage", posted.PayeeName)
}

// The repair keeps the original transaction's payee whatever the staged
// resolution names, so a resolution still carrying the original's archived
// payee is not judged as a fresh link (PR #111 review).
func TestImportedDividendRepairIgnoresAnArchivedPayeeInTheResolution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var payees *PayeeService
	var payee Payee
	f, batch, rowID, transactionID, _ := legacyDividendFallbackWith(t, "100.00", true, func(f *investTestFixture, spec *TransactionInput) {
		payees = NewPayeeService(db.NewPayeeRepository(f.database), db.NewAccountRepository(f.database))
		var err error
		payee, err = payees.CreatePayee(ctx, CreatePayeeInput{OwnerUserID: f.ownerUserID, OriginType: "browser_api", Operation: "payee.create", Name: "Staged Payer"})
		require.NoError(t, err)
		spec.PayeeID, spec.PayeeName = &payee.ID, ""
	})
	renameAndArchivePayee(t, payees, f.ownerUserID, payee.ID)

	current, err := f.importService.transactionService.Transaction(ctx, transactionID)
	require.NoError(t, err)
	resolution := reviewedDividendResolution(f, "100.00", "0")
	resolution.PayeeID = &payee.ID
	input := ReviewImportDividendInput{OwnerUserID: f.ownerUserID, BatchID: batch, RowID: rowID, ExpectedTransactionVersionID: current.VersionID, Reason: "payer attribution only", Resolution: resolution}
	_, err = f.importService.ImportDividendReviewImpact(ctx, input)
	require.NoError(t, err)
	repaired, err := f.importService.ReviewImportDividend(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, repaired.PayeeID)
	require.Equal(t, payee.ID, *repaired.PayeeID)
	require.Equal(t, "Staged Payer", repaired.PayeeName)
}
