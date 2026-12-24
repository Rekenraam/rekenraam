package marketdata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/270: a refresh stores and shows the adapter's error, so it must not repeat
// text or amounts from the provider's response.
func TestFXAdapterErrorsDoNotRepeatResponseText(t *testing.T) {
	t.Parallel()
	const leaked = "leaked-text"
	for _, test := range []struct{ name, code, body string }{
		{"ecb_malformed", ECBReferenceRatesCode, `<a><` + leaked + `></b>`},
		{"ecb_rate", ECBReferenceRatesCode, `<Envelope><Cube><Cube time="2026-06-12"><Cube currency="USD" rate="` + leaked + `"/></Cube></Cube></Envelope>`},
		{"frankfurter_rate", FrankfurterCode, `[{"date":"2026-06-12","base":"EUR","quote":"USD","rate":"` + leaked + `"}]`},
		{"frankfurter_currency", FrankfurterCode, `[{"date":"2026-06-12","base":"EUR","quote":"` + leaked + `","rate":-1}]`},
		{"exchangerate_api_rate", ExchangeRateAPIOpenAccessCode, `{"result":"success","base_code":"EUR","rates":{"USD":"` + leaked + `"}}`},
		{"exchangerate_api_error", ExchangeRateAPIOpenAccessCode, `{"result":"error","error-type":"` + leaked + `"}`},
		{"open_exchange_rates_rate", OpenExchangeRatesFreeCode, `{"base":"USD","rates":{"EUR":"` + leaked + `"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(test.body)) }))
			defer server.Close()
			provider, ok := DefaultRegistryAt(server.URL, "secret").FXRateProvider(test.code)
			require.True(t, ok)
			request := FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}}
			if test.code == OpenExchangeRatesFreeCode {
				request = FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"EUR"}}
			}
			_, err := provider.FetchFXRates(context.Background(), request)
			require.Error(t, err)
			assert.NotContains(t, strings.ToLower(err.Error()), leaked)
		})
	}
}

// "I do not have this rate" must stay distinguishable from a broken response:
// the refresh reports the second over the first.
func TestECBMissingDateIsNotABrokenResponse(t *testing.T) {
	t.Parallel()
	_, err := parseECBReferenceRates([]byte(`<Envelope><Cube><Cube time="2026-06-12"/></Cube></Envelope>`), "2025-06-02", nil)
	require.ErrorIs(t, err, ErrNoRateForDate)
	for _, date := range []string{"", "2025-06-02"} {
		_, err = parseECBReferenceRates([]byte(`<Envelope/>`), date, nil)
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrNoRateForDate)
	}
}
