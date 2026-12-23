package app

import "encoding/json"

// ImportSourceCharge is one fee or tax as the provider sent it. Amount is the
// provider's exact number text, with its sign; the provider documents neither
// the sign nor whether the net amount includes it.
type ImportSourceCharge struct {
	Name     string
	Amount   string
	Currency string
}

// trading212SourceCharges reads the breakdown kept with an order-fill row for
// display. It returns nil when the row has none or when the stored text is not
// a list; the evidence itself stays in raw_json either way.
func trading212SourceCharges(rawJSON string) []ImportSourceCharge {
	var raw map[string]string
	if json.Unmarshal([]byte(rawJSON), &raw) != nil || raw[rawKeyKind] != trading212RawKindOrderFill || raw[rawKeyTaxes] == "" {
		return nil
	}
	var entries []map[string]json.RawMessage
	if json.Unmarshal([]byte(raw[rawKeyTaxes]), &entries) != nil {
		return nil
	}
	charges := make([]ImportSourceCharge, len(entries))
	for i, entry := range entries {
		charges[i] = ImportSourceCharge{
			Name:     sentScalarText(entry["name"]),
			Amount:   sentScalarText(entry["quantity"]), // the provider's name for the amount
			Currency: sentScalarText(entry["currency"]),
		}
	}
	return charges
}

// sentScalarText returns a JSON string's content, or a number's text exactly
// as sent. Missing, null and structured values are empty.
func sentScalarText(value json.RawMessage) string {
	var text string
	if json.Unmarshal(value, &text) == nil {
		return text
	}
	var number json.Number
	if json.Unmarshal(value, &number) == nil {
		return number.String()
	}
	return ""
}
