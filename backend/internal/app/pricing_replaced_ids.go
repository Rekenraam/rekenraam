package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"rekenraam/backend/internal/db"
)

type ReplacedProviderID = db.ReplacedProviderID

// ReplacedIDPrices is the live prices a quote refresh stored for an instrument
// under a provider ID the owner has since replaced or cleared. They stay in
// use until the owner withdraws them: an ID also changes when a provider
// renames a symbol, and then they are right
// (https://github.com/Rekenraam/rekenraam/issues/379).
type ReplacedIDPrices struct {
	SourceID   int64
	SourceName string
	// Identifier names the instrument identifier that held the ID.
	Identifier         string
	ProviderSeriesID   string
	PriceCount         int
	AffectedCount      int
	FirstValuationDate string
	LastValuationDate  string
	LatestPrices       []PriceObservation
	Token              string
}

// ReplacedIDPriceInUse names a replaced ID's price that values a pair.
type ReplacedIDPriceInUse struct {
	ProviderSeriesID string
	ValuationDate    string
}

type VoidReplacedIDPricesInput struct {
	OwnerUserID      int64
	AuthSessionID    int64
	RequestID        string
	CommodityID      int64
	SourceID         int64
	ProviderSeriesID string
	ExpectedImpact   string
	VoidReason       string
}

func (s *PricingService) ReplacedIDPrices(ctx context.Context, commodityID int64) ([]ReplacedIDPrices, error) {
	if commodityID <= 0 {
		return nil, ValidationError{Message: "commodity id is required"}
	}
	ctx, err := s.settings.referenceContext(ctx, s.now())
	if err != nil {
		return nil, err
	}
	records, err := s.snapshots.ReplacedIDPrices(ctx, BookID, commodityID)
	if err != nil {
		return nil, priceManagementError(err)
	}
	groups := make([]ReplacedIDPrices, 0, len(records))
	for _, record := range records {
		groups = append(groups, ReplacedIDPrices{SourceID: record.SourceID, SourceName: record.SourceName, Identifier: record.Identifier, ProviderSeriesID: record.ProviderSeriesID, PriceCount: record.PriceCount, AffectedCount: record.AffectedCount,
			FirstValuationDate: record.FirstValuationDate, LastValuationDate: record.LastValuationDate, LatestPrices: toPriceObservations(record.LatestPrices), Token: record.Token})
	}
	return groups, nil
}

// VoidReplacedIDPrices withdraws all prices of one replaced ID and returns how
// many that was. Like VoidPrice it changes market values only, never postings.
func (s *PricingService) VoidReplacedIDPrices(ctx context.Context, input VoidReplacedIDPricesInput) (int, error) {
	if input.OwnerUserID <= 0 {
		return 0, ValidationError{Message: "owner user is required"}
	}
	if input.CommodityID <= 0 || input.SourceID <= 0 || input.ProviderSeriesID == "" {
		return 0, ValidationError{Message: "commodity, source and provider id are required"}
	}
	if strings.TrimSpace(input.ExpectedImpact) == "" {
		return 0, ValidationError{Message: "reviewed price impact is required"}
	}
	if strings.TrimSpace(input.VoidReason) == "" {
		return 0, ValidationError{Message: "void reason is required"}
	}
	reason, err := cleanChangeReason(input.VoidReason, "")
	if err != nil {
		return 0, err
	}
	now := s.now()
	ctx, err = s.settings.referenceContext(ctx, now)
	if err != nil {
		return 0, err
	}
	voided, err := s.repository.VoidReplacedIDPrices(ctx, db.VoidReplacedIDPricesParams{
		CommodityID: input.CommodityID, SourceID: input.SourceID, ProviderSeriesID: input.ProviderSeriesID,
		Void: db.VoidPriceObservationParams{BookID: BookID, ActorUserID: input.OwnerUserID, AuthSessionID: input.AuthSessionID, RequestID: input.RequestID,
			OriginType: "browser_api", Operation: "pricing.replaced_id_prices.void", VoidedAt: now.UTC().Format(time.RFC3339),
			VoidReason: reason, ChangeReason: reason, ExpectedImpact: input.ExpectedImpact},
	})
	if err != nil {
		return 0, priceManagementError(err)
	}
	return voided, nil
}

// replacedIDPricesInUse is keyed by base, quote and source.
func (s *PricingService) replacedIDPricesInUse(ctx context.Context) (map[[3]int64]*ReplacedIDPriceInUse, error) {
	now := s.now()
	ctx, err := s.settings.referenceContext(ctx, now)
	if err != nil {
		return nil, err
	}
	boundary, err := s.snapshots.CurrentObservationBoundary(ctx, BookID, now)
	if err != nil {
		return nil, err
	}
	records, err := s.snapshots.ReplacedIDPricesInUse(ctx, BookID, boundary)
	if err != nil {
		return nil, fmt.Errorf("read replaced ID prices in use: %w", err)
	}
	used := map[[3]int64]*ReplacedIDPriceInUse{}
	for _, record := range records {
		used[[3]int64{record.BaseCommodityID, record.QuoteCommodityID, record.SourceID}] = &ReplacedIDPriceInUse{ProviderSeriesID: record.ProviderSeriesID, ValuationDate: record.ValuationDate}
	}
	return used, nil
}
