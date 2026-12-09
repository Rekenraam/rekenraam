package api

import "database/sql"

// The one home for the optional response fields a zero value leaves out
// (https://github.com/Rekenraam/rekenraam/issues/124): each helper turns its
// type's zero, or SQL NULL, into nil.

// nonEmptyString is nil for the empty string and otherwise points at a copy.
func nonEmptyString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// nonEmptyNullString is nil for NULL and for a valid empty string.
func nonEmptyNullString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return nonEmptyString(value.String)
}

// nonZeroInt64 is nil for zero, the unset ID, and otherwise points at a copy.
func nonZeroInt64(value int64) *int64 {
	if value == 0 {
		return nil
	}
	return &value
}
