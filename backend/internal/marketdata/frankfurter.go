package marketdata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const FrankfurterCode = "frankfurter"

type FrankfurterProvider struct {
	client  *http.Client
	baseURL string
}

func NewFrankfurterProvider(client *http.Client, baseURL string) *FrankfurterProvider {
	return &FrankfurterProvider{
		client:  httpClient(client),
		baseURL: trimBaseURL(baseURL, "https://api.frankfurter.dev/v2"),
	}
}

func (p *FrankfurterProvider) Code() string {
	return FrankfurterCode
}

func (p *FrankfurterProvider) Name() string {
	return "Frankfurter"
}

func (p *FrankfurterProvider) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{FXRates: true, HistoricalFXRates: true}
}

func (p *FrankfurterProvider) FetchFXRates(ctx context.Context, request FXRateRequest) ([]FXRateObservation, error) {
	base, quotes := normalizedCodes(request.BaseCode, request.QuoteCodes)
	if base == "" {
		base = "EUR"
	}
	values := url.Values{}
	values.Set("base", base)
	if len(quotes) > 0 {
		values.Set("quotes", strings.Join(quotes, ","))
	}
	if strings.TrimSpace(request.Date) != "" {
		values.Set("date", strings.TrimSpace(request.Date))
	}
	body, err := getBytes(ctx, p.client, p.baseURL+"/rates?"+values.Encode())
	if err != nil {
		if frankfurterRefusesCurrency(err) {
			return nil, fmt.Errorf("%w: Frankfurter does not know one of its currencies", ErrUnsupportedPair)
		}
		return nil, err
	}
	return parseFrankfurterRates(body)
}

// frankfurterRefusesCurrency recognizes 422 {"message":"invalid currency: XXX"}.
// A bad date has the same status, so the message decides.
func frankfurterRefusesCurrency(err error) bool {
	refusal, ok := errors.AsType[*fxStatusError](err)
	if !ok || refusal.status != http.StatusUnprocessableEntity {
		return false
	}
	var response struct {
		Message string `json:"message"`
	}
	return json.Unmarshal(refusal.body, &response) == nil && strings.HasPrefix(response.Message, "invalid currency")
}

// frankfurterRate is one entry of the v2 rates list. Each quote has its own
// date: currencies in one response can be published on different days.
type frankfurterRate struct {
	Date  string      `json:"date"`
	Base  string      `json:"base"`
	Quote string      `json:"quote"`
	Rate  json.Number `json:"rate"`
}

// parseFrankfurterRates reads the v2 list. An empty list is a valid answer: no
// rate for that date. Without a chosen provider the API averages the rates of
// many central banks, so a rate is a midpoint and not an official fixing. Its
// series and observation IDs say so: a series has one quote type, and a stored
// observation ID, voided or not, blocks another rate with the same ID.
func parseFrankfurterRates(body []byte) ([]FXRateObservation, error) {
	var rates []frankfurterRate
	if err := json.Unmarshal(body, &rates); err != nil {
		return nil, &fxHTTPError{message: "parse Frankfurter rates failed", cause: err}
	}
	if rates == nil {
		return nil, errors.New("Frankfurter response has no list of rates")
	}
	observations := make([]FXRateObservation, 0, len(rates))
	for _, rate := range rates {
		base := strings.ToUpper(strings.TrimSpace(rate.Base))
		quote := strings.ToUpper(strings.TrimSpace(rate.Quote))
		if base == "" || quote == "" || rate.Date == "" {
			return nil, errors.New("Frankfurter rate is missing its base, quote or date")
		}
		value, scale, err := decimalToScaled(rate.Rate.String())
		if err != nil {
			return nil, fmt.Errorf("parse Frankfurter rate: %w", err)
		}
		observations = append(observations, FXRateObservation{
			SourceCode:            FrankfurterCode,
			BaseCode:              base,
			QuoteCode:             quote,
			QuoteType:             "spot_mid",
			AdjustmentBasis:       "not_applicable",
			PriceValue:            value,
			PriceScale:            scale,
			BaseQuantityValue:     1,
			BaseQuantityScale:     0,
			ValuationDate:         rate.Date,
			ProviderSeriesID:      "FRANKFURTER:BLENDED:" + base + ":" + quote,
			ProviderObservationID: "FRANKFURTER:BLENDED:" + rate.Date + ":" + base + ":" + quote,
			MetadataJSON:          `{"provider":"Frankfurter"}`,
			RawJSON:               "{}",
		})
	}
	sortFXRateObservations(observations)
	return observations, nil
}
