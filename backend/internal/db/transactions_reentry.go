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
	// PostingReentryAccountClosed: the account was closed before the entry
	// date. A reopen repairs it.
	PostingReentryAccountClosed = "account_closed"
	// PostingReentryAccountArchived: the account was archived on the entry
	// date, which is on or before its close date. An archived account accepts
	// nothing; restoring it returns it to closed, which accepts the posting,
	// so a restore alone repairs it and the account stays closed.
	PostingReentryAccountArchived = "account_archived"
	// PostingReentryAccountArchivedAfterClose: the account was archived on
	// the entry date, which is after its close date, so a restore and then a
	// reopen repair it.
	PostingReentryAccountArchivedAfterClose = "account_archived_after_close"
	// PostingReentryCategoryInactive: the category was disabled before the
	// entry date. A disabled category keeps its disable day (#664).
	PostingReentryCategoryInactive = "category_inactive"
	// PostingReentryPostingsDisabled: the version on the entry date has
	// Allows postings turned off, which a category may do while only voided
	// or deleted entries use it (Rekenraam/rekenraam#86).
	PostingReentryPostingsDisabled = "postings_disabled"
	// PostingReentryPostingRules: the version on the entry date does not take
	// this commodity or precision. These are structural fields, which an
	// account with postings keeps, voided ones included.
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

// unvoidSourceVersionSQL selects the version an unvoid of the given voided
// version restores: the latest version before it that is not voided. The
// write and its preview read the same one. It is bounded by the verified
// version, not read as "the latest" at query time: versions are append-only,
// so for one verified version the answer is a fixed row, even when another
// request appends versions between the version check and this read.
const unvoidSourceVersionSQL = `
	SELECT prior.id FROM transaction_versions prior
	WHERE prior.transaction_id = ? AND prior.version_seq < ? AND prior.status <> 'voided'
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
		if err := queryer.QueryRowContext(ctx, unvoidSourceVersionSQL, current.ID, current.VersionSeq).Scan(&versionID); err != nil {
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
// lifecycle preview and the service's check before the guard. It is bound to
// the version the caller reviewed: if another request changed the transaction
// since, the answer is ErrTransactionVersionStale, as the write would give,
// not a refusal about a version the caller never saw. The write asks again
// inside its own transaction, so an account change between the two is caught
// at commit.
func (r *TransactionRepository) RequireReentryEligible(ctx context.Context, bookID int64, transactionID int64, reviewedVersionID int64, action ReentryAction) error {
	current, err := r.TransactionByIDIncludingDeleted(ctx, bookID, transactionID)
	if err != nil {
		return err
	}
	if err := requireExpectedVersionTx(reviewedVersionID, current); err != nil {
		return err
	}
	return r.confirmRefusalStillCurrent(ctx, current, requireReentryEligible(ctx, r.database, current, action))
}

// confirmRefusalStillCurrent turns an eligibility refusal about the verified
// version into ErrTransactionVersionStale when the transaction has moved on
// since: the refusal is true of a journal that is no longer the one the
// request would restore, and its repair advice could be needless (the newer
// version may be eligible as it is). Only a refusal pays for the extra read;
// a pass goes on to the write, whose own version check answers a stale one.
func (r *TransactionRepository) confirmRefusalStillCurrent(ctx context.Context, verified TransactionRecord, err error) error {
	if _, refused := errors.AsType[PostingReentryIneligibleError](err); !refused {
		return err
	}
	now, readErr := r.TransactionByIDIncludingDeleted(ctx, verified.BookID, verified.ID)
	if readErr != nil {
		return readErr
	}
	if staleErr := requireExpectedVersionTx(verified.VersionID, now); staleErr != nil {
		return staleErr
	}
	return err
}

func firstIneligibleStoredPosting(ctx context.Context, queryer rowQueryer, transactionVersionID int64) (PostingReentryBlocker, bool, error) {
	var blocker PostingReentryBlocker
	var asOfVersionID sql.NullInt64
	var openedOn, status, closedOn sql.NullString
	var allowsPostings, commodityAllowed, scaleAllowed, isCategory sql.NullBool
	err := queryer.QueryRowContext(ctx, `
		SELECT
			pv.account_id,
			je.entry_date,
			av.id,
			av.opened_on,
			av.status,
			av.closed_on,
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
		&status,
		&closedOn,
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
	blocker.Rule = reentryRule(blocker.EntryDate, asOfVersionID.Valid, openedOn, status.String, closedOn,
		allowsPostings.Bool, commodityAllowed.Bool && scaleAllowed.Bool, isCategory.Bool)
	return blocker, true, nil
}

// reentryRule names why the version governing entryDate refuses the posting,
// in the order a repair has to address them: nothing repairs a date before
// the account opened or a structural mismatch; a closed, archived or disabled
// status is repaired by a dated lifecycle change, and Allows postings by a
// dated edit. The checks mirror versionAcceptsPostingSQL.
func reentryRule(entryDate string, hasVersion bool, openedOn sql.NullString, status string, closedOn sql.NullString,
	allowsPostings bool, structureAccepts bool, isCategory bool) string {
	withinClosedOn := !closedOn.Valid || entryDate <= closedOn.String
	statusAccepts := withinClosedOn && (status == "active" ||
		(status == "closed" && closedOn.Valid) ||
		(status == "archived" && isCategory && closedOn.Valid))
	switch {
	case !hasVersion || (openedOn.Valid && entryDate < openedOn.String):
		return PostingReentryNotOpen
	case !structureAccepts:
		return PostingReentryPostingRules
	case !statusAccepts && isCategory:
		return PostingReentryCategoryInactive
	case !statusAccepts && status == "archived" && withinClosedOn && closedOn.Valid:
		return PostingReentryAccountArchived
	case !statusAccepts && status == "archived":
		return PostingReentryAccountArchivedAfterClose
	case !statusAccepts:
		return PostingReentryAccountClosed
	case !allowsPostings:
		return PostingReentryPostingsDisabled
	default:
		// The SQL refused a posting every check above accepts: report the
		// structure, which no dated change is claimed to repair.
		return PostingReentryPostingRules
	}
}
