package optional

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

type Value[T any] struct {
	value T
	state state
}

type state uint8

const (
	absent state = iota
	null
	present
)

func Of[T any](v T) Value[T] { return Value[T]{value: v, state: present} }

func Null[T any]() Value[T] { return Value[T]{state: null} }

func (v Value[T]) Get() (T, bool) { return v.value, v.state == present }

func (v Value[T]) Or(fallback T) T {
	if v.state == present {
		return v.value
	}
	return fallback
}

func (v Value[T]) IsNull() bool { return v.state == null }

func (v Value[T]) IsZero() bool { return v.state == absent }

func (v *Value[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if v.state != present {
		return enc.WriteToken(jsontext.Null)
	}
	return json.MarshalEncode(enc, &v.value)
}

func (v *Value[T]) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		*v = Null[T]()
		return nil
	}
	var zero T
	v.value = zero
	if err := json.UnmarshalDecode(dec, &v.value); err != nil {
		return err
	}
	v.state = present
	return nil
}
