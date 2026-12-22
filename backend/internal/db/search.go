package db

import (
	"context"
	"database/sql"
	"fmt"
)

// SearchCatalogItem carries reference identity only, never transaction content.
type SearchCatalogItem struct {
	Kind       string
	ID         int64
	Name       string
	Code       string
	BuiltinKey string
	// StarterKey and CurrencyCode label an unnamed starter account; NULL for
	// other accounts, categories and instruments (#597 sweep).
	StarterKey   sql.NullString
	CurrencyCode sql.NullString
	// Status is NULL for payees, which have no archive
	// (https://github.com/Rekenraam/rekenraam/issues/185).
	Status      sql.NullString
	AccountKind string
	// The account's institution, for the account switcher's grouping and
	// its institution and country search ([#19](https://github.com/Rekenraam/rekenraam/issues/19)); NULL for other kinds and
	// for accounts without one.
	InstitutionID          sql.NullInt64
	InstitutionName        sql.NullString
	InstitutionCountryCode sql.NullString
	// A category's parent category, which draws the category switcher as a
	// tree ([#19](https://github.com/Rekenraam/rekenraam/issues/19)); NULL for top-level categories and other kinds.
	ParentCategoryID sql.NullInt64
	// An instrument with an open position, long or short, in any account,
	// which the instrument switcher lists first ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). A fact, never a
	// quantity; false for other kinds.
	Held bool
}

type SearchRepository struct{ database *sql.DB }

func NewSearchRepository(database *sql.DB) *SearchRepository {
	return &SearchRepository{database: database}
}

func (r *SearchRepository) Catalog(ctx context.Context, bookID int64, afterKind string, afterID int64, limit int) ([]SearchCatalogItem, error) {
	// A single composed read. Cursor by stable identity, never translated name.
	// The held set is one uncorrelated subquery, read once rather than once per
	// instrument: no lot index leads with the commodity.
	rows, err := r.database.QueryContext(ctx, `WITH catalog AS (
 SELECT CASE WHEN `+categoryAccountPredicate("av")+` THEN 'category' ELSE 'account' END AS kind,
 a.id, COALESCE(av.name,'' ) AS name, COALESCE(av.code,'') AS code,
 COALESCE(json_extract(av.metadata_json, '$.category.builtin_key'),'') AS builtin_key,
 `+accountMetadataTextSQL("av", "starter_key")+` AS starter_key, `+accountMetadataTextSQL("av", "currency_code")+` AS currency_code,
 av.status, av.account_kind,
 av.institution_id, iv.name AS institution_name, NULLIF(iv.country_code,'') AS institution_country_code,
 CASE WHEN `+categoryAccountPredicate("av")+` THEN av.parent_account_id END AS parent_category_id, 0 AS held
 FROM accounts a JOIN `+CurrentReferenceVersions(ctx, "account")+` av ON av.account_id=a.id
 LEFT JOIN institutions i ON i.id=av.institution_id AND i.book_id=a.book_id
 LEFT JOIN `+CurrentReferenceVersions(ctx, "institution")+` iv ON iv.institution_id=i.id
 WHERE a.book_id=? AND a.system_role IS NULL AND av.account_kind NOT IN ('security_holding','fund_holding')
 UNION ALL
 SELECT 'instrument', ii.commodity_id, iiv.display_name,
 CASE WHEN iiv.symbol IS NULL OR iiv.symbol = c.code THEN c.code ELSE iiv.symbol || ' ' || c.code END, '', NULL, NULL, iiv.status, '', NULL, NULL, NULL, NULL,
 ii.commodity_id IN (SELECT lot.commodity_id FROM current_investment_lots lot
  WHERE lot.book_id=? AND lot.status='open' AND lot.remaining_quantity_value <> '0')
 FROM investment_instruments ii JOIN commodities c ON c.id=ii.commodity_id
 JOIN `+CurrentReferenceVersions(ctx, "investment_instrument")+` iiv ON iiv.instrument_id=ii.id
 WHERE ii.book_id=?
 UNION ALL
 SELECT 'payee', p.id, pv.name, '', '', NULL, NULL, NULL, '', NULL, NULL, NULL, NULL, 0
 FROM payees p JOIN `+CurrentReferenceVersions(ctx, "payee")+` pv ON pv.payee_id=p.id
 WHERE p.book_id=?
 ) SELECT kind,id,name,code,builtin_key,starter_key,currency_code,status,account_kind,
 institution_id,institution_name,institution_country_code,parent_category_id,held FROM catalog
 WHERE kind > ? OR (kind = ? AND id > ?) ORDER BY kind,id LIMIT ?`, bookID, bookID, bookID, bookID, afterKind, afterKind, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("read search catalog: %w", err)
	}
	defer rows.Close()
	items := make([]SearchCatalogItem, 0)
	for rows.Next() {
		var item SearchCatalogItem
		if err := rows.Scan(&item.Kind, &item.ID, &item.Name, &item.Code, &item.BuiltinKey, &item.StarterKey, &item.CurrencyCode, &item.Status, &item.AccountKind,
			&item.InstitutionID, &item.InstitutionName, &item.InstitutionCountryCode, &item.ParentCategoryID, &item.Held); err != nil {
			return nil, fmt.Errorf("scan search catalog: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
