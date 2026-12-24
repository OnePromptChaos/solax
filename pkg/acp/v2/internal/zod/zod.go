package zod

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
)

type Kind uint8

const (
	KindInvalid Kind = iota
	KindRef
	KindOptional
	KindNullish
	KindNullable
	KindDefault
	KindCatch
	KindRequiredCatch
	KindUnknown
	KindAny
	KindNever
	KindUnion
	KindIntersection
	KindExcludeTags
	KindPreserve
	KindOpenTags
	KindDropMalformedTag
	KindMin
	KindMax
	KindGte
	KindLte
	KindRegex
	KindInt
	KindNull
	KindString
	KindBoolean
	KindNumber
	KindLiteral
	KindURL
	KindDateTime
	KindArray
	KindSkipArray
	KindObject
	KindRecord
	KindWideInt
	KindNullDefault
	KindExactlyOne
	KindForbidKeys
	KindReservedTags
	KindAllowedTags
	KindCompanionKey
)

type Rule struct {
	Kind    Kind
	Ref     string
	Inner   *Rule
	Members []*Rule
	Fields  []Field
	Key     *Rule
	Value   jsontext.Value
	Tag     string
	Tags    []string
	Regexp  *regexp.Regexp
	Offset  bool
	Loose   bool
	Keys    [][]string

	target      *Rule
	bound       float64
	lit         jsontext.Value
	flat        *Rule
	tag         string
	cases       map[string]*Rule
	fallback    *Rule
	value       *node
	absent      outcome
	absentOK    bool
	absentReady bool
}

type Field struct {
	Name   string
	Schema *Rule
}

type Registry map[string]*Rule

func Link(r Registry) Registry {
	l := &linker{r: r, seen: map[*Rule]bool{}, flattened: map[*Rule]bool{}}
	for _, name := range slices.Sorted(maps.Keys(r)) {
		l.walk(r[name])
	}
	for s := range l.seen {
		switch s.Kind {
		case KindIntersection:
			l.flatten(s)
		case KindUnion:
			l.index(s)
		}
	}
	for s := range l.seen {
		switch s.Kind {
		case KindOptional, KindNullish, KindCatch:
			result, err := r.apply(s.Inner, nil, nil, 0)
			s.absent, s.absentOK, s.absentReady = result, err == nil, true
		}
	}
	return r
}

type linker struct {
	r         Registry
	seen      map[*Rule]bool
	flattened map[*Rule]bool
}

func (l *linker) walk(s *Rule) {
	if s == nil || l.seen[s] {
		return
	}
	l.seen[s] = true
	for _, c := range s.children() {
		l.walk(c)
	}
	switch s.Kind {
	case KindRef:
		if s.target = l.r[s.Ref]; s.target == nil {
			panic("zod: unresolved schema " + s.Ref)
		}
	case KindMin, KindMax, KindGte, KindLte:
		bound, err := strconv.ParseFloat(string(s.Value), 64)
		if err != nil {
			panic(fmt.Sprintf("zod: invalid bound %s", s.Value))
		}
		s.bound = bound
	case KindLiteral:
		s.lit = s.Value.Clone()
		if err := s.lit.Canonicalize(); err != nil {
			panic(fmt.Sprintf("zod: invalid literal %s", s.Value))
		}
	case KindExactlyOne:
		if len(s.Keys) != len(s.Members) {
			panic("zod: exactlyOne needs one key list per member")
		}
	case KindCompanionKey:
		if len(s.Tags) != 1 {
			panic("zod: companionKey needs one companion key")
		}
	case KindDefault, KindCatch, KindRequiredCatch, KindNullDefault:
		if s.Value != nil {
			if !s.Value.IsValid() {
				panic(fmt.Sprintf("zod: invalid default %s", s.Value))
			}
			s.value = parseTree(s.Value)
		}
	}
}

func (s *Rule) children() []*Rule {
	out := append([]*Rule{s.Inner, s.Key}, s.Members...)
	for _, f := range s.Fields {
		out = append(out, f.Schema)
	}
	return slices.DeleteFunc(out, func(c *Rule) bool { return c == nil })
}

func (l *linker) object(s *Rule) *Rule {
	for range 64 {
		switch {
		case s == nil:
			return nil
		case s.Kind == KindRef:
			s = s.target
		case s.Kind == KindIntersection:
			l.flatten(s)
			if s.flat == nil {
				return nil
			}
			s = s.flat
		case s.Kind == KindObject:
			return s
		default:
			return nil
		}
	}
	return nil
}

func (l *linker) flatten(s *Rule) {
	if l.flattened[s] {
		return
	}
	l.flattened[s] = true
	flat := &Rule{Kind: KindObject}
	names := map[string]bool{}
	for _, m := range s.Members {
		o := l.object(m)
		if o == nil {
			return
		}
		flat.Loose = flat.Loose || o.Loose
		for _, f := range o.Fields {
			if names[f.Name] {
				return
			}
			names[f.Name] = true
			flat.Fields = append(flat.Fields, f)
		}
	}
	s.flat = flat
}

func (l *linker) index(s *Rule) {
	if len(s.Members) < 2 {
		return
	}
	for _, name := range l.literalNames(s.Members) {
		cases := map[string]*Rule{}
		var fallback *Rule
		for _, m := range s.Members {
			if value, ok := l.literalField(m, name); ok && cases[value] == nil {
				cases[value] = m
			} else if m.Kind == KindExcludeTags && m.Tag == name && fallback == nil {
				fallback = m
			} else {
				cases = nil
				break
			}
		}
		if cases == nil || (fallback != nil && !excludesAll(fallback, cases)) {
			continue
		}
		s.tag, s.cases, s.fallback = name, cases, fallback
		return
	}
}

func (l *linker) literalNames(members []*Rule) []string {
	for _, m := range members {
		if o := l.object(m); o != nil {
			names := make([]string, len(o.Fields))
			for i, f := range o.Fields {
				names[i] = f.Name
			}
			return names
		}
	}
	return nil
}

func excludesAll(fallback *Rule, cases map[string]*Rule) bool {
	for value := range cases {
		if !slices.Contains(fallback.Tags, value) {
			return false
		}
	}
	return true
}

func (l *linker) literalField(m *Rule, name string) (string, bool) {
	o := l.object(m)
	if o == nil {
		return "", false
	}
	for _, f := range o.Fields {
		if f.Name != name || f.Schema.Kind != KindLiteral || f.Schema.Value.Kind() != '"' {
			continue
		}
		return Unquote(f.Schema.Value), true
	}
	return "", false
}

func Decode[T any](r Registry, name string, raw []byte, opts ...json.Options) (T, error) {
	var value T
	normalized, err := r.normalize(name, raw)
	if err != nil {
		return value, err
	}
	if err = json.Unmarshal(normalized, &value, opts...); err != nil {
		return value, fmt.Errorf("%s: decode normalized value: %w", name, err)
	}
	return value, nil
}

func (r Registry) Normalize(name string, raw []byte) (jsontext.Value, error) {
	normalized, err := r.normalize(name, raw)
	return normalized.Clone(), err
}

func (r Registry) normalize(name string, raw []byte) (jsontext.Value, error) {
	if !jsontext.Value(raw).IsValid() {
		return nil, fmt.Errorf("%s: invalid JSON", name)
	}
	schema := r[name]
	if schema == nil {
		return nil, fmt.Errorf("unknown Zod schema %s", name)
	}
	result, err := r.apply(schema, parseTree(raw), nil, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if result.n == nil {
		return nil, fmt.Errorf("%s: top-level value became undefined", name)
	}
	if result.n.raw != nil {
		return bytes.TrimSpace(result.n.raw), nil
	}
	return encode(nil, result.n), nil
}

func Equal(a, b jsontext.Value) bool {
	left, right := a.Clone(), b.Clone()
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	if left.Canonicalize() != nil || right.Canonicalize() != nil {
		return false
	}
	return bytes.Equal(left, right)
}

func Unmarshaler[T any](r Registry, name string, opts ...json.Options) *json.Unmarshalers {
	return json.UnmarshalFromFunc(func(dec *jsontext.Decoder, out *T) error {
		raw, err := dec.ReadValue()
		if err != nil {
			return err
		}
		v, err := Decode[T](r, name, raw, opts...)
		if err != nil {
			return err
		}
		*out = v
		return nil
	})
}
