package app

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/marketdata"
)

type attentionTestReader struct {
	records map[string]db.AttentionRecord
	errors  map[string]error
	status  db.AttentionStatus
}

func (r attentionTestReader) Read(_ context.Context, _ int64, source string) (db.AttentionRecord, error) {
	return r.records[source], r.errors[source]
}

func (r attentionTestReader) Status(context.Context, int64, time.Time) (db.AttentionStatus, error) {
	return r.status, r.errors["status"]
}

type attentionTestReconciliation struct {
	ages ReconciliationAges
	err  error
}

func (r attentionTestReconciliation) AccountReconciliationAges(context.Context, int64) (ReconciliationAges, error) {
	return r.ages, r.err
}

type attentionTestPricing struct {
	workspace    PricingWorkspace
	err          error
	capabilities map[string]marketdata.ProviderCapabilities
}

func (p attentionTestPricing) Workspace(context.Context, string) (PricingWorkspace, error) {
	return p.workspace, p.err
}

func (p attentionTestPricing) ProviderCapabilities(key string) marketdata.ProviderCapabilities {
	return p.capabilities[key]
}

func TestAttentionPreservesUnknownSourcesAndKnownCounts(t *testing.T) {
	t.Parallel()
	s := NewAttentionService(attentionTestReader{
		records: map[string]db.AttentionRecord{"drafts": {Count: 3}, "self_check": {Status: "running"}},
		errors:  map[string]error{"imports": errors.New("unavailable")},
	}, attentionTestPricing{}, attentionTestReconciliation{})
	result := s.Read(context.Background(), 1)
	assert.Equal(t, 3, result.TotalKnown)
	assert.False(t, result.Complete)
	assert.True(t, result.HasFailures)
	for _, source := range result.Sources {
		switch source.ID {
		case "imports":
			assert.Equal(t, "error", source.State)
			assert.Nil(t, source.Count)
		case "self_check":
			assert.Equal(t, "loading", source.State)
			assert.Nil(t, source.Count)
		default:
			require.NotNil(t, source.Count)
		}
	}
}

func TestAttentionLatestOperationalFailuresClearOnlyAfterRecovery(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"never", "pending", "running", "failed", "errored", "incomplete", "warning", "passed", "completed"} {
		t.Run(status, func(t *testing.T) {
			s := NewAttentionService(attentionTestReader{records: map[string]db.AttentionRecord{"self_check": {Status: status}}}, attentionTestPricing{}, attentionTestReconciliation{})
			result := s.Read(context.Background(), 1)
			assert.Equal(t, status != "pending" && status != "running", result.Complete)
			assert.Equal(t, status == "failed" || status == "errored", result.HasFailures)
			if status == "failed" || status == "errored" || status == "incomplete" || status == "warning" {
				assert.Equal(t, 1, result.TotalKnown)
			} else {
				assert.Zero(t, result.TotalKnown)
			}
		})
	}
}

func TestAttentionRunningDownloadsAndRefreshesCannotLookAllClear(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"connections", "refresh"} {
		for _, count := range []int{0, 2} {
			s := NewAttentionService(attentionTestReader{records: map[string]db.AttentionRecord{id: {Status: "running", Count: count}}}, attentionTestPricing{}, attentionTestReconciliation{})
			result := s.Read(context.Background(), 1)
			assert.False(t, result.Complete, id)
			assert.Equal(t, count, result.TotalKnown, "known failures survive another source running")
			assert.Equal(t, count > 0, result.HasFailures)
			for _, source := range result.Sources {
				if source.ID == id {
					assert.Equal(t, "loading", source.State)
				}
			}
		}
	}
}

func TestAttentionReusesPriceCoverageAndDeduplicatesPairs(t *testing.T) {
	t.Parallel()
	age := 4
	s := NewAttentionService(attentionTestReader{}, attentionTestPricing{workspace: PricingWorkspace{
		ValuationWindowDays: 7,
		Commodities:         []PricingCommodity{{ID: 1, Kind: "security"}, {ID: 2, Kind: "currency"}, {ID: 3, Kind: "currency"}},
		Coverage: []PricingCoverage{
			{BaseCommodityID: 1, QuoteCommodityID: 2, Status: "missing"},
			{BaseCommodityID: 1, QuoteCommodityID: 2, Status: "stale", AgeDays: &age},
			{BaseCommodityID: 1, QuoteCommodityID: 3, Status: "usable"},
			{BaseCommodityID: 2, QuoteCommodityID: 3, Status: "stale", AgeDays: &age},
		},
	}}, attentionTestReconciliation{})
	result := s.Read(context.Background(), 1)
	assert.Equal(t, 2, result.TotalKnown)
	for _, source := range result.Sources {
		switch source.ID {
		case "prices":
			// The pair seen missing and stale is one missing pair, not two.
			assert.Equal(t, 1, *source.MissingCount)
			assert.Equal(t, 0, *source.StaleCount)
		case "rates":
			assert.Equal(t, 0, *source.MissingCount)
			assert.Equal(t, 1, *source.StaleCount)
		}
	}
	assert.True(t, result.Complete)
	assert.False(t, result.HasFailures)
	s.pricing = attentionTestPricing{err: errors.New("coverage failed")}
	result = s.Read(context.Background(), 1)
	assert.False(t, result.Complete)
	assert.True(t, result.HasFailures)
	for _, source := range result.Sources {
		if source.ID == "prices" || source.ID == "rates" {
			assert.Nil(t, source.Count)
			assert.Equal(t, "error", source.State)
		}
	}
}

func TestAttentionSplitsMissingFromOutOfDateWithTheOldestDate(t *testing.T) {
	t.Parallel()
	observed := func(date string) *PriceObservation { return &PriceObservation{ValuationDate: date} }
	days := func(value int) *int { return &value }
	s := NewAttentionService(attentionTestReader{}, attentionTestPricing{workspace: PricingWorkspace{
		// A ten-day policy with the reports' seven-day window.
		StalenessMaxDays: 10, ValuationWindowDays: 7,
		Commodities: []PricingCommodity{{ID: 1, Kind: "security"}, {ID: 2, Kind: "security"}, {ID: 3, Kind: "security"}, {ID: 4, Kind: "security"}, {ID: 5, Kind: "security", Code: "LATE"}, {ID: 9, Kind: "currency"}},
		Coverage: []PricingCoverage{
			{BaseCommodityID: 1, QuoteCommodityID: 9, Status: "stale", AgeDays: days(4), Observation: observed("2026-03-04")},
			{BaseCommodityID: 2, QuoteCommodityID: 9, Status: "stale", AgeDays: days(7), Observation: observed("2026-03-01")},
			{BaseCommodityID: 3, QuoteCommodityID: 9, Status: "missing"},
			// A pair judged missing elsewhere is missing, and its old
			// observation is not the oldest out-of-date date.
			{BaseCommodityID: 4, QuoteCommodityID: 9, Status: "stale", AgeDays: days(400), Observation: observed("2025-01-01")},
			{BaseCommodityID: 4, QuoteCommodityID: 9, Status: "missing"},
			// Eight days old: Prices calls it out of date, but valuation's
			// seven-day window refuses it, so it blocks totals.
			{BaseCommodityID: 5, QuoteCommodityID: 9, Status: "stale", AgeDays: days(8), Observation: observed("2026-02-28")},
		},
	}}, attentionTestReconciliation{})
	result := s.Read(context.Background(), 1)
	for _, source := range result.Sources {
		if source.ID != "prices" {
			continue
		}
		require.NotNil(t, source.Count)
		assert.Equal(t, 5, *source.Count, "the count stays every unusable pair")
		assert.Equal(t, 3, *source.MissingCount)
		assert.Equal(t, 2, *source.StaleCount)
		assert.Equal(t, "2026-03-01", source.OldestStaleDate, "only an observation valuation uses is out of date")
		assert.Empty(t, source.MissingCode, "several missing pairs are counted, not named")
		assert.Empty(t, source.StaleCode)
	}
}

func TestAttentionNamesASingleMissingOrOutOfDateValue(t *testing.T) {
	t.Parallel()
	age := 8
	s := NewAttentionService(attentionTestReader{}, attentionTestPricing{workspace: PricingWorkspace{
		ValuationWindowDays: 7,
		Commodities:         []PricingCommodity{{ID: 1, Kind: "security", Code: "ACME"}, {ID: 2, Kind: "currency", Code: "USD"}, {ID: 3, Kind: "currency", Code: "EUR"}},
		Coverage: []PricingCoverage{
			{BaseCommodityID: 1, QuoteCommodityID: 3, Status: "stale", AgeDays: &age},
			{BaseCommodityID: 2, QuoteCommodityID: 3, Status: "missing"},
		},
	}}, attentionTestReconciliation{})
	for _, source := range s.Read(context.Background(), 1).Sources {
		switch source.ID {
		case "prices":
			assert.Equal(t, "ACME", source.MissingCode, "beyond the window, so missing and named")
		case "rates":
			assert.Equal(t, "USD", source.MissingCode)
		}
	}
}

func TestAttentionReconciliationNoteIsInformational(t *testing.T) {
	t.Parallel()
	ages := ReconciliationAges{OutOfDateAfterDays: 60, Accounts: []AccountReconciliationAge{
		{State: ReconciliationAgeOutOfDate, LastStatementDate: "2026-05-31"},
		{State: ReconciliationAgeOutOfDate, LastStatementDate: "2026-04-30"},
		{State: ReconciliationAgeNeverReconciled},
		{State: ReconciliationAgeReconciled, LastStatementDate: "2026-01-31"},
		{State: ReconciliationAgeNothingToReconcile},
	}}
	result := NewAttentionService(attentionTestReader{}, attentionTestPricing{}, attentionTestReconciliation{ages: ages}).Read(context.Background(), 1)
	require.Len(t, result.Notes, 1)
	note := result.Notes[0]
	assert.Equal(t, "ready", note.State)
	assert.Equal(t, 2, *note.Count)
	assert.Equal(t, 1, *note.NeverCount)
	assert.Equal(t, 60, note.OutOfDateAfterDays)
	assert.Equal(t, "2026-04-30", note.OldestDate)
	assert.Zero(t, result.TotalKnown, "notes add nothing to the counts")
	assert.True(t, result.Complete)

	failed := NewAttentionService(attentionTestReader{records: map[string]db.AttentionRecord{"drafts": {Count: 2}}}, attentionTestPricing{}, attentionTestReconciliation{err: errors.New("unavailable")}).Read(context.Background(), 1)
	assert.Equal(t, "error", failed.Notes[0].State)
	assert.Nil(t, failed.Notes[0].Count)
	assert.False(t, failed.Complete, "an unreadable note is an unchecked check")
	assert.True(t, failed.HasFailures)
	assert.Equal(t, 2, failed.TotalKnown, "known counts are kept")
}

func TestAttentionStatusListsRefreshableSourcesAndDefaultBackupPolicy(t *testing.T) {
	t.Parallel()
	text := func(value string) sql.NullString { return sql.NullString{String: value, Valid: true} }
	reader := attentionTestReader{status: db.AttentionStatus{
		TimeZone:  "Europe/Amsterdam",
		Backups:   db.AttentionRunState{LastSuccessAt: text("2026-06-01T01:15:00Z"), LatestStatus: "completed"},
		SelfCheck: db.AttentionRunState{LastFailureAt: text("2026-06-02T08:00:00Z"), LatestStatus: "errored"},
		MarketSources: []db.AttentionMarketSource{
			{ID: 1, Code: "ecb", Name: "ECB", State: db.AttentionRunState{LastSuccessAt: text("2026-06-01T16:00:00Z")}},
			{ID: 2, Code: "massive", Name: "Massive"},
			{ID: 3, Code: "twelvedata", ProviderKey: "twelve", Name: "Twelve Data", State: db.AttentionRunState{Running: true, LatestStatus: "running"}},
		},
		Connections: []db.AttentionConnection{{ID: 7, Name: "Broker", SourceKind: "trading212", State: db.AttentionRunState{LatestStatus: "fetching", Running: true}}},
	}}
	pricing := attentionTestPricing{capabilities: map[string]marketdata.ProviderCapabilities{
		"ecb": {FXRates: true}, "massive": {Splits: true}, "twelve": {Prices: true},
	}}
	status := NewAttentionService(reader, pricing, attentionTestReconciliation{}).Read(context.Background(), 1).Status
	require.NoError(t, status.Err)
	assert.Equal(t, "Europe/Amsterdam", status.TimeZone)
	assert.Equal(t, AttentionBackupStatus{AttentionRun: AttentionRun{LastSuccessAt: "2026-06-01T01:15:00Z", LatestStatus: "completed"}, Enabled: true, RetentionCount: 14}, status.Backups, "a book with no saved policy reports the default")
	assert.Equal(t, "2026-06-02T08:00:00Z", status.SelfCheck.LastFailureAt)
	require.Len(t, status.MarketSources, 2, "an event-only provider refreshes no prices or rates")
	assert.Equal(t, AttentionMarketSourceStatus{AttentionRun: AttentionRun{LastSuccessAt: "2026-06-01T16:00:00Z"}, ID: 1, Name: "ECB", FXRates: true}, status.MarketSources[0])
	assert.True(t, status.MarketSources[1].Prices, "the provider key, not the code, names the provider")
	assert.True(t, status.MarketSources[1].Running)
	require.Len(t, status.Connections, 1)
	assert.True(t, status.Connections[0].Running)

	maxAge := sql.NullInt64{Int64: 30, Valid: true}
	reader.status.BackupPolicy = &db.AttentionBackupPolicy{Enabled: false, RetentionCount: 3, RetentionMaxAgeDays: maxAge}
	status = NewAttentionService(reader, pricing, attentionTestReconciliation{}).Read(context.Background(), 1).Status
	assert.False(t, status.Backups.Enabled)
	assert.Equal(t, 3, status.Backups.RetentionCount)
	require.NotNil(t, status.Backups.RetentionMaxAgeDays)
	assert.EqualValues(t, 30, *status.Backups.RetentionMaxAgeDays)

	reader.errors = map[string]error{"status": errors.New("unavailable")}
	result := NewAttentionService(reader, pricing, attentionTestReconciliation{}).Read(context.Background(), 1)
	assert.Error(t, result.Status.Err)
	assert.Empty(t, result.Status.MarketSources)
	assert.False(t, result.Complete, "an unreadable status is an unchecked check")
	assert.True(t, result.HasFailures, "so the header shows ! rather than a zero")
	assert.Zero(t, result.TotalKnown)
}
