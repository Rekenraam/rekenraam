package marketdata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestECBReferenceRatesProviderParsesDailyXML(t *testing.T) {
	client := testHTTPClient(func(r *http.Request) string {
		assert.Equal(t, "/eurofxref-daily.xml", r.URL.Path)
		return `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
  <Cube>
    <Cube time="2026-06-12">
      <Cube currency="USD" rate="1.1567"/>
      <Cube currency="JPY" rate="185.30"/>
    </Cube>
  </Cube>
</gesmes:Envelope>`
	})

	provider := NewECBReferenceRatesProvider(client, "https://example.test")
	rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}})
	require.NoError(t, err)

	require.Len(t, rates, 1)
	assert.Equal(t, ECBReferenceRatesCode, rates[0].SourceCode)
	assert.Equal(t, "EUR", rates[0].BaseCode)
	assert.Equal(t, "USD", rates[0].QuoteCode)
	assert.Equal(t, int64(11567), rates[0].PriceValue)
	assert.Equal(t, 4, rates[0].PriceScale)
	assert.Equal(t, "2026-06-12", rates[0].ValuationDate)
	assert.Equal(t, "official_fixing", rates[0].QuoteType)
}

func TestECBReferenceRatesRejectsNonEURBase(t *testing.T) {
	provider := NewECBReferenceRatesProvider(nil, "")
	_, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"EUR"}})
	require.ErrorIs(t, err, ErrUnsupportedPair)
}

// The 200 and 422 bodies below were captured from the live API on 2026-12-24
// (https://github.com/Rekenraam/rekenraam/issues/317).
func TestFrankfurterProviderParsesLiveResponses(t *testing.T) {
	type rate struct {
		quote, date string
		value       int64
		scale       int
	}
	for _, test := range []struct {
		name      string
		request   FXRateRequest
		wantQuery string
		body      string
		want      []rate
	}{
		{
			name:      "latest",
			request:   FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}},
			wantQuery: "base=EUR&quotes=USD",
			body:      `[{"date":"2026-12-24","base":"EUR","quote":"USD","rate":1.0684}]`,
			want:      []rate{{"USD", "2026-12-24", 10684, 4}},
		},
		{
			name:      "requested_date_and_repeated_quotes",
			request:   FXRateRequest{BaseCode: " usd ", QuoteCodes: []string{"gbp", "EUR", "GBP", " "}, Date: "2025-06-02"},
			wantQuery: "base=USD&date=2025-06-02&quotes=GBP%2CEUR",
			body:      `[{"date":"2025-06-02","base":"USD","quote":"EUR","rate":0.87843},{"date":"2025-06-02","base":"USD","quote":"GBP","rate":0.74026}]`,
			want:      []rate{{"EUR", "2025-06-02", 87843, 5}, {"GBP", "2025-06-02", 74026, 5}},
		},
		{
			name:      "small_rates_stay_exact",
			request:   FXRateRequest{BaseCode: "IDR", QuoteCodes: []string{"EUR", "KWD"}},
			wantQuery: "base=IDR&quotes=EUR%2CKWD",
			body:      `[{"date":"2026-12-24","base":"IDR","quote":"EUR","rate":0.000050791},{"date":"2026-12-24","base":"IDR","quote":"KWD","rate":0.000016887}]`,
			want:      []rate{{"EUR", "2026-12-24", 50791, 9}, {"KWD", "2026-12-24", 16887, 9}},
		},
		{
			name:      "each_rate_keeps_its_own_date",
			request:   FXRateRequest{BaseCode: "IDR", QuoteCodes: []string{"BTC", "XAU"}},
			wantQuery: "base=IDR&quotes=BTC%2CXAU",
			body:      `[{"date":"2026-12-23","base":"IDR","quote":"BTC","rate":0.0000000011539},{"date":"2026-12-24","base":"IDR","quote":"XAU","rate":0.000000015026}]`,
			want:      []rate{{"BTC", "2026-12-23", 11539, 13}, {"XAU", "2026-12-24", 15026, 12}},
		},
		{
			name:      "no_rate_for_the_date",
			request:   FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}, Date: "1950-01-01"},
			wantQuery: "base=EUR&date=1950-01-01&quotes=USD",
			body:      `[]`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := NewFrankfurterProvider(testHTTPClient(func(r *http.Request) string {
				assert.Equal(t, "/rates", r.URL.Path)
				assert.Equal(t, test.wantQuery, r.URL.RawQuery)
				return test.body
			}), "https://example.test")

			observations, err := provider.FetchFXRates(context.Background(), test.request)
			require.NoError(t, err)
			var got []rate
			for _, observation := range observations {
				assert.Equal(t, FrankfurterCode, observation.SourceCode)
				assert.Equal(t, "spot_mid", observation.QuoteType, "an average is not an official fixing")
				assert.Equal(t, strings.ToUpper(strings.TrimSpace(test.request.BaseCode)), observation.BaseCode)
				assert.Equal(t, "FRANKFURTER:BLENDED:"+observation.ValuationDate+":"+observation.BaseCode+":"+observation.QuoteCode, observation.ProviderObservationID)
				got = append(got, rate{observation.QuoteCode, observation.ValuationDate, observation.PriceValue, observation.PriceScale})
			}
			assert.Equal(t, test.want, got)
		})
	}
}

// An unknown currency is a pair Frankfurter cannot serve. It uses the same
// status for a bad date, so the status alone does not decide it.
func TestFrankfurterProviderClassifiesRefusals(t *testing.T) {
	for _, test := range []struct {
		name        string
		status      int
		body        string
		unsupported bool
	}{
		{name: "unknown_currency", status: http.StatusUnprocessableEntity, body: `{"status":422,"message":"invalid currency: XXX"}`, unsupported: true},
		{name: "bad_date", status: http.StatusUnprocessableEntity, body: `{"status":422,"message":"invalid date"}`},
		{name: "unreadable_refusal", status: http.StatusUnprocessableEntity, body: `invalid currency`},
		{name: "missing_endpoint", status: http.StatusNotFound, body: `{"status":404,"message":"invalid currency: XXX"}`},
		{name: "outage", status: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := NewFrankfurterProvider(testHTTPClientStatus(test.status, http.StatusText(test.status), func(*http.Request) string { return test.body }), "https://example.test")
			_, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"XXX"}})
			require.Error(t, err)
			assert.Equal(t, test.unsupported, errors.Is(err, ErrUnsupportedPair))
			assert.NotContains(t, err.Error(), "invalid currency")
			if !test.unsupported {
				assert.ErrorContains(t, err, fmt.Sprintf("market data request failed: %d", test.status))
			}
		})
	}
}

func TestFrankfurterProviderRejectsMalformedRates(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "missing date", body: `[{"base":"USD","quote":"EUR","rate":0.9}]`},
		{name: "missing base", body: `[{"date":"2026-06-12","quote":"EUR","rate":0.9}]`},
		{name: "missing quote", body: `[{"date":"2026-06-12","base":"USD","rate":0.9}]`},
		{name: "missing rate", body: `[{"date":"2026-06-12","base":"USD","quote":"EUR"}]`},
		{name: "zero rate", body: `[{"date":"2026-06-12","base":"USD","quote":"EUR","rate":0}]`},
		{name: "non numeric rate", body: `[{"date":"2026-06-12","base":"USD","quote":"EUR","rate":"nope"}]`},
		{name: "one bad entry", body: `[{"date":"2026-06-12","base":"USD","quote":"EUR","rate":0.9},{"base":"USD","quote":"GBP","rate":0.8}]`},
		{name: "object instead of a list", body: `{"base":"USD","date":"2026-06-12","rates":{"EUR":0.9}}`},
		{name: "null", body: `null`},
		{name: "invalid json", body: `[{`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := NewFrankfurterProvider(testHTTPClient(func(*http.Request) string {
				return test.body
			}), "https://example.test")

			rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"EUR"}})
			require.Error(t, err)
			assert.Empty(t, rates)
		})
	}
}

func TestExchangeRateAPIOpenAccessProviderParsesRates(t *testing.T) {
	client := testHTTPClient(func(r *http.Request) string {
		assert.Equal(t, "/latest/USD", r.URL.Path)
		return `{
			"result":"success",
			"base_code":"USD",
			"time_last_update_utc":"Fri, 12 Jun 2026 00:06:37 +0000",
			"rates":{"USD":1,"EUR":0.8645,"ZAR":17.7723}
		}`
	})

	provider := NewExchangeRateAPIOpenAccessProvider(client, "https://example.test")
	rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"ZAR"}})
	require.NoError(t, err)

	require.Len(t, rates, 1)
	assert.Equal(t, ExchangeRateAPIOpenAccessCode, rates[0].SourceCode)
	assert.Equal(t, "ZAR", rates[0].QuoteCode)
	assert.Equal(t, int64(177723), rates[0].PriceValue)
	assert.Equal(t, 4, rates[0].PriceScale)
	assert.Equal(t, "2026-06-12T00:06:37Z", rates[0].SourcePublishedAt)
	assert.Equal(t, "2026-06-12", rates[0].ValuationDate)
}

func TestExchangeRateAPIOpenAccessProviderRejectsErrorResponse(t *testing.T) {
	provider := NewExchangeRateAPIOpenAccessProvider(testHTTPClient(func(*http.Request) string {
		return `{"result":"error","error-type":"unsupported-code"}`
	}), "https://example.test")

	_, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "XXX", QuoteCodes: []string{"EUR"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported-code")
}

func TestExchangeRateAPIOpenAccessProviderFiltersBaseAndQuotes(t *testing.T) {
	provider := NewExchangeRateAPIOpenAccessProvider(testHTTPClient(func(*http.Request) string {
		return `{
			"result":"success",
			"base_code":"usd",
			"time_last_update_utc":"2026-06-12T00:06:37Z",
			"rates":{"USD":1,"EUR":0.8645,"ZAR":17.7723}
		}`
	}), "https://example.test")

	rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"eur"}})
	require.NoError(t, err)

	require.Len(t, rates, 1)
	assert.Equal(t, "EUR", rates[0].QuoteCode)
	assert.Equal(t, "2026-06-12T00:06:37Z", rates[0].SourcePublishedAt)
}

func TestOpenExchangeRatesProviderRequiresAppID(t *testing.T) {
	provider := NewOpenExchangeRatesProvider(nil, "", "")
	_, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"EUR"}})
	require.ErrorIs(t, err, ErrMissingSecret)
}

func TestOpenExchangeRatesProviderParsesRates(t *testing.T) {
	client := testHTTPClient(func(r *http.Request) string {
		assert.Equal(t, "/latest.json", r.URL.Path)
		assert.Equal(t, "secret", r.URL.Query().Get("app_id"))
		return `{"timestamp":1781222400,"base":"USD","rates":{"EUR":0.8645,"JPY":185.30}}`
	})

	provider := NewOpenExchangeRatesProvider(client, "https://example.test", "secret")
	rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"EUR"}})
	require.NoError(t, err)

	require.Len(t, rates, 1)
	assert.Equal(t, OpenExchangeRatesFreeCode, rates[0].SourceCode)
	assert.Equal(t, "EUR", rates[0].QuoteCode)
	assert.Equal(t, int64(8645), rates[0].PriceValue)
	assert.Equal(t, "2026-06-12T00:00:00Z", rates[0].SourcePublishedAt)
}

func TestOpenExchangeRatesProviderRejectsNonUSDBase(t *testing.T) {
	provider := NewOpenExchangeRatesProvider(nil, "", "secret")
	_, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}})
	require.ErrorIs(t, err, ErrUnsupportedPair)
}

func TestOpenExchangeRatesProviderUsesHistoricalPath(t *testing.T) {
	client := testHTTPClient(func(r *http.Request) string {
		assert.Equal(t, "/historical/2026-06-01.json", r.URL.Path)
		assert.Equal(t, "secret", r.URL.Query().Get("app_id"))
		return `{"timestamp":1780272000,"base":"USD","rates":{"EUR":0.91}}`
	})

	provider := NewOpenExchangeRatesProvider(client, "https://example.test", "secret")
	rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "USD", QuoteCodes: []string{"EUR"}, Date: "2026-06-01"})
	require.NoError(t, err)

	require.Len(t, rates, 1)
	assert.Equal(t, "2026-06-01", rates[0].ValuationDate)
}

func TestECBReferenceRatesProviderUsesHistoricalFileForRequestedDate(t *testing.T) {
	client := testHTTPClient(func(r *http.Request) string {
		assert.Equal(t, "/eurofxref-hist-90d.xml", r.URL.Path)
		return `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
  <Cube>
    <Cube time="2026-06-12"><Cube currency="USD" rate="1.1567"/></Cube>
    <Cube time="2026-06-01"><Cube currency="USD" rate="1.1200"/></Cube>
  </Cube>
</gesmes:Envelope>`
	})

	provider := NewECBReferenceRatesProvider(client, "https://example.test")
	rates, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}, Date: "2026-06-01"})
	require.NoError(t, err)

	require.Len(t, rates, 1)
	assert.Equal(t, "2026-06-01", rates[0].ValuationDate)
	assert.Equal(t, int64(11200), rates[0].PriceValue)
}

func TestECBReferenceRatesProviderRejectsMissingHistoricalDate(t *testing.T) {
	provider := NewECBReferenceRatesProvider(testHTTPClient(func(*http.Request) string {
		return `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
  <Cube><Cube time="2026-06-12"><Cube currency="USD" rate="1.1567"/></Cube></Cube>
</gesmes:Envelope>`
	}), "https://example.test")

	_, err := provider.FetchFXRates(context.Background(), FXRateRequest{BaseCode: "EUR", QuoteCodes: []string{"USD"}, Date: "2026-06-01"})
	require.Error(t, err)
}

func TestMarketDataHTTPRejectsNonSuccessStatus(t *testing.T) {
	client := testHTTPClientStatus(http.StatusTooManyRequests, "429 Too Many Requests", func(*http.Request) string {
		return `rate limited`
	})

	_, err := getBytes(context.Background(), client, "https://example.test/rates")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "429 Too Many Requests")
}

func TestMarketDataHTTPPropagatesTransportError(t *testing.T) {
	cause := errors.New("network down: operator-secret")
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, cause
	})}

	_, err := getBytes(context.Background(), client, "https://example.test/rates?app_id=operator-secret")
	require.ErrorIs(t, err, cause)
	assert.Equal(t, "market data connection failed", err.Error())
}

func TestMarketDataHTTPRedactsUntrustedStatusAndReadErrors(t *testing.T) {
	for _, scenario := range []string{"status", "read"} {
		t.Run(scenario, func(t *testing.T) {
			cause := errors.New("remote-read-operator-secret")
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				response := &http.Response{StatusCode: 200, Header: make(http.Header), Request: r,
					Body: io.NopCloser(iotest.ErrReader(cause))}
				if scenario == "status" {
					response.StatusCode = 500
					response.Status = "500 remote-status-operator-secret"
				}
				return response, nil
			})}
			_, err := getBytes(context.Background(), client, "https://example.test/rates?app_id=operator-secret")
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "operator-secret")
			assert.NotContains(t, err.Error(), "https://example.test")
			if scenario == "read" {
				assert.ErrorIs(t, err, cause)
			}
		})
	}
}

func TestDecimalToScaledRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "0", "-1.2", "not-a-number", "1e309"} {
		t.Run(value, func(t *testing.T) {
			_, _, err := decimalToScaled(value)
			require.Error(t, err)
		})
	}
}

func TestDefaultRegistryContainsBuiltInFXProviders(t *testing.T) {
	registry := DefaultRegistry("secret")
	for _, code := range []string{ECBReferenceRatesCode, FrankfurterCode, ExchangeRateAPIOpenAccessCode, OpenExchangeRatesFreeCode} {
		provider, ok := registry.FXRateProvider(code)
		require.True(t, ok, code)
		assert.True(t, provider.Capabilities().FXRates)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func testHTTPClient(handler func(*http.Request) string) *http.Client {
	return testHTTPClientStatus(http.StatusOK, "200 OK", handler)
}

func testHTTPClientStatus(statusCode int, status string, handler func(*http.Request) string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body := handler(request)
		return &http.Response{
			StatusCode: statusCode,
			Status:     status,
			Header:     make(http.Header),
			Body:       io.NopCloser(bytes.NewBufferString(body)),
			Request:    request,
		}, nil
	})}
}
