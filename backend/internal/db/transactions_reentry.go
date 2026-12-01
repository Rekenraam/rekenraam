package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Why a stored posting cannot re-enter the ledger (Rekenraam/rekenraam#78). The values are stable
// API identifiers; the client explains each.
const (
	// PostingReentryNotOpen: no account version governs the entry date, or
	// the date is before the account opened. Nothing can be dated before an
	// account's first version, so no dated change repairs it.
	PostingReentryNotOpen = "not_open"
	// PostingReentryAccountInactive: the account was closed or archived on
	// the entry date.
	PostingReentryAccountInactive = "account_inactive"
	// PostingReentryCategoryInactive: the category was disabled before the
	// entry date. A disabled category keeps its disable day (#664).
	PostingReentryCategoryInactive = "category_inactive"
	// PostingReentryPostingRules: the version on the entry date takes no
	// postings at all, or not in this commodity or precision. These are
	// structural fields, which an account with posted activity keeps.
	PostingReentryPostingRules = "posting_rules"
)

// PostingReentryBlocker is the first stored posting, by entry date, that the
// account version governing its own entry date refuses: the posting an unvoid
// or restore would put back in the ledger against the rule every ledger write
// obeys (Rekenraam/rekenraam#78).
type PostingReentryBlocker struct {
	AccountID int64
	EntryDate string
	Rule      string
	// LatestEffectiveFrom is the account's latest version date. A lifecycle
	// change dated before it is refused (#293), so a repair dated on the entry
	// date exists only when this is not after it.
	LatestEffectiveFrom string
	// The account's current label parts, so the client names it the way
	// every list does (#597): the owner's name, else a built-in category's
	// or starter account's localized label, else its code.
	Name         sql.NullString
	Code         sql.NullString
	BuiltinKey   sql.NullString
	StarterKey   sql.NullString
	CurrencyCode sql.NullString
}

// PostingReentryIneligibleError refuses an unvoid or restore whose stored
// postings the ledger would no longer accept on their own entry dates (Rekenraam/rekenraam#78).
type PostingReentryIneligibleError struct {
	Blocker PostingReentryBlocker
}

func (e PostingReentryIneligibleError) Error() string {
	return fmt.Sprintf("account %d does not accept the posting dated %s (%s)", e.Blocker.AccountID, e.Blocker.EntryDate, e.Blocker.Rule)
}

// ReentryAction names a lifecycle change that can put a stored journal back
// in the ledger.
type ReentryAction int

const (
	ReentryUnvoid ReentryAction = iota + 1
	ReentryRestore
)

// unvoidSourceVersionSQL selects the version an unvoid restores: the latest
// version that is not voided. The write and its preview read the same one.
const unvoidSourceVersionSQL = `
	SELECT prior.id FROM transaction_versions prior
	WHERE prior.transaction_id = ? AND prior.status <> 'voided'
	ORDER BY prior.version_seq DESC, prior.id DESC LIMIT 1`

// reentryVersionID is the transaction version whose journal the action would
// put back in the ledger, or false when the action puts none back: an unvoid
// of a transaction that is not voided, a restore of one that is not
// soft-deleted, and a restore of a voided transaction, which only makes the
// voided record visible again.
func reentryVersionID(ctx context.Context, queryer rowQueryer, current TransactionRecord, action ReentryAction) (int64, bool, error) {
	switch action {
	case ReentryUnvoid:
		if current.DeletedAt.Valid || current.Status != "voided" {
			return 0, false, nil
		}
		var versionID int64
		if err := queryer.QueryRowContext(ctx, unvoidSourceVersionSQL, current.ID).Scan(&versionID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, false, ErrNotFound
			}
			return 0, false, fmt.Errorf("read unvoid source version: %w", err)
		}
		return versionID, true, nil
	case ReentryRestore:
		if !current.DeletedAt.Valid || current.Status != "posted" {
			return 0, false, nil
		}
		return current.VersionID, true, nil
	default:
		return 0, false, fmt.Errorf("unknown re-entry action %d", action)
	}
}

// requireReentryEligible refuses the action when the journal it would put back
// holds a posting that the account version governing its entry date refuses.
// It asks the posting_versions_account_version_valid trigger's question of
// postings that already exist: a restore inserts no posting version for the
// trigger to see, and an unvoid's insert would only fail with the trigger's
// anonymous error.
func requireReentryEligible(ctx context.Context, queryer rowQueryer, current TransactionRecord, action ReentryAction) error {
	versionID, ok, err := reentryVersionID(ctx, queryer, current, action)
	if err != nil || !ok {
		return err
	}
	blocker, found, err := firstIneligibleStoredPosting(ctx, queryer, versionID)
	if err != nil {
		return err
	}
	if found {
		return PostingReentryIneligibleError{Blocker: blocker}
	}
	return nil
}

// RequireReentryEligible is requireReentryEligible outside a write, for the
// lifecycle preview. The write asks again inside its own transaction, so an
// account change between the two is caught at commit.
func (r *TransactionRepository) RequireReentryEligible(ctx context.Context, bookID int64, transactionID int64, action ReentryAction) error {
	current, err := r.TransactionByIDIncludingDeleted(ctx, bookID, transactionID)
	if err != nil {
		return err
	}
	return requireReentryEligible(ctx, r.database, current, action)
}

func firstIneligibleStoredPosting(ctx context.Context, queryer rowQueryer, transactionVersionID int64) (PostingReentryBlocker, bool, error) {
	var blocker PostingReentryBlocker
	var asOfVersionID sql.NullInt64
	var openedOn sql.NullString
	var allowsPostings, commodityAllowed, scaleAllowed, isCategory sql.NullBool
	err := queryer.QueryRowContext(ctx, `
		SELECT
			pv.account_id,
			je.entry_date,
			av.id,
			av.opened_on,
			av.allows_postings = 1,
			(av.default_commodity_id IS NULL OR av.default_commodity_id = pv.commodity_id),
			(av.quantity_scale_override IS NULL OR pv.quantity_scale <= av.quantity_scale_override),
			CASE WHEN `+categoryAccountPredicate("kind_av")+` THEN 1 ELSE 0 END,
			latest.effective_from,
			latest.name,
			latest.code,
			json_extract(latest.metadata_json, '$.category.builtin_key'),
			`+accountStarterLabelColumnsSQL("latest")+`
		FROM journal_entries je
		JOIN posting_versions pv ON pv.journal_entry_id = je.id
		JOIN account_versions latest ON latest.id = (
			SELECT latest_av.id FROM account_versions latest_av
			WHERE latest_av.account_id = pv.account_id
			ORDER BY latest_av.effective_from DESC, latest_av.version_seq DESC LIMIT 1
		)
		LEFT JOIN account_versions av ON av.id = (
			SELECT asof_av.id FROM account_versions asof_av
			WHERE asof_av.account_id = pv.account_id AND asof_av.effective_from <= je.entry_date
			ORDER BY asof_av.effective_from DESC, asof_av.version_seq DESC LIMIT 1
		)
		JOIN account_versions kind_av ON kind_av.id = COALESCE(av.id, latest.id)
		WHERE je.transaction_version_id = ?
			AND (av.id IS NULL OR NOT `+versionAcceptsPostingSQL("av")+`)
		ORDER BY je.entry_date, je.id, pv.id
		LIMIT 1
	`, transactionVersionID).Scan(
		&blocker.AccountID,
		&blocker.EntryDate,
		&asOfVersionID,
		&openedOn,
		&allowsPostings,
		&commodityAllowed,
		&scaleAllowed,
		&isCategory,
		&blocker.LatestEffectiveFrom,
		&blocker.Name,
		&blocker.Code,
		&blocker.BuiltinKey,
		&blocker.StarterKey,
		&blocker.CurrencyCode,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PostingReentryBlocker{}, false, nil
	}
	if err != nil {
		return PostingReentryBlocker{}, false, fmt.Errorf("check stored postings for re-entry: %w", err)
	}
	switch {
	case !asOfVersionID.Valid || (openedOn.Valid && blocker.EntryDate < openedOn.String):
		blocker.Rule = PostingReentryNotOpen
	case !allowsPostings.Bool || !commodityAllowed.Bool || !scaleAllowed.Bool:
		blocker.Rule = PostingReentryPostingRules
	case isCategory.Bool:
		blocker.Rule = PostingReentryCategoryInactive
	default:
		blocker.Rule = PostingReentryAccountInactive
	}
	return blocker, true, nil
}
