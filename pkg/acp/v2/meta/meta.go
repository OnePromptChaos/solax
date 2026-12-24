package meta

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
)

type Meta map[string]jsontext.Value

func Of(values map[string]any) (Meta, error) {
	m := make(Meta, len(values))
	for key, v := range values {
		if err := m.Set(key, v); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (m *Meta) Set(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("_meta %q: %w", key, err)
	}
	if *m == nil {
		*m = Meta{}
	}
	(*m)[key] = raw
	return nil
}

func (m Meta) Get[T any](key string) (T, bool, error) {
	var v T
	raw, ok := m[key]
	if !ok {
		return v, false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, true, fmt.Errorf("_meta %q: %w", key, err)
	}
	return v, true, nil
}
