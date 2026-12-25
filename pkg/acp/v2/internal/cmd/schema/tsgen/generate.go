package tsgen

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/austiecodes/solax/pkg/acp/v2/internal/cmd/schema/tsdef"
)

type generator struct {
	defs         map[string]*tsdef.Type
	docs         map[string]string
	refs         map[string]int
	absorbed     map[string]*absorption
	pending      []tsdef.Definition
	names        map[string]bool
	aliases      map[string]bool
	unmarshalers []string
	openTags     map[string]openTags
	usesMeta     bool
	wires        map[string]bool
	forms        map[*tsdef.Type]formed
	pkg          string
	buffers      map[string]*bytes.Buffer
	order        []string
	out          *bytes.Buffer
}

const (
	fileMethods  = "methods.gen.go"
	fileEnums    = "enums.gen.go"
	fileTypes    = "types.gen.go"
	fileUnions   = "unions.gen.go"
	fileEnvelope = "envelope.gen.go"
	fileZod      = "zod.gen.go"
)

var envelopePrefixes = []string{"AgentRequest", "AgentResponse", "AgentNotification", "ClientRequest", "ClientResponse", "ClientNotification", "ProtocolLevelNotification", "RequestID"}

func Envelope(name string) bool {
	for _, prefix := range envelopePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return name == "Error"
}

func (g *generator) use(name string) {
	if buf, ok := g.buffers[name]; ok {
		g.out = buf
		return
	}
	buf := &bytes.Buffer{}
	g.buffers[name] = buf
	g.order = append(g.order, name)
	g.out = buf
}

func countRefs(t *tsdef.Type, refs map[string]int) {
	if t == nil {
		return
	}
	if t.Kind == tsdef.KindRef {
		refs[t.Name]++
	}
	for _, m := range t.Members {
		countRefs(m, refs)
	}
	for _, f := range t.Fields {
		countRefs(f.Type, refs)
	}
	countRefs(t.Element, refs)
}

type Files map[string][]byte

func newGenerator(schema *tsdef.Schema, pkg string) (*generator, error) {
	g := &generator{
		defs: map[string]*tsdef.Type{}, docs: map[string]string{}, refs: map[string]int{},
		absorbed: map[string]*absorption{},
		forms:    map[*tsdef.Type]formed{}, wires: map[string]bool{},
		names: map[string]bool{}, aliases: map[string]bool{}, openTags: map[string]openTags{},
		pkg: pkg, buffers: map[string]*bytes.Buffer{},
	}
	for _, d := range schema.Types {
		name := Name(d.Name)
		if g.names[name] {
			return nil, fmt.Errorf("duplicate Go type %s", name)
		}
		g.names[name] = true
		g.defs[d.Name] = d.Type
		g.docs[d.Name] = d.Comment
		countRefs(d.Type, g.refs)
		d.Name = name
		g.pending = append(g.pending, d)
	}
	if err := g.planVariants(); err != nil {
		return nil, err
	}
	return g, nil
}

func Generate(schema *tsdef.Schema, pkg string) (Files, error) {
	g, err := generate(schema, pkg)
	if err != nil {
		return nil, err
	}
	files := Files{}
	for _, name := range g.order {
		if err := g.flush(files, name); err != nil {
			return nil, err
		}
	}
	return files, nil
}

func generate(schema *tsdef.Schema, pkg string) (*generator, error) {
	if !token.IsIdentifier(pkg) || token.Lookup(pkg).IsKeyword() || pkg == "_" {
		return nil, fmt.Errorf("invalid package name %q", pkg)
	}
	g, err := newGenerator(schema, pkg)
	if err != nil {
		return nil, err
	}
	g.use(fileMethods)
	for _, c := range schema.Constants {
		if err := g.constant(c); err != nil {
			return nil, err
		}
	}
	for i := 0; i < len(g.pending); i++ {
		if err := g.definition(g.pending[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", g.pending[i].Name, err)
		}
	}
	if g.usesMeta {
		if err := g.reserve("Meta"); err != nil {
			return nil, err
		}
		g.use(fileTypes)
		g.write("\n// Meta is the _meta extension object reserved on protocol messages.\ntype Meta = meta.Meta\n")
	}
	if len(g.unmarshalers) > 0 {
		g.use(fileUnions)
		g.write("\n// Unmarshalers returns the unmarshalers that decode the union interfaces. The\n// generated types use them for their own fields. Pass them to decode a union\n// value, or a type of your own with a union field:\n//\n//\tjson.Unmarshal(data, &v, json.WithUnmarshalers(%s.Unmarshalers()))\nfunc Unmarshalers() *json.Unmarshalers { return unmarshalers }\n\nvar unmarshalers = json.JoinUnmarshalers(\n%s,\n)\n", g.pkg, strings.Join(g.unmarshalers, ",\n"))
	}
	g.emitTaggedWires()
	g.use(fileZod)
	if err := g.zod(schema); err != nil {
		return nil, err
	}
	return g, nil
}

var constantNames = map[string]string{"PROTOCOL_VERSION": "CurrentProtocolVersion"}

func constantName(c string) string {
	if override, ok := constantNames[c]; ok {
		return override
	}
	return Name(c)
}

func ConstantName(table, member string) string {
	return constantName(table) + Name(member)
}

func (g *generator) constant(c tsdef.Constant) error {
	name := constantName(c.Name)
	if len(c.Members) == 0 {
		if err := g.reserve(name); err != nil {
			return err
		}
		g.write("\n// %s is the SDK's %s constant.\nconst %s = %s\n", name, c.Name, name, c.Value)
		return nil
	}
	g.write("\n// The %s constants mirror the SDK's %s table.\nconst (\n", name, c.Name)
	for _, m := range c.Members {
		member := ConstantName(c.Name, m.Name)
		if err := g.reserve(member); err != nil {
			return err
		}
		g.write("%s = %s\n", member, m.Value)
	}
	g.write(")\n")
	return nil
}

func (g *generator) flush(files Files, name string) error {
	buf := g.buffers[name]
	if buf.Len() == 0 {
		return nil
	}
	body := g.polishComments(buf.Bytes())
	imports, err := usedImports(body)
	if err != nil {
		return fmt.Errorf("scan %s: %w", name, err)
	}
	var src bytes.Buffer
	fmt.Fprintf(&src, "// Code generated by acp-schema from the TypeScript SDK; DO NOT EDIT.\n\npackage %s\n\n", g.pkg)
	if len(imports) > 0 {
		src.WriteString("import (\n")
		for i, path := range imports {
			if i > 0 && strings.Contains(path, ".") != strings.Contains(imports[i-1], ".") {
				src.WriteString("\n")
			}
			fmt.Fprintf(&src, "%q\n", path)
		}
		src.WriteString(")\n\n")
	}
	src.Write(body)
	result, err := format.Source(src.Bytes())
	if err != nil {
		return fmt.Errorf("format %s: %w", name, err)
	}
	files[name] = result
	buf.Reset()
	return nil
}

func (g *generator) write(f string, a ...any) { fmt.Fprintf(g.out, f, a...) }

var importPaths = map[string]string{
	"json": "encoding/json/v2", "jsontext": "encoding/json/jsontext", "errors": "errors", "fmt": "fmt",
	"reflect": "reflect", "regexp": "regexp",
	"union": UnionRuntime, "zod": ZodRuntime, "meta": MetaRuntime, "optional": OptionalRuntime,
}

func usedImports(body []byte) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "", append([]byte("package p\n"), body...), parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				if path, ok := importPaths[id.Name]; ok {
					used[path] = true
				}
			}
		}
		return true
	})
	return slices.Sorted(maps.Keys(used)), nil
}

func comment(s string) string {
	if s == "" {
		return ""
	}
	return "// " + strings.ReplaceAll(s, "\n", "\n// ") + "\n"
}

var initialisms = map[string]bool{
	"acl": true, "amqp": true, "api": true, "ascii": true, "cpu": true, "css": true, "db": true,
	"dns": true, "eof": true, "gid": true, "guid": true, "html": true, "http": true, "https": true,
	"id": true, "ip": true, "json": true, "qps": true, "ram": true, "rpc": true, "rtp": true,
	"sip": true, "sla": true, "smtp": true, "sql": true, "ssh": true, "tcp": true, "tls": true,
	"ts": true, "ttl": true, "udp": true, "ui": true, "uid": true, "uri": true, "url": true,
	"utf": true, "uuid": true, "vm": true, "xml": true, "xmpp": true, "xsrf": true, "xss": true,
	"acp": true, "fs": true, "llm": true, "mcp": true, "mime": true, "sse": true,
}

var spellings = map[string]string{"openai": "OpenAI"}

func Name(s string) string {
	var words []string
	var word []rune
	rs := []rune(s)
	flush := func() {
		if len(word) > 0 {
			words = append(words, string(word))
			word = nil
		}
	}
	for i, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(word) > 0 && unicode.IsUpper(r) && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]) || (i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1]))) {
			flush()
		}
		word = append(word, r)
	}
	flush()
	for i, w := range words {
		lower := strings.ToLower(w)
		letters := strings.TrimRightFunc(lower, unicode.IsDigit)
		if initialisms[letters] {
			words[i] = strings.ToUpper(lower)
			continue
		}
		if spelled, ok := spellings[lower]; ok {
			words[i] = spelled
			continue
		}
		runes := []rune(lower)
		runes[0] = unicode.ToUpper(runes[0])
		words[i] = string(runes)
	}
	result := strings.Join(words, "")
	if result == "" {
		return "Empty"
	}
	if unicode.IsDigit([]rune(result)[0]) {
		result = "Value" + result
	}
	return result
}
