package result

import "reflect"

// WrappedType returns the reflect.Type of T. reflect has no
// accessor for instantiated type arguments, but a generic
// method closes over T — so reflection-driven consumers (the
// MCP schema generator unwraps transparent wrappers through
// this method, same as option.Option) can ask a Result
// instance what it wraps instead of sniffing type/name strings.
func (o Result[T]) WrappedType() reflect.Type {
	return reflect.TypeOf((*T)(nil)).Elem()
}
