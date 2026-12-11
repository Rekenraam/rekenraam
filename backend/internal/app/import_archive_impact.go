package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"rekenraam/backend/internal/db"
)

type ImportArchiveImpact struct {
	NewlyIneligibleRows     int
	MayNeedReviewRows       int
	AffectedBatches         int
	DividendDefaultsOmitted bool
}

func (s *ImportService) PendingImportArchiveImpact(ctx context.Context, kind string, id int64, effectiveFrom string) (ImportArchiveImpact, error) {
	var impact ImportArchiveImpact
	ctx, err := s.settings.referenceContext(ctx, s.now())
	if err != nil {
		return impact, err
	}

	var category db.PostingAccountRule
	active := false
	switch kind {
	case "category":
		today, err := pinnedOwnerDay(ctx)
		if err != nil {
			return impact, err
		}
		effectiveFrom, err = cleanEffectiveFrom(effectiveFrom, today)
		if err != nil {
			return impact, err
		}
		category, err = s.transactionService.repository.PostingAccountRule(ctx, BookID, id, today)
		if errors.Is(err, db.ErrNotFound) || (err == nil && !category.IsCategory) {
			return impact, ErrCategoryNotFound
		}
		if err != nil {
			return impact, err
		}
		if effectiveFrom < category.EffectiveFrom {
			return impact, categoryRepositoryError("check archive date", db.ReferenceVersionBackdatedError{LatestEffectiveFrom: category.EffectiveFrom})
		}
		active = category.Status == "active"
		impact.DividendDefaultsOmitted, err = s.repository.HasActiveDividendDefaultForAccount(ctx, BookID, id)
		if err != nil {
			return impact, err
		}
	case "payee":
		payee, err := s.transactionService.payeeRepository.PayeeByID(ctx, BookID, id)
		if errors.Is(err, db.ErrNotFound) {
			return impact, ErrPayeeNotFound
		}
		if err != nil {
			return impact, err
		}
		active = payee.Status == "active"
	case "tag":
		tag, err := s.repository.TagByID(ctx, BookID, id)
		if errors.Is(err, db.ErrNotFound) {
			return impact, ErrTagNotFound
		}
		if err != nil {
			return impact, err
		}
		active = tag.Status == "active"
	default:
		return impact, ValidationError{Message: "archive reference kind is invalid"}
	}
	if !active {
		return impact, nil
	}

	candidates, err := s.repository.ListImportArchiveCandidates(ctx, BookID, kind, id)
	if err != nil {
		return impact, err
	}
	archivedCategory := category
	archivedCategory.Status = "archived"
	archivedCategory.ClosedOn = sql.NullString{String: effectiveFrom, Valid: true}
	batches := make(map[int64]struct{})
	for _, candidate := range candidates {
		row := candidate.Row
		resolution, err := parseResolutionJSON(row.ResolutionJSON)
		if err != nil {
			return impact, fmt.Errorf("read staged resolution for archive warning: %w", err)
		}
		if resolution.Exclude || resolution.linksToExistingPosting() {
			continue
		}
		batch := db.ImportBatchRecord{SourceKind: candidate.SourceKind}
		if !accountScopedImportIdentity(batch.SourceKind, isCSVInvestmentRow(batch, row)) {
			if kind == "category" && resolution.TransferAccountID != nil {
				continue
			}
			impact.MayNeedReviewRows++
		} else {
			// Use the very transaction commit would build for a row imported as
			// new. Matching and other commit-time checks can still hold the row.
			spec, err := buildTransactionSpec(row, resolution)
			if err != nil || resolution.AccountID == 0 || !importArchiveChangesPosting(spec, kind, id, category, archivedCategory) {
				continue
			}
			impact.NewlyIneligibleRows++
		}
		batches[row.BatchID] = struct{}{}
	}
	impact.AffectedBatches = len(batches)
	return impact, nil
}

func importArchiveChangesPosting(spec TransactionInput, kind string, id int64, category, archivedCategory db.PostingAccountRule) bool {
	switch kind {
	case "tag":
		return slices.Contains(spec.TagIDs, id)
	case "payee":
		return spec.PayeeID != nil && *spec.PayeeID == id
	default:
		entry := spec.JournalEntries[0]
		// The requested archive date is on or after the current version,
		// so any row after the archive date would use that version today.
		if entry.EntryDate <= archivedCategory.ClosedOn.String || entry.EntryDate < category.OpenedOn ||
			!category.AcceptsPostingsOn(entry.EntryDate) || archivedCategory.AcceptsPostingsOn(entry.EntryDate) {
			return false
		}
		return slices.ContainsFunc(entry.Postings, func(posting PostingInput) bool { return posting.AccountID == id })
	}
}
