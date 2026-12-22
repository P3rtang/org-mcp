package option

import (
	"database/sql/driver"
	"fmt"
	"reflect"
)

// Scan implements sql.Scanner, so sqlc-generated code can scan a
// nullable column directly into an Option[T] (see the go_type
// overrides in orgmcp/sqlite/indexdb/sqlc.yaml). A NULL becomes
// None; any driver value convertible to T becomes Some(that value).
func (o *Option[T]) Scan(src any) error {
	if src == nil {
		*o = None[T]()
		return nil
	}
	value := reflect.ValueOf(src)
	target := reflect.TypeOf(*new(T))
	if !value.Type().ConvertibleTo(target) {
		return fmt.Errorf("option: cannot scan %T into Option[%s]", src, target.String())
	}
	converted, ok := value.Convert(target).Interface().(T)
	if !ok {
		return fmt.Errorf("option: cannot scan %T into Option[%s]", src, target.String())
	}
	*o = Some(converted)
	return nil
}

// Value implements driver.Valuer, so an Option[T] can be passed as a
// query argument: None becomes NULL, Some(v) becomes v.
func (o Option[T]) Value() (driver.Value, error) {
	if o.IsNone() {
		return nil, nil
	}
	switch v := any(o.value).(type) {
	case int64, float64, bool, string, []byte:
		return v, nil
	default:
		return nil, fmt.Errorf("option: unsupported driver.Value type %T", o.value)
	}
}
