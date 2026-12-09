package api

import (
	"errors"
	"net/http"

	"rekenraam/backend/internal/app"
)

// postingReentryBody names the posting an unvoid or restore cannot put back
// (Rekenraam/rekenraam#78): the account by its label parts, the entry date, the rule it breaks
// and, when one exists, the date a reopen or restore must carry.
type postingReentryBody struct {
	Rule             string                     `json:"rule"`
	EntryDate        string                     `json:"entry_date"`
	LatestChangeDate string                     `json:"latest_change_date"`
	RepairDate       string                     `json:"repair_date,omitempty"`
	Account          postingReentryAccountLabel `json:"account"`
}

type postingReentryAccountLabel struct {
	ID           int64   `json:"id"`
	Name         *string `json:"name,omitempty"`
	Code         *string `json:"code,omitempty"`
	BuiltinKey   *string `json:"builtin_key,omitempty"`
	StarterKey   *string `json:"starter_key,omitempty"`
	CurrencyCode *string `json:"currency_code,omitempty"`
}

// writePostingReentryRefusal writes POSTING_REENTRY_INELIGIBLE and reports
// whether err was that refusal.
func writePostingReentryRefusal(w http.ResponseWriter, err error) bool {
	refusal, ok := errors.AsType[app.PostingReentryIneligibleError](err)
	if !ok {
		return false
	}
	writeJSON(w, http.StatusConflict, errorResponse{Error: errorBody{
		Code:    "POSTING_REENTRY_INELIGIBLE",
		Message: refusal.Error(),
		PostingReentry: &postingReentryBody{
			Rule:             refusal.Rule,
			EntryDate:        refusal.EntryDate,
			LatestChangeDate: refusal.LatestEffectiveFrom,
			RepairDate:       refusal.RepairOn,
			Account: postingReentryAccountLabel{
				ID:           refusal.AccountID,
				Name:         nonEmptyString(refusal.Name.String),
				Code:         nonEmptyString(refusal.Code.String),
				BuiltinKey:   nonEmptyString(refusal.BuiltinKey.String),
				StarterKey:   nonEmptyString(refusal.StarterKey.String),
				CurrencyCode: nonEmptyString(refusal.CurrencyCode.String),
			},
		},
	}})
	return true
}
