package app

import (
	"database/sql"

	"rekenraam/backend/internal/db"
)

// Home's book snapshot (https://github.com/Rekenraam/rekenraam/issues/162).
//
// Home composes many canonical reads owned by other services. It runs them
// all over one read transaction by giving each service a copy whose
// repositories read through the snapshot handle, rather than teaching every
// repository a second, transaction-bound form. A copy keeps the original's
// clock and settings so the pinned owner day and test seams carry over.
// TestHomeSnapshotServicesReadOnlyTheSnapshot fails when a field added to one
// of these services keeps a handle to another pool.

// readingFrom is s with every summary's service reading snapshot.
func (s *HomeService) readingFrom(snapshot *sql.DB) *HomeService {
	transactions := s.transactions.readingFrom(snapshot)
	bound := func(original *TransactionService) *TransactionService {
		if original == s.transactions {
			return transactions
		}
		return original.readingFrom(snapshot)
	}
	view := &HomeService{transactions: transactions, afterRead: s.afterRead}
	if s.budgets != nil {
		budgets := *s.budgets
		budgets.repository = db.NewBudgetRepository(snapshot)
		budgets.settings = s.budgets.settings.readingFrom(snapshot)
		view.budgets = &budgets
	}
	if s.recurring != nil {
		recurring := *s.recurring
		recurring.repository = db.NewRecurringRepository(snapshot)
		recurring.transactions = bound(s.recurring.transactions)
		recurring.settings = s.recurring.settings.readingFrom(snapshot)
		view.recurring = &recurring
	}
	if s.investments != nil {
		investments := *s.investments
		investments.repository = db.NewInvestmentRepository(snapshot)
		investments.accountService = s.investments.accountService.readingFrom(snapshot)
		investments.transactionService = bound(s.investments.transactionService)
		investments.pricingService = s.investments.pricingService.readingFrom(snapshot)
		investments.settings = s.investments.settings.readingFrom(snapshot)
		view.investments = &investments
	}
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
