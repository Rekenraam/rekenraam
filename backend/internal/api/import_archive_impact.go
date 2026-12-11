package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"rekenraam/backend/internal/app"
)

type importArchiveImpactResponse struct {
	NewlyIneligibleRows     int  `json:"newly_ineligible_rows"`
	MayNeedReviewRows       int  `json:"may_need_review_rows"`
	AffectedBatches         int  `json:"affected_batches"`
	DividendDefaultsOmitted bool `json:"dividend_defaults_omitted"`
}

type referenceArchiveImpactResponse struct {
	PendingImports importArchiveImpactResponse `json:"pending_imports"`
}

func referenceArchiveImpact(logger *slog.Logger, authService *app.AuthService, importService *app.ImportService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := authenticatedOwner(w, r, logger, authService); !ok {
			return
		}
		query := r.URL.Query()
		id, err := strconv.ParseInt(query.Get("id"), 10, 64)
		if err != nil || id <= 0 {
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_FAILED", "reference id must be positive")
			return
		}
		result, err := importService.PendingImportArchiveImpact(r.Context(), query.Get("kind"), id, query.Get("effective_from"))
		if err != nil {
			if writeReferenceVersionError(w, err) {
				return
			}
			if errors.Is(err, app.ErrCategoryNotFound) || errors.Is(err, app.ErrPayeeNotFound) || errors.Is(err, app.ErrTagNotFound) {
				writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "reference not found")
				return
			}
			writeImportServiceError(w, r, logger, "read pending import archive impact", err)
			return
		}
		writeJSON(w, http.StatusOK, referenceArchiveImpactResponse{PendingImports: importArchiveImpactResponse(result)})
	}
}
