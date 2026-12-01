package app

import (
	"context"
	"errors"
	"fmt"

	"rekenraam/backend/internal/db"
)

// PostingReentryIneligibleError refuses an unvoid or restore that would put a
// stored posting back in the ledger on a date its account or category does
// not accept (Rekenraam/rekenraam#78). The entry keeps its voided or soft-deleted state.
type PostingReentryIneligibleError struct {
	db.PostingReentryBlocker
	// RepairOn is the date a lifecycle change (reopen, restore) or an Allows
	// postings edit must carry to make the account accept the posting: the
	// entry date, or the owner's today when the entry is in the future, since
	// a reference change cannot be future-dated. Empty when no dated change can repair it: the account
	// has a version dated after RepairOn, before which a lifecycle change is
	// refused (#293), or the rule is not one a lifecycle change answers.
	// Changing the account today then does not reach the posting's date.
	RepairOn string
}

func (e PostingReentryIneligibleError) Error() string {
	if e.RepairOn != "" {
		return fmt.Sprintf("the account does not accept this entry's posting dated %s; make it accept postings with a change effective on %s, then try again", e.EntryDate, e.RepairOn)
	}
	return fmt.Sprintf("the account does not accept this entry's posting dated %s, and no change dated today reaches that date; the entry stays as it is", e.EntryDate)
}

func reentryAction(action LifecycleAction) (db.ReentryAction, bool) {
	switch action {
	case LifecycleUnvoid:
		return db.ReentryUnvoid, true
	case LifecycleRestore:
		return db.ReentryRestore, true
	default:
		return 0, false
	}
}

// requireReentryEligible refuses an unvoid or restore whose journal holds a
// posting its account version refuses on the posting's own entry date (Rekenraam/rekenraam#78).
// The lifecycle preview and the write both call it before the reconciliation
// guard, so they report the same refusal; the write asks again inside its
// transaction.
func (s *TransactionService) requireReentryEligible(ctx context.Context, transactionID int64, reviewedVersionID int64, action LifecycleAction) error {
	reentry, ok := reentryAction(action)
	if !ok {
		return nil
	}
	if err := s.repository.RequireReentryEligible(ctx, BookID, transactionID, reviewedVersionID, reentry); err != nil {
		return s.reentryRefusal(ctx, err)
	}
	return nil
}

// reentryRefusal turns the repository's refusal into the service's, deciding
// whether a dated lifecycle change can repair it. Any other error is mapped
// as a transaction write error.
func (s *TransactionService) reentryRefusal(ctx context.Context, err error) error {
	refusal, ok := errors.AsType[db.PostingReentryIneligibleError](err)
	if !ok {
		return mapTransactionDBError(err)
	}
	blocker := refusal.Blocker
	result := PostingReentryIneligibleError{PostingReentryBlocker: blocker}
	switch blocker.Rule {
	case db.PostingReentryAccountClosed, db.PostingReentryAccountArchived, db.PostingReentryAccountArchivedAfterClose,
		db.PostingReentryCategoryInactive, db.PostingReentryPostingsDisabled:
	default:
		return result
	}
	// A day the request already pinned is kept; otherwise this pins one.
	ctx, pinErr := s.settings.referenceContext(ctx, s.now())
	if pinErr != nil {
		return fmt.Errorf("resolve owner day for re-entry refusal: %w", pinErr)
	}
	today, todayErr := pinnedOwnerDay(ctx)
	if todayErr != nil {
		return todayErr
	}
	repairOn := min(blocker.EntryDate, today)
	if blocker.LatestEffectiveFrom <= repairOn {
		result.RepairOn = repairOn
	}
	return result
}
