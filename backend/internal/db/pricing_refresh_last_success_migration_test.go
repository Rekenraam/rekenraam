package db

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/migrations"
)

// Migration 0018 gives every existing pair its last success from the
// evidence already stored: a refresh item whose observation this source
// served, or a latest attempt that succeeded. A pair whose latest attempt
// failed keeps its earlier success (Rekenraam/rekenraam#22 review).
func TestPricingRefreshLastSuccessBackfill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database := openTestDatabase(t)
	provider, err := goose.NewProvider(goose.DialectSQLite3, database, migrations.FS)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 17)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO users(id,username,password_hash,is_owner,created_at,updated_at) VALUES(1,'owner','hash',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');
 INSERT INTO books(id,code,name,owner_user_id,created_at,updated_at,updated_by_user_id) VALUES(1,'personal','Personal',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z',1);
 INSERT INTO commodities(id,book_id,code,kind,is_builtin,created_at,created_by_user_id) VALUES
 (10,1,'EUR','currency',1,'2026-01-01T00:00:00Z',1),(11,1,'USD','currency',1,'2026-01-01T00:00:00Z',1),(12,1,'GBP','currency',1,'2026-01-01T00:00:00Z',1);
 INSERT INTO price_series(id,book_id,base_commodity_id,quote_commodity_id,quote_type,adjustment_basis,status,created_at,created_by_user_id) VALUES
 (1,1,11,10,'official_fixing','raw','active','2026-01-01T00:00:00Z',1);
 INSERT INTO price_observations(id,book_id,series_id,base_commodity_id,quote_commodity_id,quote_type,adjustment_basis,price_value,price_scale,valuation_date,source_id,provider_observation_id,derivation_json,metadata_json,recorded_at,created_by_user_id) VALUES
 (1,1,1,11,10,'official_fixing','raw',91,2,'2026-02-03',3,'f:1','{}','{}','2026-02-03T09:00:00Z',1),
 (2,1,1,11,10,'official_fixing','raw',92,2,'2026-02-04',2,'e:1','{}','{}','2026-02-04T09:00:00Z',1);
 INSERT INTO market_data_ingest_runs(id,book_id,source_id,trigger,status,started_at,finished_at) VALUES
 (1,1,2,'manual','succeeded','2026-02-03T09:00:00Z','2026-02-03T09:01:00Z'),
 (2,1,2,'manual','succeeded','2026-02-04T09:00:00Z','2026-02-04T09:01:00Z');
 -- A general sweep recorded against ECB that Frankfurter served, then an
 -- ECB-served item, which is not Frankfurter's evidence.
 INSERT INTO market_data_ingest_items(run_id,book_id,item_kind,status,local_ref_table,local_ref_id,created_at) VALUES
 (1,1,'price','succeeded','price_observations',1,'2026-02-03T09:00:30Z'),
 (2,1,'price','skipped','price_observations',2,'2026-02-04T09:00:30Z');
 INSERT INTO pricing_refresh_state(book_id,base_commodity_id,quote_commodity_id,source_id,last_attempt_at,last_error,updated_at) VALUES
 (1,11,10,3,'2026-02-05T09:00:00Z','provider timeout','2026-02-05T09:00:00Z'),
 (1,11,10,2,'2026-02-05T09:00:00Z','provider timeout','2026-02-05T09:00:00Z'),
 (1,12,10,3,'2026-02-05T10:00:00Z',NULL,'2026-02-05T10:00:00Z'),
 (1,12,10,2,'2026-02-05T10:00:00Z','never served','2026-02-05T10:00:00Z');`)
	require.NoError(t, err)

	_, err = provider.UpTo(ctx, 18)
	require.NoError(t, err)
	successes := map[[3]int64]*string{}
	rows, err := database.Query(`SELECT base_commodity_id, source_id, last_success_at FROM pricing_refresh_state`)
	require.NoError(t, err)
	defer rows.Close()
	for rows.Next() {
		var base, source int64
		var at *string
		require.NoError(t, rows.Scan(&base, &source, &at))
		successes[[3]int64{base, 10, source}] = at
	}
	require.NoError(t, rows.Err())
	value := func(key [3]int64) string {
		if successes[key] == nil {
			return ""
		}
		return *successes[key]
	}
	assert.Equal(t, "2026-02-03T09:00:30Z", value([3]int64{11, 10, 3}), "Frankfurter served it before failing, whatever source the run names")
	assert.Equal(t, "2026-02-04T09:00:30Z", value([3]int64{11, 10, 2}), "a skipped item still answered")
	assert.Equal(t, "2026-02-05T10:00:00Z", value([3]int64{12, 10, 3}), "a latest attempt that succeeded")
	assert.Empty(t, value([3]int64{12, 10, 2}), "a source that never served has no success")
}
