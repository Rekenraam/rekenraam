package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/app"
	"rekenraam/backend/internal/db"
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
	// quote stores a price the way the quote refresh does, under the latest ID;
	// price adds one over
	// the API, which can carry the same source and IDs.
	pricing := db.NewPricingRepository(database)
	quote := func(providerID, observationID, date string, value int64) int64 {
		t.Helper()
		record, _, err := pricing.StoreProviderQuote(db.WithReferenceDate(context.Background(), "2999-01-01"), db.CreatePriceObservationParams{BookID: app.BookID, ActorUserID: 1, OriginType: "internal",
			Operation: db.QuoteRefreshStoreOperation, CreatedAt: "2025-06-12T12:00:00Z", ChangeReason: "refreshed instrument quote", Spec: db.PriceObservationSpec{
				BaseCommodityID: coin.CommodityID, QuoteCommodityID: f.eurCommodity, QuoteType: "spot_mid", AdjustmentBasis: "raw", PriceValue: value, BaseQuantityValue: 1, ValuationDate: date,
				SourceID: sql.NullInt64{Int64: sourceID, Valid: true}, ProviderSeriesID: providerID, ProviderObservationID: observationID, DerivationJSON: "{}", SeriesMetadataJSON: "{}", MetadataJSON: "{}"}}, observationID)
		require.NoError(t, err)
		return record.ID
	}
	price := func(body priceObservationRequest) int64 {
		t.Helper()
		body.BaseCommodityID, body.QuoteCommodityID, body.AdjustmentBasis, body.PriceValue, body.ValuationDate = coin.CommodityID, f.eurCommodity, "raw", 2900, "2025-06-10"
		body.Derivation, body.SeriesMetadata, body.Metadata = json.RawMessage(`{}`), json.RawMessage(`{}`), json.RawMessage(`{}`)
		var created priceObservationResponse
		request(http.MethodPost, "/api/v1/pricing/prices", body, http.StatusCreated, &created)
		return created.ID
	}
	quote("bitcoin", "quote:a", "2025-06-10", 64000)
	wrong := quote("bitcoin", "quote:b", "2025-06-12", 65000)
	own := price(priceObservationRequest{QuoteType: "manual", IsManual: true})
	entered := price(priceObservationRequest{QuoteType: "spot_mid", SourceID: &sourceID, ProviderSeriesID: "bitcoin", ProviderObservationID: "quote:external-daily-close"})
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
	useID := func(id, replaced string) {
		t.Helper()
		var saved investmentInstrumentResponse
		request(http.MethodPatch, instrument, map[string]any{"commodity_code": "CRYPTO-ETH", "instrument_type": "crypto", "display_name": "Ether", "symbol": "ETH", "quantity_scale": 8, "price_scale": 8,
			"quote_identifiers": map[string]string{"coingecko_id": id}}, http.StatusOK, &saved)
		assert.Equal(t, []replacedProviderIDResponse{{Identifier: "coingecko_id", ProviderSeriesID: replaced}}, saved.ReplacedProviderIDs)
		assert.JSONEq(t, `{"coingecko_id":"`+id+`"}`, string(saved.Identifiers))
	}
	useID("ethereum", "bitcoin")
	quote("ethereum", "quote:c", "2025-06-11", 3000)

	var list replacedIDPricesListResponse
	request(http.MethodGet, path, nil, http.StatusOK, &list)
	require.Len(t, list.ReplacedIDs, 1)
	group := list.ReplacedIDs[0]
	assert.Equal(t, []any{sourceID, "CoinGecko", "coingecko_id", "bitcoin", 2, 2, "2025-06-10", "2025-06-12"}, []any{group.SourceID, group.SourceName, group.Identifier, group.ProviderSeriesID, group.PriceCount, group.AffectedCount, group.FirstValuationDate, group.LastValuationDate})
	require.Len(t, group.LatestPrices, 2)
	assert.Equal(t, wrong, group.LatestPrices[0].ID)
	assert.Equal(t, &replacedIDPriceInUseResponse{ProviderSeriesID: "bitcoin", ValuationDate: "2025-06-12"}, health())

	void := replacedIDPricesVoidRequest{CommodityID: coin.CommodityID, SourceID: sourceID, ProviderSeriesID: "bitcoin", ExpectedImpact: group.Token, VoidReason: "wrong coin"}
	const voidPath = "/api/v1/pricing/replaced-ids/void"
	var refusal errorResponse
	useID("bitcoin", "ethereum")
	request(http.MethodPost, voidPath, void, http.StatusConflict, &refusal)
	assert.Equal(t, "PRICE_IMPACT_STALE", refusal.Error.Code, "the ID is the current one again")
	useID("ethereum", "bitcoin")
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
	assert.Len(t, reasons, 5)
	assert.Equal(t, "wrong coin", reasons[wrong])
	assert.Empty(t, reasons[own])
	assert.Empty(t, reasons[entered], "a price added over the API is not the refresh's")

	for _, invalid := range []string{"", "?commodity_id=0", "?commodity_id=x"} {
		request(http.MethodGet, "/api/v1/pricing/replaced-ids"+invalid, nil, http.StatusBadRequest, nil)
	}
}

// Only the answer to a save says which IDs it replaced, and the editor asks
// about their prices. When that answer is lost, the next save names its key.
func TestInstrumentUpdateReportsWhatEarlierSavesReplaced(t *testing.T) {
	t.Parallel()
	handler, database := newSetupTestHandler(t)
	f := bootstrapPricingAPITest(t, handler)
	send := func(method, path, key, name, id string, status int, earlier ...string) investmentInstrumentResponse {
		t.Helper()
		body, err := json.Marshal(map[string]any{"commodity_code": "CRYPTO-" + name, "instrument_type": "crypto", "display_name": name, "quantity_scale": 8, "price_scale": 8,
			"quote_identifiers": map[string]string{"coingecko_id": id}, "earlier_request_keys": earlier})
		require.NoError(t, err)
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "http://"+request.Host)
		request.Header.Set("X-CSRF-Token", f.csrfToken)
		request.AddCookie(f.sessionCookie)
		if key != "" {
			request.Header.Set(idempotencyKeyHeader, key)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, status, response.Code, response.Body.String())
		var saved investmentInstrumentResponse
		if status < 300 {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &saved))
		}
		return saved
	}
	ids := func(saved investmentInstrumentResponse) []string {
		var ids []string
		for _, replaced := range saved.ReplacedProviderIDs {
			assert.Equal(t, "coingecko_id", replaced.Identifier)
			ids = append(ids, replaced.ProviderSeriesID)
		}
		return ids
	}
	const instruments = "/api/v1/investments/instruments"
	coin := send(http.MethodPost, instruments, "", "ETH", "bitcoin", http.StatusCreated)
	path := instruments + "/" + itoa(coin.ID)
	other := send(http.MethodPost, instruments, "", "SOL", "dogecoin", http.StatusCreated)
	send(http.MethodPatch, instruments+"/"+itoa(other.ID), "other-coin", "SOL", "solana", http.StatusOK)

	// Another window's change is reported to that window only.
	assert.Equal(t, []string{"bitcoin"}, ids(send(http.MethodPatch, path, "", "ETH", "litecoin", http.StatusOK)))
	send(http.MethodPatch, path, "lost", "ETH", "ethereum", http.StatusOK)
	// It counts from the moment it is committed, before its answer is stored.
	_, err := database.Exec(`UPDATE request_keys SET response_status=NULL, response_body=NULL WHERE request_key='lost'`)
	require.NoError(t, err)

	send(http.MethodPatch, path, "refused", "", "cardano", http.StatusBadRequest, "lost")
	send(http.MethodPatch, path, "refused", "ETH", "cardano", http.StatusBadRequest, "not a key")
	send(http.MethodPatch, path, "refused", "ETH", "cardano", http.StatusBadRequest, slices.Repeat([]string{"lost"}, 21)...)
	var current string
	require.NoError(t, database.QueryRow(`SELECT identifiers_json FROM investment_instrument_versions WHERE instrument_id=? ORDER BY version_seq DESC LIMIT 1`, coin.ID).Scan(&current))
	assert.JSONEq(t, `{"coingecko_id":"ethereum"}`, current, "a refused save changes nothing")

	assert.Equal(t, []string{"litecoin"}, ids(send(http.MethodPatch, path, "same", "ETH", "ethereum", http.StatusOK, "lost", "never-arrived", "other-coin")))
	assert.Equal(t, []string{"litecoin", "ethereum"}, ids(send(http.MethodPatch, path, "changed", "ETH", "cardano", http.StatusOK, "lost")))
	assert.Empty(t, ids(send(http.MethodPatch, path, "last", "ETH", "cardano", http.StatusOK)))

	// The save that had not arrived is delivered after the ones that named it.
	send(http.MethodPatch, path, "never-arrived", "ETH", "bitcoin", http.StatusConflict)
	require.NoError(t, database.QueryRow(`SELECT identifiers_json FROM investment_instrument_versions WHERE instrument_id=? ORDER BY version_seq DESC LIMIT 1`, coin.ID).Scan(&current))
	assert.JSONEq(t, `{"coingecko_id":"cardano"}`, current, "a late save does not overwrite the newer one")
	// Naming it again reports what the save that superseded it replaced.
	assert.Equal(t, []string{"litecoin", "cardano"}, ids(send(http.MethodPatch, path, "again", "ETH", "solana", http.StatusOK, "never-arrived", "lost")))
}
