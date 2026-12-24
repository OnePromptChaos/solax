package union

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"sync"

	"github.com/austiecodes/solax/pkg/acp/v2/internal/zod"
)

type Rule struct {
	Null     bool
	NonNull  bool
	Required []string
	NotNull  []string
	Tags     []Tag
	Literal  jsontext.Value
}

type Tag struct {
	Name  string
	Value jsontext.Value
}

type Rules map[reflect.Type][]Rule

type Group struct {
	Type  reflect.Type
	Rules []Rule
}

func Alt[T any](rules ...Rule) Group {
	return Group{Type: reflect.TypeFor[T](), Rules: rules}
}

func Table(groups ...Group) Rules {
	rules := make(Rules, len(groups))
	for _, g := range groups {
		rules[g.Type] = g.Rules
	}
	return rules
}

type payload struct {
	raw    jsontext.Value
	fields map[string]jsontext.Value
	parsed bool
}

func (p *payload) object() (map[string]jsontext.Value, bool) {
	if !p.parsed {
		p.parsed = true
		if json.Unmarshal(p.raw, &p.fields) != nil {
			p.fields = nil
		}
	}
	return p.fields, p.fields != nil
}

func (r *Rule) matches(p *payload) bool {
	raw := p.raw
	if r.Null && raw.Kind() != 'n' {
		return false
	}
	if r.NonNull && (raw.Kind() == 'n' || len(raw) == 0) {
		return false
	}
	if len(r.Literal) > 0 && !zod.Equal(raw, r.Literal) {
		return false
	}
	if len(r.Required) == 0 && len(r.NotNull) == 0 && len(r.Tags) == 0 {
		return true
	}
	fields, ok := p.object()
	if !ok {
		return false
	}
	for _, name := range r.Required {
		if _, ok := fields[name]; !ok {
			return false
		}
	}
	for _, name := range r.NotNull {
		if v, ok := fields[name]; ok && v.Kind() == 'n' {
			return false
		}
	}
	for _, tag := range r.Tags {
		if got, ok := fields[tag.Name]; !ok || !zod.Equal(got, tag.Value) {
			return false
		}
	}
	return true
}

func anyMatch(rules []Rule, p *payload) bool {
	for i := range rules {
		if rules[i].matches(p) {
			return true
		}
	}
	return false
}

func As[T any](union string, rules Rules, raw jsontext.Value, opts ...json.Options) (T, error) {
	var out T
	if !anyMatch(rules[reflect.TypeFor[T]()], &payload{raw: raw}) {
		return out, fmt.Errorf("%s: payload is not a %v", union, reflect.TypeFor[T]())
	}
	if v, ok := any(&out).(*jsontext.Value); ok {
		*v = raw.Clone()
		return out, nil
	}
	if err := json.Unmarshal(raw, &out, opts...); err != nil {
		return out, fmt.Errorf("%s: decode %v: %w", union, reflect.TypeFor[T](), err)
	}
	return out, nil
}

func New[T any](union string, rules Rules, value T) (jsontext.Value, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	t := reflect.TypeFor[T]()
	p := payload{raw: raw}
	if anyMatch(rules[t], &p) {
		return raw, nil
	}
	for alt, checks := range rules {
		if alt.Kind() == reflect.Interface && t.Implements(alt) && anyMatch(checks, &p) {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("%s: %v is not a valid %T alternative", union, value, value)
}

type tagReader struct {
	buf bytes.Buffer
	dec jsontext.Decoder
}

var tagReaders = sync.Pool{New: func() any { return new(tagReader) }}

const maxPooledTag = 64 << 10

func ReadTag(raw jsontext.Value, tag string, opts ...jsontext.Options) (value string, present bool, err error) {
	r := tagReaders.Get().(*tagReader)
	defer func() {
		if r.buf.Cap() > maxPooledTag {
			return
		}
		r.buf.Reset()
		r.dec.Reset(&r.buf)
		tagReaders.Put(r)
	}()
	var dup, invalid bool
	for _, o := range opts {
		if v, ok := json.GetOption(o, jsontext.AllowDuplicateNames); ok {
			dup = v
		}
		if v, ok := json.GetOption(o, jsontext.AllowInvalidUTF8); ok {
			invalid = v
		}
	}
	r.buf.Write(raw)
	r.dec.Reset(&r.buf, jsontext.AllowDuplicateNames(dup), jsontext.AllowInvalidUTF8(invalid))
	if tok, err := r.dec.ReadToken(); err != nil {
		return "", false, err
	} else if tok.Kind() != '{' {
		return "", false, fmt.Errorf("expected object, got %s", tok.Kind())
	}
	for r.dec.PeekKind() != '}' {
		name, err := r.dec.ReadValue()
		if err != nil {
			return "", false, err
		}
		if !isName(name, tag) {
			if err := r.dec.SkipValue(); err != nil {
				return "", false, err
			}
			continue
		}
		member, err := r.dec.ReadValue()
		if err != nil {
			return "", false, err
		}
		switch member.Kind() {
		case 'n':
			value, present = "", false
		case '"':
			value, present = zod.Unquote(member), true
		default:
			return "", false, fmt.Errorf("member %q: expected string, got %s", tag, member.Kind())
		}
		if !dup {
			return value, present, nil
		}
	}
	return value, present, nil
}

func isName(quoted jsontext.Value, name string) bool {
	if bytes.IndexByte(quoted, '\\') < 0 {
		return string(quoted[1:len(quoted)-1]) == name
	}
	return zod.Unquote(quoted) == name
}

func SpliceTag(enc *jsontext.Encoder, tag, value string, payload any) error {
	raw, err := json.Marshal(payload, enc.Options())
	if err != nil {
		return err
	}
	if jsontext.Value(raw).Kind() != '{' {
		return fmt.Errorf("%s payload must be an object", tag)
	}
	out := append(make([]byte, 0, len(raw)+len(tag)+len(value)+6), '{')
	if out, err = jsontext.AppendQuote(out, tag); err != nil {
		return err
	}
	if out, err = jsontext.AppendQuote(append(out, ':'), value); err != nil {
		return err
	}
	if len(raw) > 2 {
		out = append(out, ',')
		out = append(out, raw[1:]...)
	} else {
		out = append(out, '}')
	}
	return enc.WriteValue(out)
}

func Unmarshalers(opts json.Options, us *json.Unmarshalers) json.Options {
	if have, ok := json.GetOption(opts, json.WithUnmarshalers); ok && have != nil && have != us {
		us = json.JoinUnmarshalers(have, us)
	}
	return json.WithUnmarshalers(us)
}

func UnspliceTag(dec *jsontext.Decoder, tag, value string, payload any, us *json.Unmarshalers) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if raw.Kind() != '{' {
		return fmt.Errorf("expected %s %q, got %s", tag, value, raw)
	}
	in := jsontext.NewDecoder(bytes.NewReader(raw), dec.Options())
	if _, err := in.ReadToken(); err != nil {
		return err
	}
	rest := make([]byte, 0, len(raw))
	rest = append(rest, '{')
	var got []byte
	for in.PeekKind() != '}' {
		tok, err := in.ReadToken()
		if err != nil {
			return err
		}
		name := tok.String()
		member, err := in.ReadValue()
		if err != nil {
			return err
		}
		if name == tag {
			got = append(got[:0], member...)
			continue
		}
		if len(rest) > 1 {
			rest = append(rest, ',')
		}
		if rest, err = jsontext.AppendQuote(rest, name); err != nil {
			return err
		}
		rest = append(append(rest, ':'), member...)
	}
	var s string
	if err := json.Unmarshal(got, &s); err != nil || s != value {
		return fmt.Errorf("expected %s %q, got %s", tag, value, got)
	}
	return json.Unmarshal(append(rest, '}'), payload, dec.Options(), Unmarshalers(dec.Options(), us))
}
