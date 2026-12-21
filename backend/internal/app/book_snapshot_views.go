package app

import (
	"context"
	"database/sql"

	"rekenraam/backend/internal/db"
)

// Book snapshot views (https://github.com/Rekenraam/rekenraam/issues/162,
// https://github.com/Rekenraam/rekenraam/issues/180).
//
// Home and the Reports and Planning overviews compose canonical reads owned by
// other services. Each runs them all over one read transaction by giving each
// service a copy whose repositories read through the snapshot handle, rather
// than teaching every repository a second, transaction-bound form. A copy
// keeps the original's clock and settings so the pinned owner day and test
// seams carry over. TestHomeSnapshotServicesReadOnlyTheSnapshot and
// TestSectionOverviewSnapshotServicesReadOnlyTheSnapshot fail when a field
// added to one of these services keeps a handle to another pool.

// withBookSnapshot runs read over one read transaction on the ledger snapshot
// pool (the WAL reader in the runtime), with views bound to it.
func (s *TransactionService) withBookSnapshot(ctx context.Context, read func(ctx context.Context, views snapshotViews) error) error {
	return s.ledgerSnapshots.WithBookSnapshot(ctx, func(ctx context.Context, snapshot *sql.DB) error {
		return read(ctx, newSnapshotViews(snapshot, s))
	})
}

// snapshotViews builds service copies that read one snapshot. Services that
// held the same TransactionService share one bound copy of it.
type snapshotViews struct {
	snapshot     *sql.DB
	original     *TransactionService
	transactions *TransactionService
}

func newSnapshotViews(snapshot *sql.DB, transactions *TransactionService) snapshotViews {
	return snapshotViews{snapshot: snapshot, original: transactions, transactions: transactions.readingFrom(snapshot)}
}

func (v snapshotViews) transactionsFor(original *TransactionService) *TransactionService {
	if original == v.original {
		return v.transactions
	}
	return original.readingFrom(v.snapshot)
}

func (v snapshotViews) budgets(s *BudgetService) *BudgetService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = db.NewBudgetRepository(v.snapshot)
	view.settings = s.settings.readingFrom(v.snapshot)
	return &view
}

func (v snapshotViews) recurring(s *RecurringService) *RecurringService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = db.NewRecurringRepository(v.snapshot)
	view.transactions = v.transactionsFor(s.transactions)
	view.settings = s.settings.readingFrom(v.snapshot)
	return &view
}

func (v snapshotViews) investments(s *InvestmentService) *InvestmentService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = db.NewInvestmentRepository(v.snapshot)
	view.accountService = s.accountService.readingFrom(v.snapshot)
	view.transactionService = v.transactionsFor(s.transactionService)
	view.pricingService = s.pricingService.readingFrom(v.snapshot)
	view.settings = s.settings.readingFrom(v.snapshot)
	return &view
}

// readingFrom is s with every summary's service reading snapshot.
func (s *HomeService) readingFrom(snapshot *sql.DB) *HomeService {
	views := newSnapshotViews(snapshot, s.transactions)
	view := &HomeService{transactions: views.transactions, afterRead: s.afterRead,
		budgets: views.budgets(s.budgets), recurring: views.recurring(s.recurring), investments: views.investments(s.investments)}
	if s.backups != nil {
		backups := *s.backups
		backups.repository = db.NewBackupRepository(snapshot)
		backups.backgroundWork = rebound(s.backups.backgroundWork, snapshot, db.NewBackgroundWorkRepository)
		// Home reads backup status only; it never copies the book.
		backups.readOnly = nil
		backups.selfCheck = nil
		view.backups = &backups
	}
	return view
}

func (s *TransactionService) readingFrom(snapshot *sql.DB) *TransactionService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = db.NewTransactionRepository(snapshot)
	view.ledgerSnapshots = view.repository
	view.payeeRepository = rebound(s.payeeRepository, snapshot, db.NewPayeeRepository)
	view.accountRepository = rebound(s.accountRepository, snapshot, db.NewAccountRepository)
	view.commodityRepository = rebound(s.commodityRepository, snapshot, db.NewCommodityRepository)
	view.pricingRepository = rebound(s.pricingRepository, snapshot, db.NewPricingRepository)
	view.settings = s.settings.readingFrom(snapshot)
	return &view
}

func (s *SettingsService) readingFrom(snapshot *sql.DB) *SettingsService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = db.NewSettingsRepository(snapshot)
	return &view
}

func (s *AccountService) readingFrom(snapshot *sql.DB) *AccountService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = rebound(s.repository, snapshot, db.NewAccountRepository)
	view.institutionRepository = rebound(s.institutionRepository, snapshot, db.NewInstitutionRepository)
	if s.setupService != nil {
		view.setupService = NewSetupService(db.NewSetupRepository(snapshot))
	}
	view.settings = s.settings.readingFrom(snapshot)
	return &view
}

func (s *PricingService) readingFrom(snapshot *sql.DB) *PricingService {
	if s == nil {
		return nil
	}
	view := *s
	view.repository = rebound(s.repository, snapshot, db.NewPricingRepository)
	view.snapshots = rebound(s.snapshots, snapshot, db.NewPricingRepository)
	view.settings = s.settings.readingFrom(snapshot)
	return &view
}

// rebound is a repository like current over snapshot, or nil when the service
// runs without one.
func rebound[T any](current *T, snapshot *sql.DB, build func(*sql.DB) *T) *T {
	if current == nil {
		return nil
	}
	return build(snapshot)
}
