package tsgen

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/pkg/acp/v2/internal/cmd/schema/tsdef"
)

func literals(t *tsdef.Type) (string, bool) {
	if t.Kind == tsdef.KindLiteral {
		if strings.HasPrefix(t.Literal, "\"") || strings.HasPrefix(t.Literal, "'") {
			return "string", true
		}
		if t.Literal == "true" || t.Literal == "false" {
			return "bool", true
		}
		return "float64", true
	}
	if t.Kind != tsdef.KindUnion || len(t.Members) == 0 {
		return "", false
	}
	kind := ""
	for _, m := range t.Members {
		k, ok := literals(m)
		if !ok || (kind != "" && k != kind) {
			return "", false
		}
		kind = k
	}
	return kind, true
}

var primitiveKinds = map[tsdef.Kind]string{tsdef.KindString: "string", tsdef.KindNumber: "float64", tsdef.KindBoolean: "bool"}

func openEnum(t *tsdef.Type) (base *tsdef.Type, members []*tsdef.Type, ok bool) {
	if t.Kind != tsdef.KindUnion {
		return nil, nil, false
	}
	kind := ""
	for _, m := range t.Members {
		switch m.Kind {
		case tsdef.KindLiteral:
			k, _ := literals(m)
			if kind != "" && k != kind {
				return nil, nil, false
			}
			kind = k
			members = append(members, m)
		case tsdef.KindString, tsdef.KindNumber, tsdef.KindBoolean:
			if base != nil {
				return nil, nil, false
			}
			base = m
		default:
			return nil, nil, false
		}
	}
	if base == nil || len(members) == 0 {
		return nil, nil, false
	}
	if primitiveKinds[base.Kind] != kind {
		return nil, nil, false
	}
	return base, members, true
}

var literalNames = map[string]map[string]string{
	"ErrorCode": {
		"-32700": "ParseError",
		"-32600": "InvalidRequest",
		"-32601": "MethodNotFound",
		"-32602": "InvalidParams",
		"-32603": "InternalError",
		"-32800": "RequestCancelled",
		"-32000": "AuthenticationRequired",
		"-32002": "ResourceNotFound",
	},
}

func (g *generator) expr(t *tsdef.Type, hint string) (string, error) {
	out, _, err := g.render(t, hint, nil)
	return out, err
}

func (g *generator) canonical(m *tsdef.Type, expr string) string {
	if out, ok, err := g.render(m, "", map[string]bool{}); ok && err == nil {
		return out
	}
	return expr
}

func (g *generator) render(t *tsdef.Type, hint string, seen map[string]bool) (string, bool, error) {
	static := seen != nil
	t, isNull := t.NonNull()
	var out string
	switch t.Kind {
	case tsdef.KindRef:
		d, ok := g.defs[t.Name]
		if !ok {
			return "", false, fmt.Errorf("unresolved type %s", t.Name)
		}
		out = Name(t.Name)
		if !static {
			break
		}
		if f, target, err := g.form(d); err == nil && f == formAlias {
			if seen[t.Name] {
				return "", false, nil
			}
			seen[t.Name] = true
			if out, ok, err = g.render(target, "", seen); !ok || err != nil {
				return "", false, err
			}
		}
	case tsdef.KindString:
		out = "string"
	case tsdef.KindNumber:
		out = "float64"
		if t.Number != "" {
			out = t.Number
		}
	case tsdef.KindBoolean:
		out = "bool"
	case tsdef.KindUnknown, tsdef.KindAny, tsdef.KindNull, tsdef.KindNever:
		out = "jsontext.Value"
	case tsdef.KindLiteral:
		out, _ = literals(t)
	case tsdef.KindArray:
		e, ok, err := g.render(t.Element, hint+"Item", seen)
		if !ok || err != nil {
			return "", false, err
		}
		out = "[]" + e
	case tsdef.KindObject:
		if len(t.Fields) > 0 {
			if static {
				return "", false, nil
			}
			out = g.add(hint, t)
			break
		}
		out = "map[string]jsontext.Value"
		if t.Element != nil {
			e, ok, err := g.render(t.Element, hint+"Value", seen)
			if !ok || err != nil {
				return "", false, err
			}
			out = "map[string]" + e
		}
	case tsdef.KindUnion, tsdef.KindIntersection:
		if static {
			return "", false, nil
		}
		out = g.add(hint, t)
	default:
		return "", false, fmt.Errorf("unsupported IR type %s", t.Kind)
	}
	if isNull && out != "jsontext.Value" && g.unionKind(t) != taggedUnion {
		out = "*" + out
	}
	return out, true, nil
}

type unionKind uint8

const (
	noUnion unionKind = iota
	rawUnion
	taggedUnion
	unionCollection
)

func (k unionKind) needsDecoder() bool {
	return k == taggedUnion || k == unionCollection
}

func (g *generator) unionKind(t *tsdef.Type) unionKind {
	seen := map[string]bool{}
	inCollection := false
	for t != nil {
		t, _ = t.NonNull()
		switch t.Kind {
		case tsdef.KindRef:
			if seen[t.Name] {
				return noUnion
			}
			seen[t.Name] = true
			t = g.defs[t.Name]
		case tsdef.KindArray, tsdef.KindObject:
			if len(t.Fields) != 0 {
				return noUnion
			}
			inCollection = true
			t = t.Element
		case tsdef.KindUnion, tsdef.KindIntersection:
			f, expanded, err := g.form(t)
			if err != nil || f != formUnion {
				return noUnion
			}
			_, _, tagged, err := g.tagged(expanded)
			switch {
			case err != nil:
				return noUnion
			case tagged && inCollection:
				return unionCollection
			case tagged:
				return taggedUnion
			case inCollection:
				return noUnion
			default:
				return rawUnion
			}
		default:
			return noUnion
		}
	}
	return noUnion
}

func requiredLiterals(t *tsdef.Type) []tsdef.Field {
	var out []tsdef.Field
	for _, f := range t.Fields {
		if !f.Optional && f.Type.Kind == tsdef.KindLiteral {
			out = append(out, f)
		}
	}
	return out
}

func literalLabel(t *tsdef.Type) string {
	var label strings.Builder
	for _, f := range requiredLiterals(t) {
		label.WriteString(Name(strings.Trim(f.Type.Literal, "\"")))
	}
	return label.String()
}

func collection(expr string) bool {
	return strings.HasPrefix(expr, "[]") || strings.HasPrefix(expr, "map[")
}

func (g *generator) acceptsNull(t *tsdef.Type, seen map[string]bool) bool {
	switch t.Kind {
	case tsdef.KindNull, tsdef.KindUnknown, tsdef.KindAny:
		return true
	case tsdef.KindRef:
		if seen[t.Name] {
			return false
		}
		seen[t.Name] = true
		defer delete(seen, t.Name)
		target := g.defs[t.Name]
		return target != nil && g.acceptsNull(target, seen)
	case tsdef.KindUnion:
		for _, m := range t.Members {
			if g.acceptsNull(m, seen) {
				return true
			}
		}
	case tsdef.KindIntersection:
		for _, m := range t.Members {
			if !g.acceptsNull(m, seen) {
				return false
			}
		}
		return true
	}
	return false
}
