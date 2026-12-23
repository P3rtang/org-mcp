package option

import "reflect"

// GetSchema makes Option[T] satisfy the MCP schema generator's
// DefinedSchema interface (mcp/schema.go): an Option field
// advertises the schema of T itself, matching the transparent
// JSON encoding. Without it the generator would emit an empty
// object schema (Option's fields are unexported). The kind
// mapping mirrors mcp's generateTypeSchema for the types an
// Option commonly wraps.
func (o Option[T]) GetSchema() map[string]any {
	return schemaOf(o.WrappedType())
}

// WrappedType returns the reflect.Type of T. reflect has no
// accessor for instantiated type arguments, but a generic
// method closes over T — so schema generators (and any other
// reflection-driven consumer) can ask an Option instance what
// it wraps instead of sniffing type/name strings.
func (o Option[T]) WrappedType() reflect.Type {
	return reflect.TypeOf((*T)(nil)).Elem()
}

func schemaOf(t reflect.Type) map[string]any {
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaOf(t.Elem())}
	default:
		return map[string]any{"type": "string"}
	}
}
