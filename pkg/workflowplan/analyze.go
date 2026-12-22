package workflowplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/austiecodes/solax/pkg/protocol"
)

// Analyze inspects a workflow's metadata and TypeScript source to produce a
// structured pre-trigger blueprint. It never fails: unfamiliar or minimal
// scripts gracefully fall back to declared meta.phases.
func Analyze(meta protocol.WorkflowMeta, source string) Plan {
	p := Plan{
		Name:        meta.Name,
		Description: meta.Description,
		WhenToUse:   meta.WhenToUse,
	}
	toks := tokenize(source)
	a := &analyzer{
		toks:        toks,
		schemas:     map[string][]string{},
		consts:      map[string]constBinding{},
		typeFields:  map[string][]ArgField{},
		varSteps:    map[string]string{},
		objProjects: map[string]string{},
		objTargets:  map[string]int{},
		argsByName:  map[string]int{},
		loopsByName: map[string]int{},
		wfName:      "wf",
		argsName:    "args",
	}
	a.scanTopLevel()

	bodyStart, bodyEnd := a.findRunFunction()
	if bodyStart >= 0 && bodyEnd > bodyStart {
		a.scanArgsInRange(bodyStart, bodyEnd)
		a.walkBlock(bodyStart, bodyEnd, walkCtx{})
	} else {
		a.scanArgsInRange(0, len(toks)-1)
		a.walkBlock(0, len(toks)-1, walkCtx{})
	}

	p.Steps = a.steps
	p.Loops = a.loops
	p.Args = a.args
	p.Edges = buildEdges(p.Steps, p.Loops)
	p.Phases = buildPhases(&p.Steps, meta.Phases)
	if len(p.Steps) == 0 && len(p.Phases) > 0 {
		// No static calls found; synthesize phase placeholders so the blueprint renders.
		for i := range p.Phases {
			id := fmt.Sprintf("phase_step_%d", i+1)
			p.Steps = append(p.Steps, Step{
				ID:     id,
				Kind:   KindPhase,
				Label:  p.Phases[i].Title,
				Phase:  p.Phases[i].Title,
				Prompt: p.Phases[i].Detail,
			})
			p.Phases[i].StepIDs = []string{id}
			p.Phases[i].Planned = true
		}
		p.Edges = buildEdges(p.Steps, p.Loops)
	}
	p.Crew = buildCrew(p.Steps)
	p.Stats = buildStats(p)
	return p
}

type constBinding struct {
	num     int64
	hasNum  bool
	expr    string
	strVal  string
	hasStr  bool
	project string
}

type walkCtx struct {
	phase        string
	loopID       string
	cond         string
	parallelID   string
	parallelKind string
	fanOut       bool
	fanOutOver   string
	stageIndex   int
}

type analyzer struct {
	toks []token

	wfName   string
	argsName string

	schemas     map[string][]string
	consts      map[string]constBinding
	typeFields  map[string][]ArgField
	varSteps    map[string]string
	objProjects map[string]string
	objTargets  map[string]int

	args       []ArgField
	argsByName map[string]int

	steps       []Step
	loops       []LoopGroup
	loopsByName map[string]int
	nextPar     int
}

func (a *analyzer) tok(i int) token {
	if i < 0 || i >= len(a.toks) {
		return token{kind: tokEOF}
	}
	return a.toks[i]
}

// matchClose finds the matching closing delimiter for toks[open] ('(', '{', '[').
func (a *analyzer) matchClose(open int) int {
	if open < 0 || open >= len(a.toks) {
		return open
	}
	op := a.toks[open].val
	var cl string
	switch op {
	case "(":
		cl = ")"
	case "{":
		cl = "}"
	case "[":
		cl = "]"
	default:
		return open
	}
	depth := 0
	for i := open; i < len(a.toks); i++ {
		if a.toks[i].kind == tokPunct {
			if a.toks[i].val == op {
				depth++
			} else if a.toks[i].val == cl {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return len(a.toks) - 1
}

// splitArgs splits tokens in (start, end) at top-level commas.
func (a *analyzer) splitArgs(start, end int) [][2]int {
	var parts [][2]int
	cur := start
	depth := 0
	for i := start; i < end; i++ {
		t := a.toks[i]
		if t.kind == tokPunct {
			switch t.val {
			case "(", "{", "[":
				depth++
			case ")", "}", "]":
				depth--
			case ",":
				if depth == 0 {
					parts = append(parts, [2]int{cur, i})
					cur = i + 1
				}
			}
		}
	}
	if cur < end {
		parts = append(parts, [2]int{cur, end})
	}
	return parts
}

func (a *analyzer) scanTopLevel() {
	depth := 0
	for i := 0; i < len(a.toks); i++ {
		t := a.toks[i]
		if t.kind == tokPunct {
			switch t.val {
			case "{":
				depth++
			case "}":
				if depth > 0 {
					depth--
				}
			}
			continue
		}
		if depth != 0 || t.kind != tokIdent {
			continue
		}
		switch t.val {
		case "interface":
			// interface Foo { ... }
			name := a.tok(i + 1)
			if name.kind == tokIdent {
				j := i + 2
				for j < len(a.toks) && !(a.toks[j].kind == tokPunct && a.toks[j].val == "{") {
					j++
				}
				if j < len(a.toks) {
					closeIdx := a.matchClose(j)
					a.typeFields[name.val] = a.parseTypeObject(j+1, closeIdx)
					i = closeIdx
				}
			}
		case "type":
			// type Foo = { ... }
			name := a.tok(i + 1)
			if name.kind == tokIdent && a.tok(i+2).val == "=" && a.tok(i+3).val == "{" {
				closeIdx := a.matchClose(i + 3)
				a.typeFields[name.val] = a.parseTypeObject(i+4, closeIdx)
				i = closeIdx
			}
		case "const", "let", "var":
			end := a.captureVarDecl(i)
			if end > i {
				i = end
			}
		}
	}
}

func (a *analyzer) captureVarDecl(declIdx int) int {
	nameTok := a.tok(declIdx + 1)
	if nameTok.kind != tokIdent {
		return declIdx
	}
	// Skip optional type annotation `: Type` before `=`.
	eq := declIdx + 2
	if a.tok(eq).val == ":" {
		eq++
		for eq < len(a.toks) && a.tok(eq).val != "=" && a.tok(eq).val != ";" {
			if a.tok(eq).val == "{" || a.tok(eq).val == "(" || a.tok(eq).val == "[" {
				eq = a.matchClose(eq)
			}
			eq++
		}
	}
	if a.tok(eq).val != "=" {
		return declIdx
	}
	valStart := eq + 1
	// Object literal: check for JSON schema or `{ project: ... }` helper.
	if a.tok(valStart).val == "{" {
		closeIdx := a.matchClose(valStart)
		a.objTargets[nameTok.val] = valStart
		if fields := a.extractSchemaFields(valStart+1, closeIdx); len(fields) > 0 {
			a.schemas[nameTok.val] = fields
		}
		if proj := a.extractObjFieldExpr(valStart+1, closeIdx, "project"); proj != "" {
			a.objProjects[nameTok.val] = proj
		}
		return closeIdx
	}
	// Find statement end for simple scalar/default binding.
	valEnd := valStart
	depth := 0
	for valEnd < len(a.toks) {
		t := a.toks[valEnd]
		if t.kind == tokEOF {
			break
		}
		if t.kind == tokPunct {
			switch t.val {
			case "(", "{", "[":
				depth++
			case ")", "}", "]":
				if depth == 0 {
					goto done
				}
				depth--
			case ";":
				if depth == 0 {
					goto done
				}
			}
		}
		if depth == 0 && valEnd > valStart && t.line > a.toks[valEnd-1].line {
			// Statement ended by newline unless previous token continues an expression.
			if !continuesExpr(a.toks[valEnd-1]) && !continuesLeading(t) {
				break
			}
		}
		valEnd++
	}
done:
	if b, ok := a.evalConst(valStart, valEnd); ok {
		a.consts[nameTok.val] = b
	}
	return valEnd - 1
}

func continuesExpr(t token) bool {
	if t.kind != tokPunct {
		return false
	}
	switch t.val {
	case "+", "-", "*", "/", "=", "??", "||", "&&", ",", ".", "?.", ":", "?":
		return true
	}
	return false
}

func continuesLeading(t token) bool {
	if t.kind != tokPunct {
		return false
	}
	switch t.val {
	case ".", "?.", "??", "||", "&&", "+", "-", "*", "/":
		return true
	}
	return false
}

func (a *analyzer) evalConst(start, end int) (constBinding, bool) {
	if start >= end {
		return constBinding{}, false
	}
	if n, ok := a.evalNumberExpr(start, end); ok {
		return constBinding{num: n, hasNum: true, expr: a.renderExpr(start, end)}, true
	}
	if end == start+1 && a.toks[start].kind == tokString {
		return constBinding{strVal: a.toks[start].val, hasStr: true, expr: a.toks[start].val}, true
	}
	// Check `expr ?? literal` or `expr || literal` (e.g. `args.maxRounds ?? 5`).
	for i := start; i < end; i++ {
		if a.toks[i].kind == tokPunct && (a.toks[i].val == "??" || a.toks[i].val == "||") {
			if n, ok := a.evalNumberExpr(i+1, end); ok {
				return constBinding{num: n, hasNum: true, expr: a.renderExpr(start, end)}, true
			}
			if i+2 == end && a.toks[i+1].kind == tokString {
				return constBinding{strVal: a.toks[i+1].val, hasStr: true, expr: a.renderExpr(start, end)}, true
			}
		}
	}
	return constBinding{}, false
}

func (a *analyzer) evalNumberExpr(start, end int) (int64, bool) {
	if start >= end {
		return 0, false
	}
	// Strip outer parentheses.
	if a.toks[start].val == "(" && a.matchClose(start) == end-1 {
		return a.evalNumberExpr(start+1, end-1)
	}
	if end == start+1 {
		if n, ok := parseInt64(a.toks[start]); ok {
			return n, true
		}
		if a.toks[start].kind == tokIdent {
			if c, ok := a.consts[a.toks[start].val]; ok && c.hasNum {
				return c.num, true
			}
		}
		return 0, false
	}
	// Support simple arithmetic like `5 * 60 * 1000` or `30 * 1000`.
	depth := 0
	for i := end - 1; i >= start; i-- {
		t := a.toks[i]
		if t.kind == tokPunct {
			switch t.val {
			case ")":
				depth++
			case "(":
				depth--
			case "+", "-":
				if depth == 0 && i > start {
					l, ok1 := a.evalNumberExpr(start, i)
					r, ok2 := a.evalNumberExpr(i+1, end)
					if ok1 && ok2 {
						if t.val == "+" {
							return l + r, true
						}
						return l - r, true
					}
				}
			}
		}
	}
	depth = 0
	for i := end - 1; i >= start; i-- {
		t := a.toks[i]
		if t.kind == tokPunct {
			switch t.val {
			case ")":
				depth++
			case "(":
				depth--
			case "*", "/":
				if depth == 0 && i > start {
					l, ok1 := a.evalNumberExpr(start, i)
					r, ok2 := a.evalNumberExpr(i+1, end)
					if ok1 && ok2 {
						if t.val == "*" {
							return l * r, true
						}
						if r != 0 {
							return l / r, true
						}
					}
				}
			}
		}
	}
	return 0, false
}

func (a *analyzer) findRunFunction() (int, int) {
	for i := 0; i < len(a.toks); i++ {
		t := a.toks[i]
		if t.kind != tokIdent {
			continue
		}
		// `function run(wf, args) { ... }`
		if t.val == "function" && a.tok(i+1).kind == tokIdent && a.tok(i+1).val == "run" && a.tok(i+2).val == "(" {
			closeParen := a.matchClose(i + 2)
			a.parseRunParams(i+3, closeParen)
			j := closeParen + 1
			for j < len(a.toks) && a.tok(j).val != "{" {
				if a.tok(j).val == "(" || a.tok(j).val == "[" {
					j = a.matchClose(j)
				}
				j++
			}
			if j < len(a.toks) && a.tok(j).val == "{" {
				return j + 1, a.matchClose(j)
			}
		}
		// `const run = async (wf, args) => { ... }`
		if t.val == "run" && a.tok(i+1).val == "=" {
			j := i + 2
			if a.tok(j).val == "async" {
				j++
			}
			if a.tok(j).val == "(" {
				closeParen := a.matchClose(j)
				a.parseRunParams(j+1, closeParen)
				k := closeParen + 1
				for k < len(a.toks) && a.tok(k).val != "{" {
					k++
				}
				if k < len(a.toks) && a.tok(k).val == "{" {
					return k + 1, a.matchClose(k)
				}
			}
		}
	}
	return -1, -1
}

func (a *analyzer) parseRunParams(start, end int) {
	params := a.splitArgs(start, end)
	if len(params) >= 1 {
		p0 := params[0]
		if a.tok(p0[0]).kind == tokIdent {
			a.wfName = a.tok(p0[0]).val
		}
	}
	if len(params) < 2 {
		return
	}
	p1 := params[1]
	// Destructured args: `{ goal, maxRounds = 5 }: { ... }`
	if a.tok(p1[0]).val == "{" {
		closeObj := a.matchClose(p1[0])
		a.parseDestructuredArgs(p1[0]+1, closeObj)
		if a.tok(closeObj+1).val == ":" {
			a.parseArgsTypeAnnotation(closeObj+2, p1[1])
		}
		return
	}
	if a.tok(p1[0]).kind == tokIdent {
		a.argsName = a.tok(p1[0]).val
		j := p1[0] + 1
		if j < p1[1] && a.tok(j).val == "?" {
			j++
		}
		if j < p1[1] && a.tok(j).val == ":" {
			a.parseArgsTypeAnnotation(j+1, p1[1])
		}
	}
}

func (a *analyzer) parseArgsTypeAnnotation(start, end int) {
	if start >= end {
		return
	}
	if a.tok(start).val == "{" {
		closeIdx := a.matchClose(start)
		for _, f := range a.parseTypeObject(start+1, closeIdx) {
			a.addArg(f)
		}
		return
	}
	if a.tok(start).kind == tokIdent {
		if fields, ok := a.typeFields[a.tok(start).val]; ok {
			for _, f := range fields {
				a.addArg(f)
			}
		}
	}
}

func (a *analyzer) parseTypeObject(start, end int) []ArgField {
	var out []ArgField
	i := start
	for i < end {
		t := a.toks[i]
		if t.kind == tokPunct && (t.val == ";" || t.val == ",") {
			i++
			continue
		}
		if t.kind != tokIdent && t.kind != tokString {
			i++
			continue
		}
		name := t.val
		i++
		optional := false
		if i < end && a.toks[i].val == "?" {
			optional = true
			i++
		}
		if i >= end || a.toks[i].val != ":" {
			continue
		}
		i++
		tStart := i
		depth := 0
		for i < end {
			tt := a.toks[i]
			if tt.kind == tokPunct {
				switch tt.val {
				case "(", "{", "[", "<":
					depth++
				case ")", "}", "]", ">":
					if depth > 0 {
						depth--
					}
				case ";", ",":
					if depth == 0 {
						goto typeDone
					}
				}
			}
			i++
		}
	typeDone:
		typ := classifyTSType(a.toks[tStart:i])
		out = append(out, ArgField{Name: name, Type: typ, Optional: optional})
	}
	return out
}

func classifyTSType(toks []token) string {
	var parts []string
	for _, t := range toks {
		parts = append(parts, t.val)
	}
	s := strings.Join(parts, "")
	s = strings.TrimSuffix(s, "|undefined")
	s = strings.TrimSuffix(s, "|null")
	switch {
	case s == "string":
		return "string"
	case s == "number":
		return "number"
	case s == "boolean":
		return "boolean"
	case s == "string[]" || s == "Array<string>":
		return "string[]"
	case strings.Contains(s, "[]") || strings.HasPrefix(s, "Array<") || strings.HasPrefix(s, "{") || strings.HasPrefix(s, "Record<"):
		return "json"
	default:
		return "string"
	}
}

func (a *analyzer) parseDestructuredArgs(start, end int) {
	for _, part := range a.splitArgs(start, end) {
		if part[0] >= part[1] {
			continue
		}
		t := a.tok(part[0])
		if t.kind != tokIdent {
			continue
		}
		f := ArgField{Name: t.val, Type: "string"}
		for j := part[0] + 1; j < part[1]; j++ {
			if a.tok(j).val == "=" {
				f.Optional = true
				a.inferDefault(&f, j+1, part[1])
				break
			}
		}
		a.addArg(f)
	}
}

func (a *analyzer) scanArgsInRange(start, end int) {
	if a.argsName == "" {
		return
	}
	scanToks := func(ts []token) {
		for i := 0; i < len(ts); i++ {
			t := ts[i]
			if t.kind == tokIdent && t.val == a.argsName && i+2 < len(ts) &&
				(ts[i+1].val == "." || ts[i+1].val == "?.") && ts[i+2].kind == tokIdent {
				prop := ts[i+2].val
				f := ArgField{Name: prop, Type: "string"}
				// Detect `args.pkgs.map(...)` or `args.pkgs.length`
				if i+4 < len(ts) && (ts[i+3].val == "." || ts[i+3].val == "?.") && ts[i+4].kind == tokIdent {
					switch ts[i+4].val {
					case "map", "filter", "forEach", "flatMap", "join":
						f.Type = "string[]"
					}
				}
				// Detect `args.x ?? default` or `args.x || default`
				if i+4 < len(ts) && (ts[i+3].val == "??" || ts[i+3].val == "||") {
					f.Optional = true
					inferDefaultFromSlice(&f, ts[i+4:])
				}
				a.addArg(f)
			}
			// Destructuring `const { a, b = 1 } = args`
			if t.kind == tokIdent && (t.val == "const" || t.val == "let" || t.val == "var") &&
				i+1 < len(ts) && ts[i+1].val == "{" {
				depth := 0
				closeIdx := i + 1
				for closeIdx < len(ts) {
					if ts[closeIdx].val == "{" {
						depth++
					} else if ts[closeIdx].val == "}" {
						depth--
						if depth == 0 {
							break
						}
					}
					closeIdx++
				}
				if closeIdx+2 < len(ts) && ts[closeIdx+1].val == "=" && ts[closeIdx+2].kind == tokIdent && ts[closeIdx+2].val == a.argsName {
					sub := &analyzer{toks: ts}
					for _, part := range sub.splitArgs(i+2, closeIdx) {
						if part[0] < part[1] && ts[part[0]].kind == tokIdent {
							f := ArgField{Name: ts[part[0]].val, Type: "string"}
							for j := part[0] + 1; j < part[1]; j++ {
								if ts[j].val == "=" {
									f.Optional = true
									inferDefaultFromSlice(&f, ts[j+1:part[1]])
									break
								}
							}
							a.addArg(f)
						}
					}
				}
			}
		}
	}

	scanToks(a.toks[start:end])
	// Also inspect expressions embedded in template literals (`${args.goal}`).
	for i := start; i < end; i++ {
		if a.toks[i].kind == tokTemplate {
			for _, expr := range extractTemplateExprs(a.toks[i].val) {
				scanToks(tokenize(expr))
			}
		}
	}
}

func (a *analyzer) inferDefault(f *ArgField, start, end int) {
	if start >= end {
		return
	}
	inferDefaultFromSlice(f, a.toks[start:end])
}

func inferDefaultFromSlice(f *ArgField, ts []token) {
	if len(ts) == 0 {
		return
	}
	t := ts[0]
	switch {
	case t.kind == tokNumber:
		f.Default = t.val
		if f.Type == "" || f.Type == "string" {
			f.Type = "number"
		}
	case t.kind == tokString:
		f.Default = t.val
	case t.kind == tokIdent && (t.val == "true" || t.val == "false"):
		f.Default = t.val
		if f.Type == "" || f.Type == "string" {
			f.Type = "boolean"
		}
	case t.kind == tokPunct && t.val == "[":
		if f.Type == "" || f.Type == "string" {
			f.Type = "string[]"
		}
	}
}

func (a *analyzer) addArg(f ArgField) {
	if f.Name == "" {
		return
	}
	if idx, ok := a.argsByName[f.Name]; ok {
		cur := &a.args[idx]
		// Preserve more specific type from TS annotations over inferred string.
		if cur.Type == "string" && f.Type != "" && f.Type != "string" {
			cur.Type = f.Type
		}
		if f.Optional {
			cur.Optional = true
		}
		if cur.Default == "" && f.Default != "" {
			cur.Default = f.Default
		}
		return
	}
	if f.Type == "" {
		f.Type = "string"
	}
	a.argsByName[f.Name] = len(a.args)
	a.args = append(a.args, f)
}

func (a *analyzer) walkBlock(start, end int, ctx walkCtx) walkCtx {
	i := start
	for i < end {
		t := a.toks[i]
		if t.kind == tokEOF {
			break
		}

		// Local const/let/var binding (capture scalar/object bindings and step assignment).
		if t.kind == tokIdent && (t.val == "const" || t.val == "let" || t.val == "var") {
			nameTok := a.tok(i + 1)
			if nameTok.kind == tokIdent {
				// Look for `= ...`
				eq := i + 2
				if a.tok(eq).val == ":" {
					eq++
					for eq < end && a.tok(eq).val != "=" && a.tok(eq).val != ";" {
						if a.tok(eq).val == "{" || a.tok(eq).val == "(" || a.tok(eq).val == "[" {
							eq = a.matchClose(eq)
						}
						eq++
					}
				}
				if eq < end && a.tok(eq).val == "=" {
					// Record simple const / project helper first.
					if a.tok(eq+1).val == "{" {
						closeObj := a.matchClose(eq + 1)
						a.objTargets[nameTok.val] = eq + 1
						if fields := a.extractSchemaFields(eq+2, closeObj); len(fields) > 0 {
							a.schemas[nameTok.val] = fields
						}
						if proj := a.extractObjFieldExpr(eq+2, closeObj, "project"); proj != "" {
							a.objProjects[nameTok.val] = proj
						}
						i = closeObj + 1
						continue
					}
					stmtEnd := a.findStmtEnd(eq+1, end)
					exprEnd := stmtEnd
					if exprEnd > eq+1 && a.tok(exprEnd-1).val == ";" {
						exprEnd--
					}
					if b, ok := a.evalConst(eq+1, exprEnd); ok {
						a.consts[nameTok.val] = b
					}
					a.walkExpr(eq+1, exprEnd, &ctx, nameTok.val)
					i = stmtEnd
					continue
				}
			}
		}

		// Reassignment `code = await wf.reply(...)`
		if t.kind == tokIdent && a.tok(i+1).val == "=" && a.tok(i+2).val != "=" {
			stmtEnd := a.findStmtEnd(i+2, end)
			a.walkExpr(i+2, stmtEnd, &ctx, t.val)
			i = stmtEnd
			continue
		}

		// Control flow: `if (cond) { ... } else { ... }`
		if t.kind == tokIdent && t.val == "if" && a.tok(i+1).val == "(" {
			closeCond := a.matchClose(i + 1)
			condText := cleanCond(a.renderExpr(i+2, closeCond))
			thenCtx := ctx
			thenCtx.cond = combineCond(ctx.cond, condText)
			next := a.walkBodyOrStmt(closeCond+1, end, thenCtx)
			// Optional `else`
			if next < end && a.tok(next).kind == tokIdent && a.tok(next).val == "else" {
				elseCtx := ctx
				elseCtx.cond = combineCond(ctx.cond, "else")
				next = a.walkBodyOrStmt(next+1, end, elseCtx)
			}
			i = next
			continue
		}

		// Control flow: `for (...) { ... }` or `while (...) { ... }`
		if t.kind == tokIdent && (t.val == "for" || t.val == "while") && a.tok(i+1).val == "(" {
			closeHead := a.matchClose(i + 1)
			loopCond, loopBound, loopBoundExpr := a.parseLoopHeader(t.val, i+2, closeHead)
			beforeSteps := len(a.steps)
			beforeLoops := len(a.loops)
			bodyStart := closeHead + 1
			next := a.walkBodyOrStmt(bodyStart, end, ctx)
			if len(a.steps) > beforeSteps {
				a.attachLoopMetadata(beforeSteps, beforeLoops, loopCond, loopBound, loopBoundExpr, ctx)
			}
			i = next
			continue
		}

		// `try { ... } catch (...) { ... } finally { ... }`
		if t.kind == tokIdent && (t.val == "try" || t.val == "finally") && a.tok(i+1).val == "{" {
			closeIdx := a.matchClose(i + 1)
			ctx = a.walkBlock(i+2, closeIdx, ctx)
			i = closeIdx + 1
			continue
		}
		if t.kind == tokIdent && t.val == "catch" {
			j := i + 1
			if a.tok(j).val == "(" {
				j = a.matchClose(j) + 1
			}
			if a.tok(j).val == "{" {
				closeIdx := a.matchClose(j)
				catchCtx := ctx
				catchCtx.cond = combineCond(ctx.cond, "on error")
				a.walkBlock(j+1, closeIdx, catchCtx)
				i = closeIdx + 1
				continue
			}
		}

		// Standalone block `{ ... }`
		if t.kind == tokPunct && t.val == "{" {
			closeIdx := a.matchClose(i)
			ctx = a.walkBlock(i+1, closeIdx, ctx)
			i = closeIdx + 1
			continue
		}

		// General expression statement (e.g. `wf.phase("Plan");`, `await wf.task(...);`).
		stmtEnd := a.findStmtEnd(i, end)
		if stmtEnd <= i {
			i++
			continue
		}
		a.walkExpr(i, stmtEnd, &ctx, "")
		i = stmtEnd
	}
	return ctx
}

func (a *analyzer) walkBodyOrStmt(pos, end int, ctx walkCtx) int {
	if pos >= end {
		return pos
	}
	if a.tok(pos).val == "{" {
		closeIdx := a.matchClose(pos)
		a.walkBlock(pos+1, closeIdx, ctx)
		return closeIdx + 1
	}
	if a.tok(pos).kind == tokIdent && a.tok(pos).val == "if" {
		// Handle `else if (...) ...`
		a.walkBlock(pos, end, ctx)
		return end
	}
	stmtEnd := a.findStmtEnd(pos, end)
	a.walkExpr(pos, stmtEnd, &ctx, "")
	return stmtEnd
}

func (a *analyzer) findStmtEnd(start, end int) int {
	depth := 0
	for i := start; i < end; i++ {
		t := a.toks[i]
		if t.kind == tokPunct {
			switch t.val {
			case "(", "{", "[":
				depth++
			case ")", "}", "]":
				if depth == 0 {
					return i
				}
				depth--
			case ";":
				if depth == 0 {
					return i + 1
				}
			}
		}
		if depth == 0 && i > start && t.line > a.toks[i-1].line {
			if !continuesExpr(a.toks[i-1]) && !continuesLeading(t) {
				return i
			}
		}
	}
	return end
}

func (a *analyzer) walkExpr(start, end int, ctx *walkCtx, assignVar string) {
	for i := start; i < end; i++ {
		t := a.toks[i]
		if t.kind != tokIdent {
			continue
		}
		// Match `<wf>.<method>(...)`
		if t.val == a.wfName && i+3 < end && a.toks[i+1].val == "." &&
			a.toks[i+2].kind == tokIdent && a.toks[i+3].val == "(" {
			method := a.toks[i+2].val
			closeParen := a.matchClose(i + 3)
			if closeParen > end {
				closeParen = end
			}
			a.handleWfCall(method, i+4, closeParen, t.line, ctx, assignVar)
			i = closeParen
			continue
		}
		// Match `Promise.all(...)`
		if t.val == "Promise" && i+3 < end && a.toks[i+1].val == "." &&
			(a.toks[i+2].val == "all" || a.toks[i+2].val == "allSettled") && a.toks[i+3].val == "(" {
			closeParen := a.matchClose(i + 3)
			if closeParen > end {
				closeParen = end
			}
			a.handleParallel(i+4, closeParen, ctx)
			i = closeParen
			continue
		}
	}
}

func (a *analyzer) handleWfCall(method string, argStart, argEnd, line int, ctx *walkCtx, assignVar string) {
	args := a.splitArgs(argStart, argEnd)
	switch method {
	case "phase":
		if len(args) >= 1 {
			if title, ok := a.stringLiteral(args[0][0], args[0][1]); ok {
				ctx.phase = title
			}
		}
	case "round":
		if len(args) == 0 || a.isNullOrUndefined(args[0][0], args[0][1]) {
			ctx.loopID = ""
			return
		}
		name, ok := a.stringLiteral(args[0][0], args[0][1])
		if !ok {
			name = a.renderExpr(args[0][0], args[0][1])
		}
		var maxRounds int
		var maxExpr string
		if len(args) >= 3 {
			if n, ok := a.evalNumberExpr(args[2][0], args[2][1]); ok {
				maxRounds = int(n)
			} else if c, ok := a.evalConst(args[2][0], args[2][1]); ok && c.hasNum {
				maxRounds = int(c.num)
				maxExpr = c.expr
			}
			if maxExpr == "" {
				raw := a.renderExpr(args[2][0], args[2][1])
				if raw != "" && fmt.Sprintf("%d", maxRounds) != raw {
					if c, ok := a.consts[raw]; ok && c.expr != "" {
						maxExpr = c.expr
					} else {
						maxExpr = raw
					}
				}
			}
		}
		ctx.loopID = a.ensureLoop(name, maxRounds, maxExpr, ctx.phase)

	case "parallel":
		if len(args) >= 1 {
			a.handleParallel(args[0][0], args[0][1], ctx)
		}

	case "pipeline":
		if len(args) >= 2 {
			a.nextPar++
			pipeID := fmt.Sprintf("pipe_%d", a.nextPar)
			over := a.renderExpr(args[0][0], args[0][1])
			for stageIdx, stArg := range args[1:] {
				stCtx := *ctx
				stCtx.parallelID = pipeID
				stCtx.parallelKind = "pipeline"
				stCtx.fanOut = true
				stCtx.fanOutOver = over
				stCtx.stageIndex = stageIdx
				a.walkCallbackBody(stArg[0], stArg[1], stCtx)
			}
		}

	case "task":
		st := a.newStep(KindTask, line, *ctx, assignVar)
		if len(args) >= 1 {
			a.applyTaskTarget(&st, args[0][0], args[0][1])
		}
		if len(args) >= 2 {
			st.Prompt = a.renderPrompt(args[1][0], args[1][1])
		}
		if len(args) >= 3 {
			a.applyTaskOpts(&st, args[2][0], args[2][1], ctx)
		}
		if st.Label == "" {
			st.Label = deriveLabel(st)
		}
		a.recordStep(st, assignVar)

	case "reply":
		st := a.newStep(KindReply, line, *ctx, assignVar)
		if len(args) >= 1 {
			if targetVar := leadingIdent(a.toks[args[0][0]:args[0][1]]); targetVar != "" {
				if prevID, ok := a.varSteps[targetVar]; ok {
					st.ReplyTo = prevID
					if prev, ok := a.stepByID(prevID); ok {
						st.Bot = prev.Bot
						st.DynamicBot = prev.DynamicBot
						st.Runtime, st.DynamicRuntime = prev.Runtime, prev.DynamicRuntime
						st.Machine, st.DynamicMachine = prev.Machine, prev.DynamicMachine
						if st.Project == "" {
							st.Project = prev.Project
						}
					}
				}
			}
		}
		if len(args) >= 2 {
			st.Prompt = a.renderPrompt(args[1][0], args[1][1])
		}
		if len(args) >= 3 {
			a.applyTaskOpts(&st, args[2][0], args[2][1], ctx)
		}
		if st.Label == "" {
			st.Label = deriveLabel(st)
		}
		a.recordStep(st, assignVar)

	case "ask":
		st := a.newStep(KindAsk, line, *ctx, assignVar)
		if len(args) >= 1 {
			st.Prompt = a.renderPrompt(args[0][0], args[0][1])
		}
		if len(args) >= 2 {
			st.Options = a.stringArrayLiteral(args[1][0], args[1][1])
		}
		st.Label = deriveLabel(st)
		a.recordStep(st, assignVar)

	case "sleep":
		st := a.newStep(KindSleep, line, *ctx, assignVar)
		if len(args) >= 1 {
			if ms, ok := a.evalNumberExpr(args[0][0], args[0][1]); ok {
				st.DurationMs = ms
				st.Duration = FormatDuration(ms)
			} else {
				st.Duration = a.renderExpr(args[0][0], args[0][1])
			}
		}
		st.Label = deriveLabel(st)
		a.recordStep(st, assignVar)

	case "bots":
		st := a.newStep(KindBots, line, *ctx, assignVar)
		st.Label = "List bots"
		a.recordStep(st, assignVar)

	case "recall":
		st := a.newStep(KindRecall, line, *ctx, assignVar)
		if len(args) >= 2 {
			kind, _ := a.stringLiteral(args[0][0], args[0][1])
			target := a.renderExpr(args[1][0], args[1][1])
			st.Prompt = strings.TrimSpace(kind + " " + target)
		}
		st.Label = deriveLabel(st)
		a.recordStep(st, assignVar)
	}
}

func (a *analyzer) handleParallel(start, end int, ctx *walkCtx) {
	if start >= end {
		return
	}
	a.nextPar++
	parID := fmt.Sprintf("par_%d", a.nextPar)

	// Static array of thunks/promises: `[ () => wf.task(...), () => wf.task(...) ]`
	if a.tok(start).val == "[" {
		closeArr := a.matchClose(start)
		items := a.splitArgs(start+1, closeArr)
		for _, it := range items {
			pCtx := *ctx
			pCtx.parallelID = parID
			pCtx.parallelKind = "parallel"
			a.walkCallbackBody(it[0], it[1], pCtx)
		}
		return
	}

	// Dynamic fan-out: `items.map((x) => () => wf.task(...))`
	for i := start; i < end-2; i++ {
		if a.toks[i].val == "." && a.toks[i+1].kind == tokIdent && a.toks[i+1].val == "map" && a.toks[i+2].val == "(" {
			closeMap := a.matchClose(i + 2)
			over := a.renderExpr(start, i)
			pCtx := *ctx
			pCtx.parallelID = parID
			pCtx.parallelKind = "parallel"
			pCtx.fanOut = true
			pCtx.fanOutOver = over
			a.walkCallbackBody(i+3, closeMap, pCtx)
			return
		}
	}

	// Fallback: walk inner expression under parallel context.
	pCtx := *ctx
	pCtx.parallelID = parID
	pCtx.parallelKind = "parallel"
	a.walkExpr(start, end, &pCtx, "")
}

func (a *analyzer) walkCallbackBody(start, end int, ctx walkCtx) {
	// Peel one or two arrow-function wrappers: `(item) => () => wf.task(...)` or `(item) => { ... }`
	cur := start
	for tries := 0; tries < 2; tries++ {
		arrow := -1
		depth := 0
		for i := cur; i < end; i++ {
			t := a.toks[i]
			if t.kind == tokPunct {
				switch t.val {
				case "(", "{", "[":
					depth++
				case ")", "}", "]":
					depth--
				case "=>":
					if depth == 0 {
						arrow = i
					}
				}
			}
			if arrow >= 0 {
				break
			}
		}
		if arrow < 0 {
			break
		}
		cur = arrow + 1
	}
	if cur < end && a.tok(cur).val == "{" {
		closeIdx := a.matchClose(cur)
		a.walkBlock(cur+1, closeIdx, ctx)
		return
	}
	a.walkExpr(cur, end, &ctx, "")
}

func (a *analyzer) applyTaskTarget(st *Step, start, end int) {
	if start >= end {
		return
	}
	value := func(lo, hi int) (string, bool) {
		if v, ok := a.stringLiteral(lo, hi); ok {
			return v, false
		}
		return a.renderExpr(lo, hi), true
	}
	if end == start+1 && a.tok(start).kind == tokIdent {
		if idx, ok := a.objTargets[a.tok(start).val]; ok {
			start = idx
		}
	}
	if a.tok(start).val != "{" {
		st.Bot, st.DynamicBot = value(start, end)
		return
	}
	for _, field := range a.splitArgs(start+1, a.matchClose(start)) {
		lo, hi := field[0], field[1]
		if lo >= hi {
			continue
		}
		key := a.tok(lo).val
		if lo+1 < hi && a.tok(lo+1).val == ":" {
			lo += 2
		}
		if lo >= hi {
			continue
		}
		switch key {
		case "bot":
			st.Bot, st.DynamicBot = value(lo, hi)
		case "runtime":
			st.Runtime, st.DynamicRuntime = value(lo, hi)
		case "machine":
			st.Machine, st.DynamicMachine = value(lo, hi)
		}
	}
}

func (a *analyzer) applyTaskOpts(st *Step, start, end int, ctx *walkCtx) {
	if start >= end {
		return
	}
	// Shared options variable (e.g. `const at = { project: args.project }; wf.task(..., at)`)
	if end == start+1 && a.tok(start).kind == tokIdent {
		if proj, ok := a.objProjects[a.tok(start).val]; ok {
			st.Project = proj
		}
		return
	}
	if a.tok(start).val != "{" {
		return
	}
	closeIdx := a.matchClose(start)
	for _, prop := range a.splitArgs(start+1, closeIdx) {
		p0, p1 := prop[0], prop[1]
		if p0 >= p1 {
			continue
		}
		// Spread `...at`
		if a.tok(p0).val == "..." && p0+1 < p1 && a.tok(p0+1).kind == tokIdent {
			if proj, ok := a.objProjects[a.tok(p0+1).val]; ok && st.Project == "" {
				st.Project = proj
			}
			continue
		}
		key := a.tok(p0).val
		valStart, valEnd := p0, p1
		if p0+1 < p1 && a.tok(p0+1).val == ":" {
			valStart = p0 + 2
		} else {
			// Shorthand `{ schema }` or `{ project }`
			valStart, valEnd = p0, p0+1
		}
		switch key {
		case "phase":
			if v, ok := a.stringLiteral(valStart, valEnd); ok {
				st.Phase = v
			}
		case "label":
			if v, ok := a.stringLiteral(valStart, valEnd); ok {
				st.Label = v
			} else {
				st.Label = a.renderExpr(valStart, valEnd)
			}
		case "project":
			if v, ok := a.stringLiteral(valStart, valEnd); ok {
				st.Project = v
			} else {
				st.Project = a.renderExpr(valStart, valEnd)
			}
		case "failOnError":
			if valEnd == valStart+1 && a.tok(valStart).kind == tokIdent {
				if a.tok(valStart).val == "false" {
					f := false
					st.FailOnError = &f
				} else if a.tok(valStart).val == "true" {
					tr := true
					st.FailOnError = &tr
				}
			}
		case "loop":
			if v, ok := a.stringLiteral(valStart, valEnd); ok {
				st.LoopID = a.ensureLoop(v, 0, "", st.Phase)
			}
		case "schema":
			if valEnd == valStart+1 && a.tok(valStart).kind == tokIdent {
				st.SchemaName = a.tok(valStart).val
				st.SchemaFields = slices.Clone(a.schemas[st.SchemaName])
			} else if a.tok(valStart).val == "{" {
				cl := a.matchClose(valStart)
				st.SchemaName = "schema"
				st.SchemaFields = a.extractSchemaFields(valStart+1, cl)
			}
		}
	}
}

func (a *analyzer) extractSchemaFields(start, end int) []string {
	for i := start; i < end; i++ {
		if (a.toks[i].kind == tokIdent || a.toks[i].kind == tokString) &&
			a.toks[i].val == "properties" && i+2 < end && a.toks[i+1].val == ":" && a.toks[i+2].val == "{" {
			cl := a.matchClose(i + 2)
			var fields []string
			for _, prop := range a.splitArgs(i+3, cl) {
				if prop[0] < prop[1] && (a.toks[prop[0]].kind == tokIdent || a.toks[prop[0]].kind == tokString) {
					fields = appendUnique(fields, a.toks[prop[0]].val)
				}
			}
			return fields
		}
	}
	return nil
}

func (a *analyzer) extractObjFieldExpr(start, end int, field string) string {
	for _, prop := range a.splitArgs(start, end) {
		if prop[0]+2 < prop[1] && a.toks[prop[0]].val == field && a.toks[prop[0]+1].val == ":" {
			if v, ok := a.stringLiteral(prop[0]+2, prop[1]); ok {
				return v
			}
			return a.renderExpr(prop[0]+2, prop[1])
		}
	}
	return ""
}

func (a *analyzer) newStep(kind StepKind, line int, ctx walkCtx, varName string) Step {
	return Step{
		ID:           fmt.Sprintf("step_%d", len(a.steps)+1),
		Kind:         kind,
		Phase:        ctx.phase,
		VarName:      varName,
		Conditional:  ctx.cond != "",
		CondLabel:    ctx.cond,
		ParallelID:   ctx.parallelID,
		ParallelKind: ctx.parallelKind,
		FanOut:       ctx.fanOut,
		FanOutOver:   ctx.fanOutOver,
		StageIndex:   ctx.stageIndex,
		LoopID:       ctx.loopID,
		Line:         line,
	}
}

func (a *analyzer) recordStep(st Step, assignVar string) {
	a.steps = append(a.steps, st)
	if assignVar != "" && st.Kind == KindTask {
		a.varSteps[assignVar] = st.ID
	}
	if st.LoopID != "" {
		for i := range a.loops {
			if a.loops[i].ID == st.LoopID {
				a.loops[i].StepIDs = appendUnique(a.loops[i].StepIDs, st.ID)
				if a.loops[i].Phase == "" {
					a.loops[i].Phase = st.Phase
				}
				break
			}
		}
	}
}

func (a *analyzer) stepByID(id string) (Step, bool) {
	for _, st := range a.steps {
		if st.ID == id {
			return st, true
		}
	}
	return Step{}, false
}

func (a *analyzer) ensureLoop(name string, maxRounds int, maxExpr, phase string) string {
	if name == "" {
		name = "loop"
	}
	if idx, ok := a.loopsByName[name]; ok {
		l := &a.loops[idx]
		if l.MaxRounds == 0 && maxRounds > 0 {
			l.MaxRounds = maxRounds
		}
		if l.MaxExpr == "" && maxExpr != "" {
			l.MaxExpr = maxExpr
		}
		if l.Phase == "" && phase != "" {
			l.Phase = phase
		}
		return l.ID
	}
	id := fmt.Sprintf("loop_%d", len(a.loops)+1)
	a.loopsByName[name] = len(a.loops)
	a.loops = append(a.loops, LoopGroup{
		ID:        id,
		Name:      name,
		MaxRounds: maxRounds,
		MaxExpr:   maxExpr,
		Phase:     phase,
	})
	return id
}

func (a *analyzer) parseLoopHeader(kind string, start, end int) (cond string, bound int, boundExpr string) {
	if kind == "while" {
		cond = cleanCond(a.renderExpr(start, end))
		bound, boundExpr = a.extractBound(start, end)
		return cond, bound, boundExpr
	}
	// `for (init; cond; post)` -> pick middle semicolon section if present.
	var semis []int
	depth := 0
	for i := start; i < end; i++ {
		if a.toks[i].kind == tokPunct {
			switch a.toks[i].val {
			case "(", "{", "[":
				depth++
			case ")", "}", "]":
				depth--
			case ";":
				if depth == 0 {
					semis = append(semis, i)
				}
			}
		}
	}
	if len(semis) >= 2 {
		cStart, cEnd := semis[0]+1, semis[1]
		cond = cleanCond(a.renderExpr(cStart, cEnd))
		bound, boundExpr = a.extractBound(cStart, cEnd)
		return cond, bound, boundExpr
	}
	// `for (const item of items)`
	cond = cleanCond(a.renderExpr(start, end))
	return cond, 0, ""
}

func (a *analyzer) extractBound(start, end int) (int, string) {
	for i := start; i < end-1; i++ {
		if a.toks[i].kind == tokPunct && (a.toks[i].val == "<=" || a.toks[i].val == "<") {
			rhs := a.toks[i+1]
			if n, ok := parseInt64(rhs); ok {
				return int(n), ""
			}
			if rhs.kind == tokIdent {
				if c, ok := a.consts[rhs.val]; ok && c.hasNum {
					return int(c.num), c.expr
				}
				return 0, rhs.val
			}
		}
	}
	return 0, ""
}

func (a *analyzer) attachLoopMetadata(beforeSteps, beforeLoops int, cond string, bound int, boundExpr string, ctx walkCtx) {
	firstBodyStep := a.steps[beforeSteps].ID
	// Check if steps added inside the loop body already belong to a LoopGroup (via wf.round).
	var loopID string
	for i := beforeSteps; i < len(a.steps); i++ {
		if a.steps[i].LoopID != "" {
			loopID = a.steps[i].LoopID
			break
		}
	}
	if loopID == "" {
		// Auto-wrap in a loop group.
		name := "loop"
		if len(a.loops) > beforeLoops {
			loopID = a.loops[beforeLoops].ID
		} else {
			id := fmt.Sprintf("loop_%d", len(a.loops)+1)
			a.loops = append(a.loops, LoopGroup{
				ID:        id,
				Name:      name,
				MaxRounds: bound,
				MaxExpr:   boundExpr,
				Condition: cond,
				Phase:     ctx.phase,
				ReentryID: firstBodyStep,
			})
			loopID = id
		}
		for i := beforeSteps; i < len(a.steps); i++ {
			a.steps[i].LoopID = loopID
			for li := range a.loops {
				if a.loops[li].ID == loopID {
					a.loops[li].StepIDs = appendUnique(a.loops[li].StepIDs, a.steps[i].ID)
					if a.loops[li].Phase == "" {
						a.loops[li].Phase = a.steps[i].Phase
					}
				}
			}
		}
		return
	}
	for i := range a.loops {
		if a.loops[i].ID == loopID {
			if a.loops[i].Condition == "" && cond != "" {
				a.loops[i].Condition = cond
			}
			if a.loops[i].MaxRounds == 0 && bound > 0 {
				a.loops[i].MaxRounds = bound
			}
			if a.loops[i].MaxExpr == "" && boundExpr != "" {
				a.loops[i].MaxExpr = boundExpr
			}
			if a.loops[i].ReentryID == "" {
				a.loops[i].ReentryID = firstBodyStep
			}
			break
		}
	}
}

func (a *analyzer) stringLiteral(start, end int) (string, bool) {
	if end == start+1 && a.tok(start).kind == tokString {
		return a.tok(start).val, true
	}
	return "", false
}

func (a *analyzer) isNullOrUndefined(start, end int) bool {
	return end == start+1 && a.tok(start).kind == tokIdent && (a.tok(start).val == "null" || a.tok(start).val == "undefined")
}

func (a *analyzer) stringArrayLiteral(start, end int) []string {
	if start >= end || a.tok(start).val != "[" {
		return nil
	}
	cl := a.matchClose(start)
	var out []string
	for _, it := range a.splitArgs(start+1, cl) {
		if s, ok := a.stringLiteral(it[0], it[1]); ok {
			out = append(out, s)
		} else if expr := a.renderExpr(it[0], it[1]); expr != "" {
			out = append(out, expr)
		}
	}
	return out
}

func (a *analyzer) renderPrompt(start, end int) string {
	if start >= end {
		return ""
	}
	if end == start+1 {
		t := a.toks[start]
		if t.kind == tokString || t.kind == tokTemplate {
			return normalizeSpace(t.val)
		}
	}
	// Join string concatenation segments cleanly: `"Review: " + args.goal` -> `Review: ${args.goal}`.
	var parts []string
	cur := start
	depth := 0
	flush := func(segStart, segEnd int) {
		if segStart >= segEnd {
			return
		}
		if segEnd == segStart+1 && (a.toks[segStart].kind == tokString || a.toks[segStart].kind == tokTemplate) {
			parts = append(parts, a.toks[segStart].val)
			return
		}
		expr := a.renderExpr(segStart, segEnd)
		if expr != "" {
			parts = append(parts, "${"+expr+"}")
		}
	}
	sawPlus := false
	for i := start; i < end; i++ {
		t := a.toks[i]
		if t.kind == tokPunct {
			switch t.val {
			case "(", "{", "[":
				depth++
			case ")", "}", "]":
				depth--
			case "+":
				if depth == 0 {
					sawPlus = true
					flush(cur, i)
					cur = i + 1
				}
			}
		}
	}
	if sawPlus {
		flush(cur, end)
		return normalizeSpace(strings.Join(parts, ""))
	}
	return normalizeSpace(a.renderExpr(start, end))
}

func (a *analyzer) renderExpr(start, end int) string {
	if start >= end {
		return ""
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		t := a.toks[i]
		if i > start && needsSpace(a.toks[i-1], t) {
			b.WriteByte(' ')
		}
		if t.kind == tokString || t.kind == tokTemplate {
			b.WriteString(t.raw)
		} else {
			b.WriteString(t.val)
		}
	}
	return strings.TrimSpace(b.String())
}

func needsSpace(prev, cur token) bool {
	if cur.kind == tokPunct {
		switch cur.val {
		case ".", "?.", ",", ";", ")", "]", "(", "[":
			return false
		}
	}
	if prev.kind == tokPunct {
		switch prev.val {
		case ".", "?.", "(", "[", "!":
			return false
		case ",":
			return true
		}
	}
	return true
}

func leadingIdent(ts []token) string {
	for _, t := range ts {
		if t.kind == tokIdent {
			return t.val
		}
	}
	return ""
}

func (st Step) TargetLabel() string {
	if st.Bot != "" {
		return st.Bot
	}
	if st.Machine != "" && st.Runtime != "" {
		return st.Runtime + "@" + st.Machine
	}
	return st.Runtime
}

func deriveLabel(st Step) string {
	switch st.Kind {
	case KindTask:
		if st.Prompt != "" {
			return clipLine(st.Prompt, 44)
		}
		if st.TargetLabel() != "" {
			return st.TargetLabel()
		}
		return "Task"
	case KindReply:
		if st.Prompt != "" {
			return clipLine(st.Prompt, 44)
		}
		if st.TargetLabel() != "" {
			return "Reply to " + st.TargetLabel()
		}
		return "Reply"
	case KindAsk:
		if st.Prompt != "" {
			return clipLine(st.Prompt, 44)
		}
		return "Ask user"
	case KindSleep:
		if st.Duration != "" {
			return "Wait " + st.Duration
		}
		return "Sleep"
	case KindRecall:
		if st.Prompt != "" {
			return "Recall " + clipLine(st.Prompt, 36)
		}
		return "Recall"
	default:
		return string(st.Kind)
	}
}

func clipLine(s string, maxRunes int) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
}

func normalizeSpace(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func cleanCond(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 48 {
		return strings.TrimSpace(string(r[:47])) + "…"
	}
	return s
}

func combineCond(prev, next string) string {
	if prev == "" {
		return next
	}
	if next == "" {
		return prev
	}
	return prev + " && " + next
}

func buildEdges(steps []Step, loops []LoopGroup) []Edge {
	var edges []Edge
	if len(steps) == 0 {
		return nil
	}
	var frontier []string
	i := 0
	for i < len(steps) {
		st := steps[i]
		// Parallel / Pipeline group.
		if st.ParallelID != "" {
			j := i + 1
			for j < len(steps) && steps[j].ParallelID == st.ParallelID {
				j++
			}
			group := steps[i:j]
			if st.ParallelKind == "pipeline" {
				// Group by StageIndex and chain stages sequentially.
				stageMap := map[int][]Step{}
				var stageKeys []int
				for _, g := range group {
					if _, ok := stageMap[g.StageIndex]; !ok {
						stageKeys = append(stageKeys, g.StageIndex)
					}
					stageMap[g.StageIndex] = append(stageMap[g.StageIndex], g)
				}
				slices.Sort(stageKeys)
				curFront := frontier
				for _, sk := range stageKeys {
					stageSteps := stageMap[sk]
					var nextFront []string
					for _, s := range stageSteps {
						for _, f := range curFront {
							edges = append(edges, makeFlowEdge(f, s))
						}
						nextFront = append(nextFront, s.ID)
					}
					curFront = nextFront
				}
				frontier = curFront
			} else {
				// Parallel fan-out from frontier to all branches; all branches become next frontier.
				var nextFront []string
				for _, s := range group {
					for _, f := range frontier {
						edges = append(edges, makeFlowEdge(f, s))
					}
					nextFront = append(nextFront, s.ID)
				}
				frontier = nextFront
			}
			i = j
			continue
		}

		// Regular sequential step.
		for _, f := range frontier {
			edges = append(edges, makeFlowEdge(f, st))
		}
		frontier = []string{st.ID}
		i++
	}

	// Add loop return arcs.
	for _, l := range loops {
		if len(l.StepIDs) == 0 {
			continue
		}
		from := l.StepIDs[len(l.StepIDs)-1]
		to := l.ReentryID
		if to == "" {
			to = l.StepIDs[0]
		}
		label := ""
		switch {
		case l.MaxRounds > 0:
			label = fmt.Sprintf("up to %d rounds", l.MaxRounds)
		case l.Condition != "":
			label = l.Condition
		}
		edges = append(edges, Edge{From: from, To: to, Kind: EdgeLoopBack, Label: label})
	}
	return edges
}

func makeFlowEdge(from string, to Step) Edge {
	if to.Conditional {
		return Edge{From: from, To: to.ID, Kind: EdgeConditional, Label: to.CondLabel}
	}
	return Edge{From: from, To: to.ID, Kind: EdgeFlow}
}

func buildPhases(steps *[]Step, metaPhases []protocol.WorkflowPhase) []Phase {
	var seen []Phase
	at := map[string]int{}
	for _, st := range *steps {
		idx, ok := at[st.Phase]
		if !ok {
			idx = len(seen)
			at[st.Phase] = idx
			seen = append(seen, Phase{Title: st.Phase})
		}
		seen[idx].StepIDs = append(seen[idx].StepIDs, st.ID)
	}

	var out []Phase
	if len(metaPhases) == 0 {
		out = seen
	} else {
		before := map[int][]Phase{}
		used := map[string]bool{}
		var wait []Phase
		for _, mp := range metaPhases {
			if used[mp.Title] {
				continue
			}
			used[mp.Title] = true
			if idx, ok := at[mp.Title]; ok {
				seen[idx].Detail = mp.Detail
				before[idx] = append(before[idx], wait...)
				wait = nil
				continue
			}
			wait = append(wait, Phase{Title: mp.Title, Detail: mp.Detail, Planned: true})
		}
		out = make([]Phase, 0, len(seen)+len(metaPhases))
		for i, ph := range seen {
			out = append(out, before[i]...)
			out = append(out, ph)
		}
		out = append(out, wait...)
	}
	for i := range out {
		out[i].ID = fmt.Sprintf("phase-%d", i)
	}
	return out
}

func buildCrew(steps []Step) []CrewMember {
	var out []CrewMember
	at := map[[3]string]int{}
	for _, st := range steps {
		if st.Bot == "" && st.Runtime == "" {
			continue
		}
		key := [3]string{st.Bot, st.Runtime, st.Machine}
		idx, ok := at[key]
		if !ok {
			idx = len(out)
			at[key] = idx
			out = append(out, CrewMember{Bot: st.Bot, Runtime: st.Runtime, Machine: st.Machine, Dynamic: st.DynamicBot || st.DynamicRuntime || st.DynamicMachine})
		}
		switch st.Kind {
		case KindTask:
			out[idx].TaskCount++
		case KindReply:
			out[idx].Replies++
		}
	}
	return out
}

func buildStats(p Plan) Stats {
	st := Stats{
		Steps: len(p.Steps),
		Loops: len(p.Loops),
	}
	for _, ph := range p.Phases {
		if ph.Title != "" {
			st.Phases++
		}
	}
	parSeen := map[string]bool{}
	for _, s := range p.Steps {
		switch s.Kind {
		case KindTask:
			st.Tasks++
		case KindAsk:
			st.Gates++
		}
		if s.ParallelID != "" && !parSeen[s.ParallelID] {
			parSeen[s.ParallelID] = true
			st.Parallels++
		}
		if s.SchemaName != "" {
			st.SchemaSteps++
		}
	}
	return st
}
