package app

import "database/sql"

// The one home for converting nullable SQL values into the optional pointers
// the service types carry
// (https://github.com/Rekenraam/rekenraam/issues/124). Each helper copies the
// value, so the pointer never aliases the scanned record.

// nullInt64Ptr is nil for NULL and otherwise points at the value.
func nullInt64Ptr(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	result := value.Int64
	return &result
}

// nullIntPtr is nullInt64Ptr for fields the service types hold as int.
func nullIntPtr(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	result := int(value.Int64)
	return &result
}

// nullStringPtr is nil for NULL and keeps every other value, the empty
// string included. Wrap it in nonEmpty when an empty string must read as
// absent too.
func nullStringPtr(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	result := value.String
	return &result
}

// nonEmpty turns a pointer to the empty string into nil and returns any
// other pointer unchanged.
func nonEmpty(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	return value
}
