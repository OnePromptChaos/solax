package tsdef

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Overrides struct {
	Numbers  map[string]string   `toml:"numbers"`
	Tristate map[string][]string `toml:"tristate"`
}

var numberTypes = []string{"int32", "int64", "uint32", "uint64"}

func ParseOverrides(data []byte) (*Overrides, error) {
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var o Overrides
	if err := dec.Decode(&o); err != nil {
		return nil, fmt.Errorf("overrides: %w", err)
	}
	for key, typ := range o.Numbers {
		if !slices.Contains(numberTypes, typ) {
			return nil, fmt.Errorf("overrides: numbers.%s: %q is not one of %v", key, typ, numberTypes)
		}
		if name, member, ok := strings.Cut(key, "."); name == "" || ok && member == "" {
			return nil, fmt.Errorf("overrides: numbers.%s: want Type or Type.member", key)
		}
	}
	for version, keys := range o.Tristate {
		for _, key := range keys {
			if name, member, ok := strings.Cut(key, "."); !ok || name == "" || member == "" {
				return nil, fmt.Errorf("overrides: tristate.%s %s: want Type.member", version, key)
			}
		}
	}
	return &o, nil
}

func (o *Overrides) Apply(schema *Schema, version string) (map[string]bool, error) {
	defs := map[string]*Type{}
	for _, d := range schema.Types {
		defs[d.Name] = d.Type
	}
	applied := map[string]bool{}
	for key, typ := range o.Numbers {
		name, member, isMember := strings.Cut(key, ".")
		t := defs[name]
		if t == nil {
			continue
		}
		var targets []*Type
		if !isMember {
			targets = []*Type{t}
		} else if t.Kind == KindObject {
			for i := range t.Fields {
				if t.Fields[i].Name == member {
					targets = append(targets, t.Fields[i].Type)
				}
			}
		}
		for _, target := range targets {
			number := numberMember(target)
			if number == nil {
				return nil, fmt.Errorf("overrides: numbers.%s: %s has no single number", key, target.Kind)
			}
			if number.Number != "" {
				return nil, fmt.Errorf("overrides: numbers.%s: the Zod schema already makes it %s", key, number.Number)
			}
			number.Number = typ
			applied[key] = true
		}
	}
	for _, key := range o.Tristate[version] {
		name, member, _ := strings.Cut(key, ".")
		var f *Field
		if t := defs[name]; t != nil && t.Kind == KindObject {
			f = t.Field(member)
		}
		if f == nil {
			return nil, fmt.Errorf("overrides: tristate.%s %s names no member of that schema version", version, key)
		}
		value, nullable := f.Type.NonNull()
		if !f.Optional || !nullable {
			return nil, fmt.Errorf("overrides: tristate.%s %s: member is not optional and nullable", version, key)
		}
		if value.Kind == KindUnknown || value.Kind == KindAny {
			return nil, fmt.Errorf("overrides: tristate.%s %s: raw JSON already tells null from absent", version, key)
		}
		f.Tristate = true
	}
	return applied, nil
}

func numberMember(t *Type) *Type {
	if t.Kind == KindNumber {
		return t
	}
	var number *Type
	if t.Kind == KindUnion {
		for _, m := range t.Members {
			if m.Kind == KindNumber {
				if number != nil {
					return nil
				}
				number = m
			}
		}
	}
	return number
}
