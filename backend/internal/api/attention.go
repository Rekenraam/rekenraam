package api

import (
	"log/slog"
	"net/http"
	"time"

	"rekenraam/backend/internal/app"
)

type attentionSourceResponse struct {
	DividendReviewCount *int   `json:"dividend_review_count,omitempty"`
	ID                  string `json:"id"`
	Unit                string `json:"unit"`
	State               string `json:"state"`
	Status              string `json:"status"`
	Count               *int   `json:"count"`
	MissingCount        *int   `json:"missing_count,omitempty"`
	StaleCount          *int   `json:"stale_count,omitempty"`
	OldestStaleDate     string `json:"oldest_stale_date,omitempty"`
	MissingCode         string `json:"missing_code,omitempty"`
	StaleCode           string `json:"stale_code,omitempty"`
	Failed              bool   `json:"failed"`
	ErrorCode           string `json:"error_code,omitempty"`
}
type attentionNoteResponse struct {
	ID                 string  `json:"id"`
	State              string  `json:"state"`
	Count              *int    `json:"count"`
	NeverCount         *int    `json:"never_count"`
	OutOfDateAfterDays int     `json:"out_of_date_after_days"`
	OldestDate         *string `json:"oldest_date"`
	ErrorCode          string  `json:"error_code,omitempty"`
}
type attentionRunResponse struct {
	LastSuccessAt *string `json:"last_success_at"`
	LastFailureAt *string `json:"last_failure_at"`
	LatestStatus  string  `json:"latest_status"`
	Running       bool    `json:"running"`
}
type attentionBackupStatusResponse struct {
	attentionRunResponse
	Enabled             bool   `json:"enabled"`
	RetentionCount      int    `json:"retention_count"`
	RetentionMaxAgeDays *int64 `json:"retention_max_age_days"`
}
type attentionMarketSourceStatusResponse struct {
	attentionRunResponse
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Prices  bool   `json:"prices"`
	FXRates bool   `json:"fx_rates"`
}
type attentionConnectionStatusResponse struct {
	attentionRunResponse
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	SourceKind string `json:"source_kind"`
}
type attentionStatusResponse struct {
	State         string                                `json:"state"`
	ErrorCode     string                                `json:"error_code,omitempty"`
	TimeZone      string                                `json:"time_zone"`
	Backups       *attentionBackupStatusResponse        `json:"backups"`
	SelfCheck     *attentionRunResponse                 `json:"self_check"`
	Refresh       *attentionRunResponse                 `json:"refresh"`
	MarketSources []attentionMarketSourceStatusResponse `json:"market_sources"`
	Connections   []attentionConnectionStatusResponse   `json:"connections"`
	// StagedFileBatches is null when the status could not be read.
	StagedFileBatches *int `json:"staged_file_batches"`
}
type attentionResponse struct {
	CheckedAt   string                    `json:"checked_at"`
	TotalKnown  int                       `json:"total_known"`
	Complete    bool                      `json:"complete"`
	HasFailures bool                      `json:"has_failures"`
	Sources     []attentionSourceResponse `json:"sources"`
	Notes       []attentionNoteResponse   `json:"notes"`
	Status      attentionStatusResponse   `json:"status"`
}

func attentionRunJSON(run app.AttentionRun) attentionRunResponse {
	return attentionRunResponse{LastSuccessAt: nonEmptyString(run.LastSuccessAt), LastFailureAt: nonEmptyString(run.LastFailureAt), LatestStatus: run.LatestStatus, Running: run.Running}
}

func attentionStatusJSON(r *http.Request, logger *slog.Logger, status app.AttentionStatus) attentionStatusResponse {
	response := attentionStatusResponse{State: "ready", TimeZone: status.TimeZone, MarketSources: []attentionMarketSourceStatusResponse{}, Connections: []attentionConnectionStatusResponse{}}
	if status.Err != nil {
		logger.ErrorContext(r.Context(), "read attention status", slog.Any("err", status.Err))
		response.State, response.ErrorCode = "error", "INTERNAL_ERROR"
		return response
	}
	staged := status.StagedFileBatches
	response.StagedFileBatches = &staged
	selfCheck := attentionRunJSON(status.SelfCheck)
	response.SelfCheck = &selfCheck
	refresh := attentionRunJSON(status.Refresh)
	response.Refresh = &refresh
	response.Backups = &attentionBackupStatusResponse{attentionRunResponse: attentionRunJSON(status.Backups.AttentionRun), Enabled: status.Backups.Enabled, RetentionCount: status.Backups.RetentionCount, RetentionMaxAgeDays: status.Backups.RetentionMaxAgeDays}
	for _, source := range status.MarketSources {
		response.MarketSources = append(response.MarketSources, attentionMarketSourceStatusResponse{attentionRunResponse: attentionRunJSON(source.AttentionRun), ID: source.ID, Name: source.Name, Prices: source.Prices, FXRates: source.FXRates})
	}
	for _, connection := range status.Connections {
		response.Connections = append(response.Connections, attentionConnectionStatusResponse{attentionRunResponse: attentionRunJSON(connection.AttentionRun), ID: connection.ID, Name: connection.Name, SourceKind: connection.SourceKind})
	}
	return response
}

func attentionRead(logger *slog.Logger, auth *app.AuthService, service *app.AttentionService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, ok := authenticatedOwner(w, r, logger, auth)
		if !ok {
			return
		}
		result := service.Read(r.Context(), owner.ID)
		response := attentionResponse{CheckedAt: result.CheckedAt.Format(time.RFC3339), TotalKnown: result.TotalKnown, Complete: result.Complete, HasFailures: result.HasFailures, Sources: []attentionSourceResponse{}, Notes: []attentionNoteResponse{}, Status: attentionStatusJSON(r, logger, result.Status)}
		for _, note := range result.Notes {
			item := attentionNoteResponse{ID: note.ID, State: note.State, Count: note.Count, NeverCount: note.NeverCount, OutOfDateAfterDays: note.OutOfDateAfterDays, OldestDate: nonEmptyString(note.OldestDate)}
			if note.Err != nil {
				item.ErrorCode = "INTERNAL_ERROR"
				logger.ErrorContext(r.Context(), "read attention note", slog.String("note", note.ID), slog.Any("err", note.Err))
			}
			response.Notes = append(response.Notes, item)
		}
		for _, source := range result.Sources {
			item := attentionSourceResponse{DividendReviewCount: source.DividendReviewCount, ID: source.ID, Unit: source.Unit, State: source.State, Status: source.Status, Count: source.Count, MissingCount: source.MissingCount, StaleCount: source.StaleCount, OldestStaleDate: source.OldestStaleDate, MissingCode: source.MissingCode, StaleCode: source.StaleCode, Failed: source.Failed}
			if source.Err != nil {
				item.ErrorCode = "INTERNAL_ERROR"
				logger.ErrorContext(r.Context(), "read attention source", slog.String("source", source.ID), slog.Any("err", source.Err))
			}
			response.Sources = append(response.Sources, item)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, response)
	}
}
