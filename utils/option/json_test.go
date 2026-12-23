package option

import (
	"encoding/json"
	"testing"
)

// jsonSubject is the interface under test: Option's JSON
// transparency. Omitted and explicit-null both decode to None;
// an explicit "" decodes to Some("") — the tri-state plain
// values cannot express.
type jsonSubject interface {
	decodeField(data []byte) (Option[string], error)
	encode(o Option[string]) (string, error)
	decodeInt(data []byte) (Option[int], error)
}

type liveJSON struct{}

type contentHolder struct {
	Content Option[string] `json:"content,omitempty"`
}

func (liveJSON) decodeField(data []byte) (Option[string], error) {
	var h contentHolder
	if err := json.Unmarshal(data, &h); err != nil {
		return None[string](), err
	}
	return h.Content, nil
}

func (liveJSON) encode(o Option[string]) (string, error) {
	b, err := json.Marshal(o)
	return string(b), err
}

func (liveJSON) decodeInt(data []byte) (Option[int], error) {
	var o Option[int]
	if err := json.Unmarshal(data, &o); err != nil {
		return None[int](), err
	}
	return o, nil
}

type jsonCase struct {
	caseName string
	input    string
	want     Option[string]
	wantErr  bool
}

func (c jsonCase) name() string { return c.caseName }

func TestOptionJSONDecodeField(t *testing.T) {
	cases := []jsonCase{
		{"omitted field is None", `{}`, None[string](), false},
		{"explicit null is None", `{"content":null}`, None[string](), false},
		{"explicit empty string is Some empty", `{"content":""}`, Some(""), false},
		{"value is Some value", `{"content":"hello"}`, Some("hello"), false},
		{"wrong type errors", `{"content":42}`, None[string](), true},
	}
	subject := jsonSubject(liveJSON{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			got, err := subject.decodeField([]byte(tc.input))
			if tc.wantErr {
				if err == nil {
					t.Errorf("decode %s: expected error, got %v", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("decode %s: unexpected error %v", tc.input, err)
			}
			gv, gok := got.Split()
			wv, wok := tc.want.Split()
			if gv != wv || gok != wok {
				t.Errorf("decode %s = (%q, some=%v), want (%q, some=%v)", tc.input, gv, gok, wv, wok)
			}
		})
	}
}

type jsonEncodeCase struct {
	caseName string
	input    Option[string]
	want     string
}

func (c jsonEncodeCase) name() string { return c.caseName }

func TestOptionJSONEncode(t *testing.T) {
	cases := []jsonEncodeCase{
		{"none encodes as null", None[string](), `null`},
		{"some empty encodes as empty string", Some(""), `""`},
		{"some value encodes as value", Some("hello"), `"hello"`},
	}
	subject := jsonSubject(liveJSON{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			got, err := subject.encode(tc.input)
			if err != nil {
				t.Fatalf("encode: unexpected error %v", err)
			}
			if got != tc.want {
				t.Errorf("encode = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestOptionJSONInt(t *testing.T) {
	subject := jsonSubject(liveJSON{})
	got, err := subject.decodeInt([]byte(`0`))
	if err != nil {
		t.Fatalf("decode 0: unexpected error %v", err)
	}
	if v, ok := got.Split(); !ok || v != 0 {
		t.Errorf("decode 0 = (%d, some=%v), want (0, some=true)", v, ok)
	}
	b, err := json.Marshal(got)
	if err != nil || string(b) != "0" {
		t.Errorf("encode Some(0) = %s, %v; want 0", b, err)
	}
}
