package db

import "strings"

// A Trading 212 order-fill row's raw_json mixes three kinds of values: the
// execution itself, local resolution, and provider facts beside the execution.
// Only the execution decides whether the source trade changed.

// trading212FillChargeKeys are the fees, taxes and exchange rate the provider
// sent with a fill. No ledger amount depends on them, so a difference is
// reported on its own and never offers a trade correction. A row lacks a key
// when the provider did not send it.
var trading212FillChargeKeys = []string{"fx_rate", "taxes"}

// Trading212FillNonExecutionKeys lists the raw_json keys that never make a
// fill a source revision: ids resolved locally, the advisory order lifecycle
// status, and the charge evidence.
var Trading212FillNonExecutionKeys = append([]string{
	"resolved_commodity_id", "resolved_holding_account_id", "order_status",
}, trading212FillChargeKeys...)

// trading212FillExecutionDiffersSQL compares two order-fill staged rows, named
// by their table aliases. The app's staging check applies the same keys.
func trading212FillExecutionDiffersSQL(accepted, staged string) string {
	paths := jsonPathListSQL(Trading212FillNonExecutionKeys)
	return "(json_remove(" + accepted + ".raw_json, " + paths + ") <> json_remove(" + staged + ".raw_json, " + paths + ")" +
		" OR " + accepted + ".normalized_json <> " + staged + ".normalized_json)"
}

// trading212FillChargesDifferSQL compares the charge evidence of two rows. With
// several paths json_extract returns one array, so a value that was not sent
// compares as null instead of making the comparison NULL.
func trading212FillChargesDifferSQL(accepted, staged string) string {
	paths := jsonPathListSQL(trading212FillChargeKeys)
	return "json_extract(" + accepted + ".raw_json, " + paths + ") <> json_extract(" + staged + ".raw_json, " + paths + ")"
}

func jsonPathListSQL(keys []string) string {
	return "'$." + strings.Join(keys, "', '$.") + "'"
}

// acceptedTrading212FillSQL tests staged row s against the latest accepted
// provider snapshot ("original") of the same fill identity.
func acceptedTrading212FillSQL(condition string) string {
	return `EXISTS(SELECT 1 FROM import_commit_identities identity_row
		JOIN import_staged_rows original ON original.committed_identity_id = identity_row.id
		WHERE identity_row.book_id = s.book_id
			AND identity_row.dedupe_fingerprint = s.dedupe_fingerprint
			AND identity_row.source_kind = 'trading212'
			AND original.commit_status = 'committed'
			AND json_extract(original.raw_json, '$.kind') = 'trading212_order_fill'
			AND json_extract(s.raw_json, '$.kind') = 'trading212_order_fill'
			AND original.id = (SELECT MAX(latest.id) FROM import_staged_rows latest
				WHERE latest.committed_identity_id = identity_row.id
					AND latest.commit_status = 'committed'
					AND json_extract(latest.raw_json, '$.kind') = 'trading212_order_fill')
			AND ` + condition + `)`
}
