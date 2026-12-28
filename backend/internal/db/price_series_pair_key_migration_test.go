package db

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/migrations"
)

// Migration 0023 lets one provider series ID serve several pairs of a source
// (https://github.com/Rekenraam/rekenraam/issues/374). It keeps the stored
// series and observations and still refuses a second equal series.
func TestPriceSeriesPairKeyMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database := openTestDatabase(t)
	provider, err := goose.NewProvider(goose.DialectSQLite3, database, migrations.FS)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 22)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO users(id,username,password_hash,is_owner,created_at,updated_at) VALUES(1,'owner','hash',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
 INSERT INTO books(id,code,name,owner_user_id,created_at,updated_at,updated_by_user_id) VALUES(1,'personal','Personal',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',1);
 INSERT INTO commodities(id,book_id,code,kind,is_builtin,created_at,created_by_user_id) VALUES
 (10,1,'EUR','currency',1,'2026-01-01T00:00:00Z',1),(11,1,'USD','currency',1,'2026-01-01T00:00:00Z',1),(12,1,'CRYPTO-BTC','crypto',0,'2026-01-01T00:00:00Z',1),(13,1,'CRYPTO-ETH','crypto',0,'2026-01-01T00:00:00Z',1);`)
	require.NoError(t, err)

	series := func(id, base, quote int64, quoteType, basis string, market any) error {
		_, err := database.Exec(`INSERT INTO price_series(id,book_id,base_commodity_id,quote_commodity_id,source_id,quote_type,adjustment_basis,market_code,provider_series_id,status,created_at,created_by_user_id)
 VALUES(?,1,?,?,2,?,?,?,'bitcoin','active','2026-01-01T00:00:00Z',1)`, id, base, quote, quoteType, basis, market)
		return err
	}
	require.NoError(t, series(1, 12, 10, "spot_mid", "raw", nil))
	_, err = database.Exec(`INSERT INTO price_observations(id,book_id,series_id,base_commodity_id,quote_commodity_id,quote_type,adjustment_basis,price_value,price_scale,valuation_date,source_id,provider_observation_id,derivation_json,metadata_json,recorded_at,created_by_user_id)
 VALUES(1,1,1,12,10,'spot_mid','raw',65000,0,'2026-06-12',2,'quote:a','{}','{}','2026-06-12T12:00:00Z',1)`)
	require.NoError(t, err)
	require.True(t, IsSQLiteUniqueConstraint(series(2, 12, 11, "spot_mid", "raw", nil)), "the old index refuses a second pair")
	before := captureLedgerState(t, database)

	_, err = provider.UpTo(ctx, 23)
	require.NoError(t, err)

	after := captureLedgerState(t, database)
	for _, table := range []string{"price_series", "price_observations"} {
		require.NotEmpty(t, before[table].rows)
		assert.Equal(t, before[table], after[table], table)
	}
	assert.True(t, IsSQLiteUniqueConstraint(series(3, 12, 10, "spot_mid", "raw", nil)), "an equal series")
	assert.True(t, IsSQLiteUniqueConstraint(series(3, 12, 10, "spot_mid", "raw", "")), "no market is one market, NULL or empty")
	for i, distinct := range []struct {
		name             string
		base, quote      int64
		quoteType, basis string
		market           any
	}{
		{"quote", 12, 11, "spot_mid", "raw", nil},
		{"base", 13, 10, "spot_mid", "raw", nil},
		{"quote type", 12, 10, "close", "raw", nil},
		{"basis", 12, 10, "spot_mid", "total_return", nil},
		{"market", 12, 10, "spot_mid", "raw", "XAMS"},
	} {
		id := int64(10 + i)
		assert.NoError(t, series(id, distinct.base, distinct.quote, distinct.quoteType, distinct.basis, distinct.market), distinct.name)
		assert.True(t, IsSQLiteUniqueConstraint(series(id+100, distinct.base, distinct.quote, distinct.quoteType, distinct.basis, distinct.market)), "%s twice", distinct.name)
	}
}
