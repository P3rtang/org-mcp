package option

import "encoding/json"

// MarshalJSON makes Option transparent on the wire: None marshals
// as null, Some(v) marshals as v.
func (o Option[T]) MarshalJSON() ([]byte, error) {
	if o.IsNone() {
		return []byte("null"), nil
	}
	return json.Marshal(o.value)
}

// UnmarshalJSON is the inverse: null decodes to None, any other
// JSON value decodes to Some(value). A field omitted entirely
// never reaches this method and stays None (the zero value), so
// callers can distinguish omitted from an explicit zero value
// such as "" — the PATCH-style tri-state that a plain T cannot
// express.
func (o *Option[T]) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*o = None[T]()
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*o = Some(v)
	return nil
}
