package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	sqlite "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/exact"
)

// https://github.com/Rekenraam/rekenraam/issues/269: a disposal must not choose lots or a pool rate from a lot list that
// stopped on an error. Each sale fits in the two lots that arrive, so a lost
// error would commit it; for average cost, at the wrong pool rate.
func TestDisposalReportsALotReadThatFailsPartway(t *testing.T) {
	t.Parallel()
	const fifoOrLIFOLots = "SELECT lot.id, lot.remaining_quantity_value, lot.remaining_quantity_scale FROM current_investment_lots lot"
	const averageCostLots = "SELECT id, account_id, remaining_quantity_value, remaining_quantity_scale,"
	for _, test := range []struct{ method, query, message string }{
		{"fifo", fifoOrLIFOLots, "read fifo lots"},
		{"lifo", fifoOrLIFOLots, "read lifo lots"},
		{"average_cost", averageCostLots, "read average-cost lots"},
	} {
		t.Run(test.method, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			database, ownerID, currencyID := migratedInvestmentTestDatabase(t)
			accountID, commodityID, _ := createThreeLots(t, database, ownerID, currencyID)
			sale := DisposeLotsParams{
				BookID: 1, AccountID: accountID, CommodityID: commodityID,
				EventDate: "2026-04-01", QuantityValue: exact.New(100), QuantityScale: 0,
				CostBasisMethod: test.method, CreatedAt: "2026-04-01T09:00:00Z",
				ActorUserID: ownerID, OriginType: "browser_api",
				Operation: "investment.lot.dispose", ChangeReason: "sale with a failing lot read",
			}
			state := func() (lots []InvestmentLotRecord, events, audits int) {
				lots, err := NewInvestmentRepository(database).ListLots(ctx, 1, accountID, commodityID)
				require.NoError(t, err)
				require.NoError(t, database.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM investment_lot_events),
					(SELECT COUNT(*) FROM audit_events)`).Scan(&events, &audits))
				return lots, events, audits
			}
			lotsBefore, eventsBefore, auditsBefore := state()
			require.Len(t, lotsBefore, 3)

			fault := &rowReadFault{query: test.query, rows: 2}
			disposals, err := NewInvestmentRepository(openWithRowReadFault(t, database, fault)).DisposeLots(ctx, sale)
			require.Equal(t, 1, fault.fired, "the lot read must stop after two of the three lots")
			require.ErrorIs(t, err, errRowReadFault)
			assert.ErrorContains(t, err, test.message)
			assert.Empty(t, disposals)

			lotsAfter, eventsAfter, auditsAfter := state()
			assert.Equal(t, lotsBefore, lotsAfter)
			assert.Equal(t, eventsBefore, eventsAfter)
			assert.Equal(t, auditsBefore, auditsAfter)

			// Control: the same sale succeeds when the read completes.
			disposals, err = NewInvestmentRepository(database).DisposeLots(ctx, sale)
			require.NoError(t, err)
			assert.NotEmpty(t, disposals)
		})
	}
}

var errRowReadFault = errors.New("injected row read failure")

// rowReadFault makes the driver fail a query that starts with the given text
// (whitespace collapsed) after it has delivered some rows. A SQL expression
// that raises an error cannot do this for a sorted query: it fails while
// SQLite sorts, before the first row.
type rowReadFault struct {
	query string
	rows  int
	fired int
}

// openWithRowReadFault opens a second pool on the same database file whose
// one connection carries the fault.
func openWithRowReadFault(t *testing.T, database *sql.DB, fault *rowReadFault) *sql.DB {
	t.Helper()
	var path string
	require.NoError(t, database.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path))
	faulty := sql.OpenDB(rowReadFaultConnector{native: database.Driver(), dsn: sqliteAuxiliaryDSN(path, false), fault: fault})
	faulty.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, faulty.Close()) })
	return faulty
}

type rowReadFaultConnector struct {
	native driver.Driver
	dsn    string
	fault  *rowReadFault
}

func (c rowReadFaultConnector) Driver() driver.Driver { return c.native }

func (c rowReadFaultConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.native.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return rowReadFaultConn{SQLiteConn: conn.(*sqlite.SQLiteConn), fault: c.fault}, nil
}

type rowReadFaultConn struct {
	*sqlite.SQLiteConn
	fault *rowReadFault
}

func (c rowReadFaultConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.SQLiteConn.QueryContext(ctx, query, args)
	if err != nil || !strings.HasPrefix(strings.Join(strings.Fields(query), " "), c.fault.query) {
		return rows, err
	}
	return &rowReadFaultRows{Rows: rows, fault: c.fault}, nil
}

type rowReadFaultRows struct {
	driver.Rows
	fault     *rowReadFault
	delivered int
}

func (r *rowReadFaultRows) Next(values []driver.Value) error {
	if r.delivered == r.fault.rows {
		r.fault.fired++
		return errRowReadFault
	}
	r.delivered++
	return r.Rows.Next(values)
}
