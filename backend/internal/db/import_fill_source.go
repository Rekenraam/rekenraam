package db

import "strings"

// A Trading 212 order-fill row's raw_json mixes three kinds of values: the
// execution itself, local resolution, and provider facts beside the execution.
// Only the execution decides whether the source trade changed.

// trading212FillChargeKeys are the fees, taxes and exchange rate the provider
// sent with a fill. No ledger amount depends on them, so a difference is
// reported on its own and never offers a trade correction. A row lacks a key
// when the provider did not send it, or when it was staged before the app
// read it.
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
	paths := make([]string, len(Trading212FillNonExecutionKeys))
	for i, key := range Trading212FillNonExecutionKeys {
		paths[i] = "'$." + key + "'"
	}
	list := strings.Join(paths, ", ")
	return "(json_remove(" + accepted + ".raw_json, " + list + ") <> json_remove(" + staged + ".raw_json, " + list + ")" +
		" OR " + accepted + ".normalized_json <> " + staged + ".normalized_json)"
}

// trading212FillChargesDifferSQL is true only where both rows carry a charge
// key and its values differ. A key missing from either row means "not known",
// which is not a change; its NULL comparison is never true.
func trading212FillChargesDifferSQL(accepted, staged string) string {
	comparisons := make([]string, len(trading212FillChargeKeys))
	for i, key := range trading212FillChargeKeys {
		path := ".raw_json, '$." + key + "')"
		comparisons[i] = "json_extract(" + accepted + path + " <> json_extract(" + staged + path
	}
	return "(" + strings.Join(comparisons, " OR ") + ")"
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
