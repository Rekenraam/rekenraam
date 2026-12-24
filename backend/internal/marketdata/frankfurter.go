package marketdata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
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

// frankfurterKind is where a rate comes from. Its name is part of the series
// and observation IDs: a series has one quote type, and a stored observation
// ID, voided or not, blocks another rate with the same ID.
type frankfurterKind struct {
	name      string
	providers string
	quoteType string
}

var (
	frankfurterECB = frankfurterKind{name: "ECB", providers: "ECB", quoteType: "official_fixing"}
	// Without a chosen provider the API averages the rates of many central
	// banks, so the rate is a midpoint and not an official fixing.
	frankfurterBlended = frankfurterKind{name: "BLENDED", quoteType: "spot_mid"}
)

// FetchFXRates returns the ECB's rates, and the average only for a currency
// the ECB does not publish. A failed ECB request is an error and never a
// reason to use the average: a stored rate keeps its place for that date.
func (p *FrankfurterProvider) FetchFXRates(ctx context.Context, request FXRateRequest) ([]FXRateObservation, error) {
	base, quotes := normalizedCodes(request.BaseCode, request.QuoteCodes)
	if base == "" {
		base = "EUR"
	}
	rates, err := p.fetchRates(ctx, frankfurterECB, base, quotes, request.Date)
	if err != nil {
		return nil, err
	}
	published := map[string]bool{}
	for _, rate := range rates {
		published[rate.QuoteCode] = true
	}
	missing := slices.DeleteFunc(slices.Clone(quotes), func(quote string) bool { return published[quote] })
	if len(quotes) > 0 && len(missing) == 0 {
		return rates, nil
	}
	averages, err := p.fetchRates(ctx, frankfurterBlended, base, missing, request.Date)
	if err != nil {
		return nil, err
	}
	for _, average := range averages {
		if !published[average.QuoteCode] {
			rates = append(rates, average)
		}
	}
	sortFXRateObservations(rates)
	return rates, nil
}

func (p *FrankfurterProvider) fetchRates(ctx context.Context, kind frankfurterKind, base string, quotes []string, date string) ([]FXRateObservation, error) {
	values := url.Values{}
	if kind.providers != "" {
		values.Set("providers", kind.providers)
	}
	values.Set("base", base)
	if len(quotes) > 0 {
		values.Set("quotes", strings.Join(quotes, ","))
	}
	if strings.TrimSpace(date) != "" {
		values.Set("date", strings.TrimSpace(date))
	}
	body, err := getBytes(ctx, p.client, p.baseURL+"/rates?"+values.Encode())
	if err != nil {
		if frankfurterRefusesCurrency(err) {
			return nil, fmt.Errorf("%w: Frankfurter does not know one of its currencies", ErrUnsupportedPair)
		}
		return nil, err
	}
	return parseFrankfurterRates(kind, body)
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
// rate for that date.
func parseFrankfurterRates(kind frankfurterKind, body []byte) ([]FXRateObservation, error) {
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
			QuoteType:             kind.quoteType,
			AdjustmentBasis:       "not_applicable",
			PriceValue:            value,
			PriceScale:            scale,
			BaseQuantityValue:     1,
			BaseQuantityScale:     0,
			ValuationDate:         rate.Date,
			ProviderSeriesID:      "FRANKFURTER:" + kind.name + ":" + base + ":" + quote,
			ProviderObservationID: "FRANKFURTER:" + kind.name + ":" + rate.Date + ":" + base + ":" + quote,
			MetadataJSON:          `{"provider":"Frankfurter"}`,
			RawJSON:               "{}",
		})
	}
	return observations, nil
}
