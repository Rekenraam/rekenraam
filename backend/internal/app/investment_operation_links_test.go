package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/exact"
)

// Issue 337 (https://github.com/Rekenraam/rekenraam/issues/337): an operation
// link names the transaction version it was recorded on. Reconciling, clearing
// or reordering appends a version that changes no fact, so no reported figure
// may move. Readers that looked for the link on the current version stopped
// recognising the transaction as an investment.

// reconcileAll finishes a statement that covers every posting on the account
// through its date.
func (f *returnsFixture) reconcileAll(t *testing.T, accountID int64, statementDate string, cents int64) {
	t.Helper()
	f.reconcileCommodity(t, accountID, f.eurCommodityID, statementDate, cents, 2)
}

func (f *returnsFixture) reconcileCommodity(t *testing.T, accountID, commodityID int64, statementDate string, balance int64, scale int) {
	t.Helper()
	ctx := context.Background()
	session, err := f.transactionService.StartReconciliation(ctx, StartReconciliationInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: accountID, CommodityID: commodityID,
		StatementDate: statementDate, StatementBalanceValue: exact.New(balance), StatementBalanceScale: scale,
	})
	require.NoError(t, err)
	_, err = f.transactionService.UpdateReconciliationSelection(ctx, ReconciliationSelectionInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", SessionID: session.ID, PostingVersionIDs: candidateIDs(session)})
	require.NoError(t, err)
	_, err = f.transactionService.FinishReconciliation(ctx, FinishReconciliationInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", SessionID: session.ID, ChangeReason: "statement"})
	require.NoError(t, err)
}

func candidateIDs(session ReconciliationSession) []int64 {
	ids := []int64{}
	for _, candidate := range session.Candidates {
		ids = append(ids, candidate.PostingID)
	}
	return ids
}

// clearByHand marks the transaction's posting on the account cleared.
func (f *returnsFixture) clearByHand(t *testing.T, accountID int64, transaction Transaction) {
	t.Helper()
	posting := postingOn(t, transaction, accountID)
	_, err := f.transactionService.ChangePostingReconciliationStatus(context.Background(), ChangePostingReconciliationStatusInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: accountID, PostingVersionIDs: []int64{posting.ID},
		Status: "cleared", ChangeReason: "seen at the bank"})
	require.NoError(t, err)
}

func postingOn(t *testing.T, transaction Transaction, accountID int64) Posting {
	t.Helper()
	for _, entry := range transaction.JournalEntries {
		for _, posting := range entry.Postings {
			if posting.AccountID == accountID {
				return posting
			}
		}
	}
	require.Failf(t, "no posting", "transaction %d has none on account %d", transaction.ID, accountID)
	return Posting{}
}

// placeAfter moves the transaction after another one of the same day.
func (f *returnsFixture) placeAfter(t *testing.T, transactionID, anchorID int64) {
	t.Helper()
	_, err := f.transactionService.PlaceTransaction(context.Background(), PlaceTransactionInput{
		OwnerUserID: f.ownerUserID, OriginType: "browser_api", TransactionID: transactionID, AnchorTransactionID: anchorID, Position: "after"})
	require.NoError(t, err)
}

// transactionOn is the day's only transaction of a kind.
func (f *returnsFixture) transactionOn(t *testing.T, date, kind string) int64 {
	t.Helper()
	var id, count int64
	require.NoError(t, f.database.QueryRow(`SELECT COALESCE(MAX(v.transaction_id), 0), COUNT(*) FROM current_transaction_versions v
		WHERE v.transaction_date = ? AND v.transaction_kind = ?`, date, kind).Scan(&id, &count))
	require.EqualValuesf(t, 1, count, "%s transactions on %s", kind, date)
	return id
}

// linkWorkflows are the commands that append a version without changing a
// fact. Each acts on the transaction's posting on accountID.
var linkWorkflows = map[string]func(t *testing.T, f *returnsFixture, accountID, cents int64, transaction Transaction){
	"finished reconciliation": func(t *testing.T, f *returnsFixture, accountID, cents int64, _ Transaction) {
		f.reconcileAll(t, accountID, "2026-02-25", cents)
	},
	"cleared by hand": func(t *testing.T, f *returnsFixture, accountID, _ int64, transaction Transaction) {
		f.clearByHand(t, accountID, transaction)
	},
	"reordered within its day": func(t *testing.T, f *returnsFixture, _, _ int64, transaction Transaction) {
		f.placeAfter(t, transaction.ID, f.transactionOn(t, transaction.TransactionDate, "ordinary"))
	},
	"posting moved within its account day": func(t *testing.T, f *returnsFixture, accountID, _ int64, transaction Transaction) {
		_, err := f.transactionService.MovePosting(context.Background(), MovePostingInput{
			OwnerUserID: f.ownerUserID, OriginType: "browser_api", AccountID: accountID,
			PostingLineID: postingOn(t, transaction, accountID).PostingLineID, Direction: "later"})
		require.NoError(t, err)
	},
}

// reportedFigures are the reports that recognise an operation by its link.
type reportedFigures struct {
	NetWorth []NetWorthResult
	Returns  ReturnsResult
}

func (f *returnsFixture) reported(t *testing.T, days ...string) reportedFigures {
	t.Helper()
	figures := reportedFigures{Returns: f.read(t, "2026-02-01", "2026-02-25")}
	for _, day := range days {
		figures.NetWorth = append(figures.NetWorth, f.netWorthAt(t, day))
	}
	return figures
}

func (f *returnsFixture) requireNewVersion(t *testing.T, transaction Transaction) {
	t.Helper()
	var versionID int64
	require.NoError(t, f.database.QueryRow(`SELECT id FROM current_transaction_versions WHERE transaction_id = ?`, transaction.ID).Scan(&versionID))
	require.NotEqual(t, transaction.VersionID, versionID, "the workflow must append a version, or the case proves nothing")
}

func TestReportsKeepASettlingTradeAfterAVersionThatChangesNoFact(t *testing.T) {
	t.Parallel()
	for name, workflow := range linkWorkflows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReturnsFixture(t)
			trade := f.settledBuy(t, "2026-01-31", "2026-02-02", f.brokerCashID)
			// A neighbour on both days: 1 out on the trade day and 1 back on
			// the settlement day, so there is something to be placed after.
			f.post(t, "2026-01-31", f.cashAccountID, f.brokerCashID, 100)
			f.post(t, "2026-02-02", f.brokerCashID, f.cashAccountID, 100)

			days := []string{"2026-01-30", "2026-01-31", "2026-02-01", "2026-02-02"}
			before := f.reported(t, days...)
			requireUnsettled(t, f, before.NetWorth[1].Unsettled, map[int64]int64{f.brokerCashID: -100})

			workflow(t, f, f.brokerCashID, 0, trade)

			f.requireNewVersion(t, trade)
			require.Equal(t, before, f.reported(t, days...))
			requireInvestmentSelfCheckPasses(t, f.investmentsTestFixture)
		})
	}
}

func TestReportsKeepADividendReceivableAfterAVersionThatChangesNoFact(t *testing.T) {
	t.Parallel()
	for name, workflow := range linkWorkflows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReturnsFixture(t)
			f.price(t, "2026-02-10", 9800)
			f.price(t, "2026-02-20", 9800)
			f.dividendIntoAccount(t, f.cashAccountID)
			dividend, err := f.transactionService.Transaction(context.Background(), f.transactionOn(t, "2026-02-20", "investment"))
			require.NoError(t, err)
			f.post(t, "2026-02-20", f.cashAccountID, f.equityID, 100)

			days := []string{"2026-02-09", "2026-02-10", "2026-02-19", "2026-02-20"}
			before := f.reported(t, days...)
			requireUnsettled(t, f, before.NetWorth[1].Unsettled, map[int64]int64{f.cashAccountID: 20})
			requireReturnsAmount(t, 20, before.Returns.Withdrawals)

			workflow(t, f, f.cashAccountID, 892100, dividend)

			f.requireNewVersion(t, dividend)
			require.Equal(t, before, f.reported(t, days...))
			requireInvestmentSelfCheckPasses(t, f.investmentsTestFixture)
		})
	}
}

// The correction names the reconciled transaction, so the trade and its
// inverse must both be recognised or the trade counts on one side only.
func TestReversingAReconciledTradeRemovesItFromReportsOnce(t *testing.T) {
	t.Parallel()
	f := newReturnsFixture(t)
	days := []string{"2026-01-30", "2026-01-31", "2026-02-01", "2026-02-02"}
	without := f.reported(t, days...)

	trade := f.settledBuy(t, "2026-01-31", "2026-02-02", f.brokerCashID)
	f.reconcileAll(t, f.brokerCashID, "2026-02-25", 0)
	_, err := acknowledgedReverseBuy(context.Background(), f.investmentService, ReverseInvestmentBuyInput{
		OwnerUserID: f.ownerUserID, TransactionID: trade.ID, Reason: "entered twice", ReconciliationOverride: unboundOverride})
	require.NoError(t, err)

	after := f.reported(t, days...)
	for i, day := range days {
		assert.ElementsMatch(t, without.NetWorth[i].Totals, after.NetWorth[i].Totals, day)
		assert.Empty(t, after.NetWorth[i].Unsettled, day)
	}
	for name, amounts := range map[string][2]ReturnsAmount{
		"opening":       {without.Returns.OpeningValue, after.Returns.OpeningValue},
		"closing":       {without.Returns.ClosingValue, after.Returns.ClosingValue},
		"contributions": {without.Returns.Contributions, after.Returns.Contributions},
		"withdrawals":   {without.Returns.Withdrawals, after.Returns.Withdrawals},
	} {
		assert.Equal(t, amounts[0], amounts[1], name)
	}
	requireInvestmentSelfCheckPasses(t, f.investmentsTestFixture)
}

func TestSystemLabelSurvivesAVersionThatChangesNoFact(t *testing.T) {
	t.Parallel()
	f := newReturnsFixture(t)
	ctx := context.Background()
	_, err := f.investmentService.Split(ctx, splitInput(f.investmentsTestFixture, "2026-03-01", 2, 1))
	require.NoError(t, err)
	// Bought before the split, so the split posts an adjustment journal.
	f.settledBuy(t, "2026-02-01", "2026-02-01", f.brokerCashID)
	f.post(t, "2026-03-01", f.cashAccountID, f.equityID, 100)
	var adjustmentID int64
	require.NoError(t, f.database.QueryRow(`SELECT v.transaction_id FROM investment_operation_journal_links l
		JOIN transaction_versions v ON v.id = l.transaction_version_id WHERE l.role = 'split_adjustment'`).Scan(&adjustmentID))

	labels := func() (listed, registered string) {
		transaction, err := f.transactionService.Transaction(ctx, adjustmentID)
		require.NoError(t, err)
		list, err := f.transactionService.ListTransactions(ctx, ListTransactionsInput{})
		require.NoError(t, err)
		for _, item := range list.Transactions {
			if item.ID == adjustmentID {
				listed = item.SystemLabel
			}
		}
		require.Equal(t, transaction.SystemLabel, listed)
		register, err := f.transactionService.Register(ctx, f.holdingAccountID, ListTransactionsInput{})
		require.NoError(t, err)
		for _, entry := range register.Entries {
			if entry.TransactionID == adjustmentID {
				registered = entry.SystemLabel
			}
		}
		return listed, registered
	}
	requireLabels := func() {
		listed, registered := labels()
		require.Equal(t, "split_adjustment", listed)
		require.Equal(t, "split_adjustment", registered)
	}
	requireLabels()
	before, err := f.transactionService.Transaction(ctx, adjustmentID)
	require.NoError(t, err)
	f.placeAfter(t, adjustmentID, f.transactionOn(t, "2026-03-01", "ordinary"))
	f.requireNewVersion(t, before)
	requireLabels()
}

// Every reader keeps one operation per transaction, so a second one would be
// dropped without a sign.
func TestSelfCheckFindsATransactionLinkedToTwoOperations(t *testing.T) {
	t.Parallel()
	f := newReturnsFixture(t)
	trade := f.settledBuy(t, "2026-01-31", "2026-02-02", f.brokerCashID)
	f.clearByHand(t, f.brokerCashID, trade)
	requireInvestmentSelfCheckPasses(t, f.investmentsTestFixture)
	_, err := f.database.Exec(`INSERT INTO investment_operation_journal_links (book_id, operation_id, transaction_version_id, link_seq, role)
		SELECT o.book_id, o.id, v.id, 2, 'primary' FROM investment_operations o, current_transaction_versions v
		WHERE v.transaction_id = ? AND o.event_date = '2026-01-02'`, trade.ID)
	require.NoError(t, err)

	run, err := selfCheckOver(t, f.database).RunSelfCheck(context.Background(), "manual")
	require.NoError(t, err)
	check := resultFor(t, run, CheckInvestmentFoundation)
	require.Equal(t, SelfCheckFailed, check.Status)
	require.Contains(t, check.Summary, "transaction linked to more than one operation journal")
	require.Contains(t, check.Summary, fmt.Sprintf("transaction #%d", trade.ID), "the sample must name the transaction, not an operation with its number")
}
