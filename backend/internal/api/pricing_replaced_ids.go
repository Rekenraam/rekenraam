package api

import (
	"log/slog"
	"net/http"

	"rekenraam/backend/internal/app"
)

type replacedIDPriceInUseResponse struct {
	ProviderSeriesID string `json:"provider_series_id"`
	ValuationDate    string `json:"valuation_date"`
}

type replacedIDPricesResponse struct {
	SourceID           int64                      `json:"source_id"`
	SourceName         string                     `json:"source_name"`
	Identifier         string                     `json:"identifier"`
	ProviderSeriesID   string                     `json:"provider_series_id"`
	PriceCount         int                        `json:"price_count"`
	AffectedCount      int                        `json:"affected_count"`
	FirstValuationDate string                     `json:"first_valuation_date"`
	LastValuationDate  string                     `json:"last_valuation_date"`
	LatestPrices       []priceObservationResponse `json:"latest_prices"`
	Token              string                     `json:"token"`
}

type replacedIDPricesListResponse struct {
	ReplacedIDs []replacedIDPricesResponse `json:"replaced_ids"`
}

type replacedIDPricesVoidRequest struct {
	CommodityID      int64  `json:"commodity_id"`
	SourceID         int64  `json:"source_id"`
	ProviderSeriesID string `json:"provider_series_id"`
	ExpectedImpact   string `json:"expected_impact"`
	VoidReason       string `json:"void_reason"`
}

type replacedIDPricesVoidResponse struct {
	VoidedCount int `json:"voided_count"`
}

func listReplacedIDPrices(logger *slog.Logger, authService *app.AuthService, pricingService *app.PricingService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := authenticatedOwner(w, r, logger, authService); !ok {
			return
		}
		commodityID, ok := parseOptionalPositiveInt64(w, r.URL.Query().Get("commodity_id"), "commodity id")
		if !ok {
			return
		}
		groups, err := pricingService.ReplacedIDPrices(r.Context(), commodityID)
		if err != nil {
			writePricingServiceError(w, r, logger, "list replaced ID prices", err)
			return
		}
		response := replacedIDPricesListResponse{ReplacedIDs: make([]replacedIDPricesResponse, 0, len(groups))}
		for _, group := range groups {
			response.ReplacedIDs = append(response.ReplacedIDs, replacedIDPricesResponse{SourceID: group.SourceID, SourceName: group.SourceName, Identifier: group.Identifier, ProviderSeriesID: group.ProviderSeriesID,
				PriceCount: group.PriceCount, AffectedCount: group.AffectedCount, FirstValuationDate: group.FirstValuationDate, LastValuationDate: group.LastValuationDate,
				LatestPrices: toPriceObservationResponses(group.LatestPrices), Token: group.Token})
		}
		writeJSON(w, http.StatusOK, response)
	}
}

func voidReplacedIDPrices(logger *slog.Logger, authService *app.AuthService, pricingService *app.PricingService, options HandlerOptions) http.HandlerFunc {
	return requireAuthenticatedMutation(logger, authService, options, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, ok := authenticatedMutationOwner(w, r)
		if !ok {
			return
		}
		var request replacedIDPricesVoidRequest
		if err := decodeJSONBody(r, &request); err != nil {
			writeDecodeError(w, err)
			return
		}
		voided, err := pricingService.VoidReplacedIDPrices(r.Context(), app.VoidReplacedIDPricesInput{
			OwnerUserID: owner.ID, AuthSessionID: authenticatedSessionID(r), RequestID: RequestIDFromContext(r.Context()),
			CommodityID: request.CommodityID, SourceID: request.SourceID, ProviderSeriesID: request.ProviderSeriesID,
			ExpectedImpact: request.ExpectedImpact, VoidReason: request.VoidReason,
		})
		if err != nil {
			writePricingServiceError(w, r, logger, "void replaced ID prices", err)
			return
		}
		writeJSON(w, http.StatusOK, replacedIDPricesVoidResponse{VoidedCount: voided})
	}))
}
