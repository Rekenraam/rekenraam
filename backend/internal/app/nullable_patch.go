package app

// NullablePatch distinguishes omission (preserve) from explicit null (clear).
// JSON decoding belongs to the API; services retain the same distinction.
type NullablePatch[T any] struct {
	Set   bool
	Value *T
}

func NullableValue[T any](value T) NullablePatch[T] {
	return NullablePatch[T]{Set: true, Value: &value}
}

// OrKept is the value to store: the stored one when the field was omitted, and
// the zero value when it was cleared.
func (field NullablePatch[T]) OrKept(stored T) T {
	if !field.Set {
		return stored
	}
	return field.OrZero()
}

func (field NullablePatch[T]) OrZero() T {
	if field.Value != nil {
		return *field.Value
	}
	var zero T
	return zero
}
