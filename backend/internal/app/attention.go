package app

import (
	"context"
	"database/sql"
	"time"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

type attentionReader interface {
	Read(context.Context, int64, string) (db.AttentionRecord, error)
	Status(context.Context, int64, time.Time) (db.AttentionStatus, error)
}
type attentionPricing interface {
	Workspace(context.Context, string) (PricingWorkspace, error)
	ProviderCapabilities(string) marketdata.ProviderCapabilities
}
type attentionReconciliation interface {
	AccountReconciliationAges(context.Context, int64) (ReconciliationAges, error)
}

type AttentionService struct {
	repository     attentionReader
	pricing        attentionPricing
	reconciliation attentionReconciliation
	now            func() time.Time
}

func NewAttentionService(repository attentionReader, pricing attentionPricing, reconciliation attentionReconciliation) *AttentionService {
	return &AttentionService{repository: repository, pricing: pricing, reconciliation: reconciliation, now: time.Now}
}

type AttentionSource struct {
	DividendReviewCount     *int
	ID, Unit, State, Status string
	Count                   *int
	// MissingCount and StaleCount split a price or rate source's count:
	// missing inputs block the totals they feed; out-of-date ones are used at
	// their last value, the oldest of which is OldestStaleDate (Rekenraam/rekenraam#22).
	MissingCount, StaleCount *int
	OldestStaleDate          string
	// MissingCode and StaleCode name the commodity when exactly one pair is
	// missing or out of date, so the line names it as Home does (#437).
	MissingCode, StaleCode string
	Failed                 bool
	Err                    error
}

// AttentionNote is informational: it needs no action now and adds nothing
// to the counts (Rekenraam/rekenraam#22, #482).
type AttentionNote struct {
	ID, State          string
	Count              *int
	NeverCount         *int
	OutOfDateAfterDays int
	OldestDate         string
	Err                error
}

// AttentionRun is one kind of background work's latest outcomes.
type AttentionRun struct {
	LastSuccessAt, LastFailureAt string
	LatestStatus                 string
	Running                      bool
}

type AttentionBackupStatus struct {
	AttentionRun
	Enabled             bool
	RetentionCount      int
	RetentionMaxAgeDays *int64
}

type AttentionMarketSourceStatus struct {
	AttentionRun
	ID              int64
	Name            string
	Prices, FXRates bool
}

type AttentionConnectionStatus struct {
	AttentionRun
	ID               int64
	Name, SourceKind string
}

// AttentionStatus is the state of background work whether or not anything
// is wrong. Err is set, and the rest empty, when it could not be read.
type AttentionStatus struct {
	TimeZone          string
	Backups           AttentionBackupStatus
	SelfCheck         AttentionRun
	Refresh           AttentionRun
	MarketSources     []AttentionMarketSourceStatus
	Connections       []AttentionConnectionStatus
	StagedFileBatches int
	Err               error
}

type Attention struct {
	CheckedAt   time.Time
	TotalKnown  int
	Complete    bool
	HasFailures bool
	Sources     []AttentionSource
	Notes       []AttentionNote
	Status      AttentionStatus
}

var attentionSources = []struct{ id, unit string }{
	{"drafts", "transaction"}, {"transaction_review", "transaction"},
	{"recurring_blocked", "occurrence"}, {"imports", "batch"},
	{"suggestions", "provider_event"}, {"connections", "connection"},
	{"refresh", "market_source"}, {"backups", "latest_run"}, {"self_check", "latest_run"},
}

// Read composes existing durable queues and the shared current price coverage.
// It never runs a provider, materializes a draft, or starts a self-check.
// Unknown counts stay nil. A running check is not a successful empty check.
func (s *AttentionService) Read(ctx context.Context, ownerUserID int64) Attention {
	now := s.now()
	result := Attention{CheckedAt: now.UTC(), Complete: true, Sources: []AttentionSource{}}
	appendSource := func(source AttentionSource) {
		if source.Count != nil {
			result.TotalKnown += *source.Count
		}
		result.Complete = result.Complete && source.State == "ready"
		result.HasFailures = result.HasFailures || source.Failed || source.State == "error"
		result.Sources = append(result.Sources, source)
	}
	for _, definition := range attentionSources {
		source := AttentionSource{ID: definition.id, Unit: definition.unit, State: "ready"}
		record, err := s.repository.Read(ctx, BookID, source.ID)
		if err != nil {
			source.State, source.Err = "error", err
		} else {
			source.DividendReviewCount = record.DividendReviewCount
			source.Status = record.Status
			source.Failed = record.Status == "failed"
			switch source.ID {
			case "backups", "self_check":
				switch record.Status {
				case "running", "pending":
					source.State = "loading"
				case "failed", "errored", "warning", "incomplete":
					record.Count = 1
					source.Failed = record.Status == "failed" || record.Status == "errored"
				}
			case "connections", "refresh":
				source.Failed = record.Count > 0
				if record.Status == "running" {
					source.State = "loading"
				}
			}
			if source.State == "ready" || record.Count > 0 {
				source.Count = &record.Count
			}
		}
		appendSource(source)
	}
	workspace, err := s.pricing.Workspace(ctx, "")
	for _, definition := range []struct{ id, kind string }{{"prices", "security"}, {"rates", "currency"}} {
		source := AttentionSource{ID: definition.id, Unit: "pair", State: "ready"}
		if err != nil {
			source.State, source.Err = "error", err
		} else {
			kinds, codes := map[int64]string{}, map[int64]string{}
			for _, commodity := range workspace.Commodities {
				kinds[commodity.ID], codes[commodity.ID] = commodity.Kind, commodity.Code
			}
			// One judgement per pair: missing outranks out of date.
			worst := map[[2]int64]PricingCoverage{}
			order := [][2]int64{}
			for _, coverage := range workspace.Coverage {
				pair := [2]int64{coverage.BaseCommodityID, coverage.QuoteCommodityID}
				isCurrency := kinds[coverage.BaseCommodityID] == "currency"
				if (definition.kind == "currency") != isCurrency || coverage.Status == "usable" {
					continue
				}
				previous, seen := worst[pair]
				if !seen {
					order = append(order, pair)
				}
				if !seen || previous.Status != "missing" {
					worst[pair] = coverage
				}
			}
			missing, stale := 0, 0
			for _, pair := range order {
				coverage := worst[pair]
				// Prices calls a price beyond the reports' valuation window
				// out of date, but valuation cannot use it: it blocks the
				// totals it feeds, so here it is missing, as Home says.
				// Inside the window Prices has already asked the report's
				// rate table, so a stale pair here is one valuation uses.
				if coverage.Status == "missing" || coverage.AgeDays == nil || *coverage.AgeDays > workspace.ValuationWindowDays {
					missing++
					source.MissingCode = codes[pair[0]]
					continue
				}
				stale++
				source.StaleCode = codes[pair[0]]
				if coverage.Observation != nil && (source.OldestStaleDate == "" || coverage.Observation.ValuationDate < source.OldestStaleDate) {
					source.OldestStaleDate = coverage.Observation.ValuationDate
				}
			}
			if missing != 1 {
				source.MissingCode = ""
			}
			if stale != 1 {
				source.StaleCode = ""
			}
			count := missing + stale
			source.Count, source.MissingCount, source.StaleCount = &count, &missing, &stale
		}
		appendSource(source)
	}
	result.Notes = []AttentionNote{s.reconciliationNote(ctx, ownerUserID)}
	result.Status = s.status(ctx, now)
	// A note or status that could not be read is an unchecked check: the
	// header shows "!" and nothing says "All clear", while every known count
	// is kept (Rekenraam/rekenraam#22).
	failedCheck := result.Status.Err != nil
	for _, note := range result.Notes {
		failedCheck = failedCheck || note.State == "error"
	}
	if failedCheck {
		result.Complete, result.HasFailures = false, true
	}
	return result
}

// reconciliationNote reads the account list's reconciliation judgement
// (#482). It is informational: it adds nothing to the counts, but a failure
// to read it is an unchecked check.
func (s *AttentionService) reconciliationNote(ctx context.Context, ownerUserID int64) AttentionNote {
	note := AttentionNote{ID: "reconciliation", State: "ready"}
	ages, err := s.reconciliation.AccountReconciliationAges(ctx, ownerUserID)
	if err != nil {
		note.State, note.Err = "error", err
		return note
	}
	outOfDate, never := 0, 0
	for _, account := range ages.Accounts {
		switch account.State {
		case ReconciliationAgeOutOfDate:
			outOfDate++
			if note.OldestDate == "" || account.LastStatementDate < note.OldestDate {
				note.OldestDate = account.LastStatementDate
			}
		case ReconciliationAgeNeverReconciled:
			never++
		}
	}
	note.Count, note.NeverCount, note.OutOfDateAfterDays = &outOfDate, &never, ages.OutOfDateAfterDays
	return note
}

// status reads the state of background work. Only provider sources that
// refresh prices or rates are listed; event-only providers report through
// suggestions, and an unregistered provider refreshes nothing.
func (s *AttentionService) status(ctx context.Context, now time.Time) AttentionStatus {
	record, err := s.repository.Status(ctx, BookID, now)
	if err != nil {
		return AttentionStatus{Err: err, MarketSources: []AttentionMarketSourceStatus{}, Connections: []AttentionConnectionStatus{}}
	}
	policy := DefaultBackupPolicy()
	status := AttentionStatus{
		TimeZone:          record.TimeZone,
		Backups:           AttentionBackupStatus{AttentionRun: attentionRun(record.Backups), Enabled: policy.Enabled, RetentionCount: policy.RetentionCount, RetentionMaxAgeDays: policy.RetentionMaxAgeDays},
		SelfCheck:         attentionRun(record.SelfCheck),
		Refresh:           attentionRun(record.Refresh),
		MarketSources:     []AttentionMarketSourceStatus{},
		Connections:       []AttentionConnectionStatus{},
		StagedFileBatches: record.StagedFileBatches,
	}
	if saved := record.BackupPolicy; saved != nil {
		status.Backups.Enabled, status.Backups.RetentionCount, status.Backups.RetentionMaxAgeDays = saved.Enabled, saved.RetentionCount, nullableInt64Pointer(saved.RetentionMaxAgeDays)
	}
	for _, source := range record.MarketSources {
		key := source.ProviderKey
		if key == "" {
			key = source.Code
		}
		capabilities := s.pricing.ProviderCapabilities(key)
		if !capabilities.Prices && !capabilities.FXRates {
			continue
		}
		status.MarketSources = append(status.MarketSources, AttentionMarketSourceStatus{AttentionRun: attentionRun(source.State), ID: source.ID, Name: source.Name, Prices: capabilities.Prices, FXRates: capabilities.FXRates})
	}
	for _, connection := range record.Connections {
		status.Connections = append(status.Connections, AttentionConnectionStatus{AttentionRun: attentionRun(connection.State), ID: connection.ID, Name: connection.Name, SourceKind: connection.SourceKind})
	}
	return status
}

func attentionRun(state db.AttentionRunState) AttentionRun {
	return AttentionRun{LastSuccessAt: state.LastSuccessAt.String, LastFailureAt: state.LastFailureAt.String, LatestStatus: state.LatestStatus, Running: state.Running}
}

func nullableInt64Pointer(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	return &value.Int64
}
