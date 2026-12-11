package db

import (
	"context"
	"fmt"
)

type ImportArchiveCandidate struct {
	Row        ImportStagedRowRecord
	SourceKind string
}

// ListImportArchiveCandidates reads only open rows with a stored reference to
// the selected item. The application resolves which of those references are used.
func (r *ImportRepository) ListImportArchiveCandidates(ctx context.Context, bookID int64, kind string, id int64) ([]ImportArchiveCandidate, error) {
	rows, err := r.database.QueryContext(ctx, `
		SELECT s.batch_id, b.source_kind, s.normalized_json, s.resolution_json
		FROM import_batches b
		JOIN import_staged_rows s ON s.batch_id = b.id AND s.book_id = b.book_id
		WHERE b.book_id = ?
			AND b.status IN ('previewing', 'partially_committed', 'failed')
			AND s.commit_status IN ('pending', 'failed')
			AND s.dedupe_status NOT IN ('duplicate', 'excluded')
			AND CASE ?
				WHEN 'category' THEN
					json_extract(s.resolution_json, '$.category_id') = ?
					OR json_extract(s.resolution_json, '$.withholding_account_id') = ?
				WHEN 'payee' THEN json_extract(s.resolution_json, '$.payee_id') = ?
				WHEN 'tag' THEN EXISTS (
					SELECT 1 FROM json_each(s.resolution_json, '$.tag_ids') WHERE value = ?
				)
			END
	`, bookID, kind, id, id, id, id)
	if err != nil {
		return nil, fmt.Errorf("list import archive candidates: %w", err)
	}
	defer rows.Close()

	var candidates []ImportArchiveCandidate
	for rows.Next() {
		var candidate ImportArchiveCandidate
		if err := rows.Scan(&candidate.Row.BatchID, &candidate.SourceKind, &candidate.Row.NormalizedJSON, &candidate.Row.ResolutionJSON); err != nil {
			return nil, fmt.Errorf("scan import archive candidate: %w", err)
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func (r *ImportRepository) HasActiveDividendDefaultForAccount(ctx context.Context, bookID, accountID int64) (bool, error) {
	var exists bool
	err := r.database.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM dividend_defaults
			WHERE book_id = ? AND status = 'active'
				AND (income_account_id = ? OR withholding_account_id = ?)
		)
	`, bookID, accountID, accountID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check dividend default references: %w", err)
	}
	return exists, nil
}

func (r *ImportRepository) TagByID(ctx context.Context, bookID, id int64) (TagRecord, error) {
	return NewTagRepository(r.database).TagByID(ctx, bookID, id)
}
