package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/379
func TestReplacedIDPrices_ListedReportedAndVoidedOverHTTP(t *testing.T) {
	t.Parallel()
	handler, database := newSetupTestHandler(t)
	f := bootstrapPricingAPITest(t, handler)
	request := func(method, path string, body any, status int, target any) {
		t.Helper()
		csrf := f.csrfToken
		if method == http.MethodGet {
			csrf = ""
		}
		res := doPricingRequest(t, handler, f.sessionCookie, csrf, method, path, body, status)
		if target != nil {
			require.NoError(t, json.NewDecoder(res.Body).Decode(target))
		}
	}
	var coin investmentInstrumentResponse
	request(http.MethodPost, "/api/v1/investments/instruments", investmentInstrumentRequest{CommodityCode: "CRYPTO-ETH", InstrumentType: "crypto", DisplayName: "Ether", Symbol: "ETH",
		QuantityScale: 8, PriceScale: 8, Identifiers: json.RawMessage(`{"coingecko_id":"bitcoin"}`), Metadata: json.RawMessage(`{}`)}, http.StatusCreated, &coin)
	var sourceID int64
	require.NoError(t, database.QueryRow(`SELECT id FROM market_data_sources WHERE code='coingecko'`).Scan(&sourceID))
	price := func(providerID, observationID, date string, value int64, manual bool) priceObservationResponse {
		t.Helper()
		body := priceObservationRequest{BaseCommodityID: coin.CommodityID, QuoteCommodityID: f.eurCommodity, QuoteType: "spot_mid", AdjustmentBasis: "raw", PriceValue: value, ValuationDate: date,
			SourceID: &sourceID, ProviderSeriesID: providerID, ProviderObservationID: observationID, Derivation: json.RawMessage(`{}`), SeriesMetadata: json.RawMessage(`{}`), Metadata: json.RawMessage(`{}`)}
		if manual {
			body.QuoteType, body.IsManual, body.SourceID, body.ProviderSeriesID, body.ProviderObservationID = "manual", true, nil, "", ""
		}
		var created priceObservationResponse
		request(http.MethodPost, "/api/v1/pricing/prices", body, http.StatusCreated, &created)
		return created
	}
	price("bitcoin", "quote:a", "2025-06-10", 64000, false)
	wrong := price("bitcoin", "quote:b", "2025-06-12", 65000, false)
	price("ethereum", "quote:c", "2025-06-11", 3000, false)
	own := price("", "", "2025-06-10", 2900, true)
	_, err := database.Exec(`INSERT INTO pricing_refresh_state (book_id, base_commodity_id, quote_commodity_id, source_id, last_success_date, updated_at) VALUES (1,?,?,?,'2025-06-11','2025-06-12T12:00:00Z')`, coin.CommodityID, f.eurCommodity, sourceID)
	require.NoError(t, err)

	path := "/api/v1/pricing/replaced-ids?commodity_id=" + itoa(coin.CommodityID)
	health := func() *replacedIDPriceInUseResponse {
		t.Helper()
		var response pricingSourceHealthListResponse
		request(http.MethodGet, "/api/v1/pricing/source-health", nil, http.StatusOK, &response)
		require.Len(t, response.Sources, 1)
		assert.Equal(t, "ok", response.Sources[0].Status)
		return response.Sources[0].ReplacedIDPrice
	}
	instrument := "/api/v1/investments/instruments/" + itoa(coin.ID)
	useID := func(id string) {
		t.Helper()
		request(http.MethodPatch, instrument, map[string]any{"commodity_code": "CRYPTO-ETH", "instrument_type": "crypto", "display_name": "Ether", "symbol": "ETH", "quantity_scale": 8, "price_scale": 8,
			"quote_identifiers": map[string]string{"coingecko_id": id}}, http.StatusOK, nil)
	}
	useID("ethereum")

	var list replacedIDPricesListResponse
	request(http.MethodGet, path, nil, http.StatusOK, &list)
	require.Len(t, list.ReplacedIDs, 1)
	group := list.ReplacedIDs[0]
	assert.Equal(t, []any{sourceID, "bitcoin", 2, 2, "2025-06-10", "2025-06-12"}, []any{group.SourceID, group.ProviderSeriesID, group.PriceCount, group.AffectedCount, group.FirstValuationDate, group.LastValuationDate})
	require.Len(t, group.LatestPrices, 2)
	assert.Equal(t, wrong.ID, group.LatestPrices[0].ID)
	assert.Equal(t, &replacedIDPriceInUseResponse{ProviderSeriesID: "bitcoin", ValuationDate: "2025-06-12"}, health())

	void := replacedIDPricesVoidRequest{CommodityID: coin.CommodityID, SourceID: sourceID, ProviderSeriesID: "bitcoin", ExpectedImpact: group.Token, VoidReason: "wrong coin"}
	const voidPath = "/api/v1/pricing/replaced-ids/void"
	var refusal errorResponse
	useID("bitcoin")
	request(http.MethodPost, voidPath, void, http.StatusConflict, &refusal)
	assert.Equal(t, "PRICE_IMPACT_STALE", refusal.Error.Code, "the ID is the current one again")
	useID("ethereum")
	blank := void
	blank.VoidReason = " "
	request(http.MethodPost, voidPath, blank, http.StatusBadRequest, nil)
	doPricingRequest(t, handler, f.sessionCookie, "", http.MethodPost, voidPath, void, http.StatusForbidden)

	var voided replacedIDPricesVoidResponse
	request(http.MethodPost, voidPath, void, http.StatusOK, &voided)
	assert.Equal(t, 2, voided.VoidedCount)
	request(http.MethodPost, voidPath, void, http.StatusConflict, &refusal)
	assert.Equal(t, "PRICE_IMPACT_STALE", refusal.Error.Code)

	request(http.MethodGet, path, nil, http.StatusOK, &list)
	assert.Empty(t, list.ReplacedIDs)
	assert.Nil(t, health())
	var history priceHistoryResponse
	request(http.MethodGet, "/api/v1/pricing/history?base_commodity_id="+itoa(coin.CommodityID)+"&quote_commodity_id="+itoa(f.eurCommodity)+"&include_voided=true", nil, http.StatusOK, &history)
	reasons := map[int64]string{}
	for _, entry := range history.Prices {
		reasons[entry.ID] = entry.VoidReason
	}
	assert.Len(t, reasons, 4)
	assert.Equal(t, "wrong coin", reasons[wrong.ID])
	assert.Empty(t, reasons[own.ID])

	for _, invalid := range []string{"", "?commodity_id=0", "?commodity_id=x"} {
		request(http.MethodGet, "/api/v1/pricing/replaced-ids"+invalid, nil, http.StatusBadRequest, nil)
	}
}
