package db

// operationJournals pairs each investment operation link with the transaction
// that holds its journal. A link is immutable evidence of the version it was
// recorded on, while reconciling, clearing or reordering appends versions that
// change no fact. So a reader that needs an operation's current journal, or a
// transaction's operation, goes through the transaction: join this on
// transaction_id, never a link's transaction_version_id to a current version
// (https://github.com/Rekenraam/rekenraam/issues/337).
//
// A transaction has at most one operation; the self-check reports a second.
const operationJournals = `(
	SELECT recorded_link.book_id, recorded_link.operation_id, recorded_link.role, recorded.transaction_id
	FROM investment_operation_journal_links recorded_link
	JOIN transaction_versions recorded ON recorded.id = recorded_link.transaction_version_id
)`

// systemLabelColumn is a stable code for a journal the system posts without
// user text (T-136; an outbound transfer's basis bridge too), or that a share
// exchange (#178), cash-and-stock merger (#181) or spin-off (#180) posts; the
// frontend localizes it. It reads the selected transaction t.
const systemLabelColumn = `COALESCE(
	(SELECT journal.role FROM ` + operationJournals + ` journal
		WHERE journal.transaction_id = t.id AND journal.role IN ('split_adjustment', 'transfer_bridge')),
	(SELECT op.operation_kind FROM ` + operationJournals + ` journal
		JOIN investment_operations op ON op.id = journal.operation_id
		WHERE journal.transaction_id = t.id AND journal.role = 'primary'
			AND op.operation_kind IN ('share_exchange', 'cash_and_stock_merger', 'spin_off')), '')`
