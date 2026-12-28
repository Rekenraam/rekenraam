package db

import (
	"database/sql"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/Rekenraam/rekenraam/issues/314. A category lifecycle
// command writes a new version from this copy, so a field it leaves out is
// erased.
func TestAccountSpecFromRecordCopiesEveryField(t *testing.T) {
	t.Parallel()
	var record AccountRecord
	fields := reflect.ValueOf(&record).Elem()
	for i := range fields.NumField() {
		field := fields.Field(i)
		switch field.Interface().(type) {
		case string:
			field.SetString("set")
		case bool:
			field.SetBool(true)
		case int64:
			field.SetInt(7)
		case sql.NullString:
			field.Set(reflect.ValueOf(sql.NullString{String: "set", Valid: true}))
		case sql.NullInt64:
			field.Set(reflect.ValueOf(sql.NullInt64{Int64: 7, Valid: true}))
		default:
			t.Fatalf("fill AccountRecord.%s", fields.Type().Field(i).Name)
		}
	}
	spec := reflect.ValueOf(accountSpecFromRecord(record))
	for i := range spec.NumField() {
		// A currency to create is an instruction, not a stored field.
		if name := spec.Type().Field(i).Name; name != "EnsureDefaultCurrency" {
			assert.False(t, spec.Field(i).IsZero(), "accountSpecFromRecord leaves out %s", name)
		}
	}
}
