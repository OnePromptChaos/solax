// Emission of object types as Go structs.

package tsgen

import (
	"fmt"
	"strings"

	"github.com/austiecodes/solax/pkg/acp/v2/internal/cmd/schema/tsdef"
)

// structType emits a struct declaration, omitting the JSON member named skip
// (used for union discriminators that are implied by the Go type). A struct
// with a union field decodes it itself, so that a plain json.Unmarshal
// works; a variant with a skipped tag does so in its own decoder.
func (g *generator) structType(name string, t *tsdef.Type, skip string) error {
	if len(t.Fields) == 0 {
		expr, err := g.expr(t, name+"Value")
		if err != nil {
			return err
		}
		g.alias(name, expr)
		return nil
	}
	g.write("type %s struct {\n", name)
	names := map[string]bool{}
	unions := false
	for _, f := range t.Fields {
		if f.Name == skip {
			continue
		}
		field := Name(f.Name)
		if field == "AdditionalProperties" && t.Element != nil {
			return fmt.Errorf("reserved field %s", field)
		}
		if names[field] {
			return fmt.Errorf("field collision %s", field)
		}
		names[field] = true
		typ := f.Type
		kind := g.unionKind(typ)
		unions = unions || kind.needsDecoder()
		if f.Tristate {
			typ, _ = typ.NonNull()
		}
		expr, err := g.expr(typ, name+field)
		if err != nil {
			return err
		}
		tag := f.Name
		text := fieldDoc(f.Comment)
		// The extensibility spec reserves _meta on every message; one shared
		// type gives it Set/Get helpers in every version.
		meta := func() {
			if f.Name == "_meta" && expr == "map[string]jsontext.Value" {
				expr, g.usesMeta = "Meta", true
				text = metaDoc(f.Comment)
			}
		}
		if f.Tristate {
			meta()
			// Absent and null mean different things here, which no Go
			// zero value can carry for both.
			g.write("%s%s optional.Value[%s] `json:%q`\n", comment(text), field, expr, tag+",omitzero")
			continue
		}
		if f.Optional {
			// omitzero already distinguishes nil collections from empty ones, so
			// optional slices and maps do not need a pointer. Optional null and
			// absence share the nil representation.
			if collection(strings.TrimPrefix(expr, "*")) || kind != noUnion {
				expr = strings.TrimPrefix(expr, "*")
			} else if !strings.HasPrefix(expr, "*") && expr != "jsontext.Value" {
				expr = "*" + expr
			}
			tag += ",omitzero"
		}
		if !f.Optional && f.Type.Kind == tsdef.KindLiteral {
			text = strings.TrimSpace(text + "\n\nAlways " + f.Type.Literal + ": MarshalJSONTo writes it whatever the field holds.")
		}
		meta()
		g.write("%s%s %s `json:%q`\n", comment(text), field, expr, tag)
	}
	if t.Element != nil {
		element, err := g.expr(t.Element, name+"AdditionalProperty")
		if err != nil {
			return err
		}
		unions = unions || g.unionKind(t.Element).needsDecoder()
		g.write("AdditionalProperties map[string]%s `json:\",embed\"`\n", element)
	}
	g.write("}\n")
	var fixed []string
	for _, f := range requiredLiterals(t) {
		if f.Name != skip {
			fixed = append(fixed, fmt.Sprintf("v.%s = %s; ", Name(f.Name), f.Type.Literal))
		}
	}
	if len(fixed) > 0 {
		// The literal members are part of the wire shape, so a zero value still
		// encodes as this type and raw-union constructors need no splicing.
		set := strings.Join(fixed, "")
		g.write("// MarshalJSONTo encodes v with its literal members fixed.\n")
		g.write("func (v %s) MarshalJSONTo(enc *jsontext.Encoder) error { %stype plain %s; return json.MarshalEncode(enc, plain(v)) }\n", name, set, name)
	}
	if unions && skip == "" {
		g.write("// UnmarshalJSONFrom implements [json.UnmarshalerFrom] with the union fields of v.\n")
		g.write("func (v *%s) UnmarshalJSONFrom(dec *jsontext.Decoder) error { type plain %s; return json.UnmarshalDecode(dec, (*plain)(v), union.Unmarshalers(dec.Options(), unmarshalers)) }\n", name, name)
	}
	return nil
}
