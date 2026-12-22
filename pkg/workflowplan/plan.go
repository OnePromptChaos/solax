package workflowplan

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Plan is the structured pre-trigger blueprint extracted from a workflow's
// metadata and TypeScript source.
type Plan struct {
	Name        string
	Description string
	WhenToUse   string
	Phases      []Phase
	Steps       []Step
	Edges       []Edge
	Loops       []LoopGroup
	Crew        []CrewMember
	Args        []ArgField
	Stats       Stats
}

// Phase groups ordered blueprint steps under one declared or observed phase.
type Phase struct {
	ID      string
	Title   string
	Detail  string
	StepIDs []string
	Planned bool // true when declared in meta.phases but no static calls matched it
}

// StepKind identifies the kind of workflow operation a blueprint node represents.
type StepKind string

const (
	KindTask   StepKind = "task"
	KindReply  StepKind = "reply"
	KindAsk    StepKind = "ask"
	KindSleep  StepKind = "sleep"
	KindBots   StepKind = "bots"
	KindRecall StepKind = "recall"
	KindPhase  StepKind = "phase" // placeholder when only meta.phases is known
)

// Step is one node in the pre-trigger workflow blueprint.
type Step struct {
	ID             string
	Kind           StepKind
	Label          string
	Phase          string
	Bot            string
	DynamicBot     bool
	Runtime        string
	Machine        string
	DynamicRuntime bool
	DynamicMachine bool
	Project        string
	Prompt         string
	Options        []string
	Duration       string
	DurationMs     int64
	VarName        string
	ReplyTo        string
	SchemaName     string
	SchemaFields   []string
	FailOnError    *bool
	Conditional    bool
	CondLabel      string
	ParallelID     string
	ParallelKind   string // "parallel" | "pipeline" | ""
	FanOut         bool
	FanOutOver     string
	StageIndex     int
	LoopID         string
	Line           int
}

// EdgeKind distinguishes normal flow, conditional branches, loop arcs, and replies.
type EdgeKind string

const (
	EdgeFlow        EdgeKind = "flow"
	EdgeConditional EdgeKind = "conditional"
	EdgeLoopBack    EdgeKind = "loop_back"
	EdgeReply       EdgeKind = "reply"
)

// Edge links two steps in the blueprint schematic.
type Edge struct {
	From  string
	To    string
	Kind  EdgeKind
	Label string
}

// LoopGroup wraps a bounded or conditional repeating block of steps.
type LoopGroup struct {
	ID        string
	Name      string
	MaxRounds int
	MaxExpr   string
	Condition string
	Phase     string
	StepIDs   []string
	ReentryID string // first step executed on repeat rounds (often first reply)
}

type CrewMember struct {
	Runtime   string
	Machine   string
	Bot       string
	Dynamic   bool
	TaskCount int
	Replies   int
}

// ArgField describes one input parameter expected in args.
type ArgField struct {
	Name     string
	Type     string // "string" | "number" | "boolean" | "string[]" | "json"
	Optional bool
	Default  string
}

// Stats aggregates blueprint metrics for the telemetry strip.
type Stats struct {
	Phases      int
	Steps       int
	Tasks       int
	Loops       int
	Gates       int
	Parallels   int
	SchemaSteps int
}

// StepByID returns the step with the given ID, if present.
func (p Plan) StepByID(id string) (Step, bool) {
	for _, st := range p.Steps {
		if st.ID == id {
			return st, true
		}
	}
	return Step{}, false
}

// LoopByID returns the loop group with the given ID, if present.
func (p Plan) LoopByID(id string) (LoopGroup, bool) {
	for _, l := range p.Loops {
		if l.ID == id {
			return l, true
		}
	}
	return LoopGroup{}, false
}

// ConnectedPath returns the set of step IDs and edge indices reachable upstream
// and downstream from focusID along execution flow edges (excluding loop-back
// cycles so highlighting stays directional and readable).
func (p Plan) ConnectedPath(focusID string) (steps map[string]bool, edges map[int]bool) {
	steps = map[string]bool{}
	edges = map[int]bool{}
	if focusID == "" {
		return steps, edges
	}
	if _, ok := p.StepByID(focusID); !ok {
		return steps, edges
	}
	steps[focusID] = true

	// Trace downstream.
	q := []string{focusID}
	seenDown := map[string]bool{focusID: true}
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		for i, e := range p.Edges {
			if e.From != cur {
				continue
			}
			if e.Kind == EdgeLoopBack {
				if cur == focusID {
					edges[i] = true
					steps[e.To] = true
				}
				continue
			}
			edges[i] = true
			steps[e.To] = true
			if !seenDown[e.To] {
				seenDown[e.To] = true
				q = append(q, e.To)
			}
		}
	}

	// Trace upstream.
	q = []string{focusID}
	seenUp := map[string]bool{focusID: true}
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		for i, e := range p.Edges {
			if e.To != cur || e.Kind == EdgeLoopBack {
				continue
			}
			edges[i] = true
			steps[e.From] = true
			if !seenUp[e.From] {
				seenUp[e.From] = true
				q = append(q, e.From)
			}
		}
	}
	return steps, edges
}

// ParseArgs extracts string form values for each declared ArgField from a raw JSON
// args object. Missing fields receive their static default, if any.
func ParseArgs(fields []ArgField, raw json.RawMessage) map[string]string {
	out := make(map[string]string, len(fields))
	for _, f := range fields {
		if f.Default != "" {
			out[f.Name] = f.Default
		}
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return out
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return out
	}
	for _, f := range fields {
		v, ok := obj[f.Name]
		if !ok {
			continue
		}
		switch f.Type {
		case "string":
			var s string
			if json.Unmarshal(v, &s) == nil {
				out[f.Name] = s
			} else {
				out[f.Name] = strings.TrimSpace(string(v))
			}
		case "string[]":
			var ss []string
			if json.Unmarshal(v, &ss) == nil {
				out[f.Name] = strings.Join(ss, ", ")
			} else {
				out[f.Name] = strings.TrimSpace(string(v))
			}
		default:
			out[f.Name] = strings.TrimSpace(string(v))
		}
	}
	return out
}

// MarshalArgs serializes form values into a deterministic JSON object matching
// the detected ArgField types. Empty optional fields are omitted.
func MarshalArgs(fields []ArgField, values map[string]string) (json.RawMessage, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	obj := make(map[string]any, len(fields))
	for _, f := range fields {
		raw, ok := values[f.Name]
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		switch f.Type {
		case "number":
			if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				obj[f.Name] = n
			} else if fl, err := strconv.ParseFloat(trimmed, 64); err == nil {
				obj[f.Name] = fl
			} else {
				return nil, fmt.Errorf("argument %q must be a number", f.Name)
			}
		case "boolean":
			b, err := strconv.ParseBool(strings.ToLower(trimmed))
			if err != nil {
				return nil, fmt.Errorf("argument %q must be true or false", f.Name)
			}
			obj[f.Name] = b
		case "string[]":
			if strings.HasPrefix(trimmed, "[") {
				var arr []string
				if err := json.Unmarshal([]byte(trimmed), &arr); err != nil {
					return nil, fmt.Errorf("argument %q must be a JSON string array or comma-separated list", f.Name)
				}
				obj[f.Name] = arr
			} else {
				var parts []string
				for _, part := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == ',' || r == '\n' }) {
					if p := strings.TrimSpace(part); p != "" {
						parts = append(parts, p)
					}
				}
				obj[f.Name] = parts
			}
		case "json":
			var anyVal any
			if err := json.Unmarshal([]byte(trimmed), &anyVal); err != nil {
				return nil, fmt.Errorf("argument %q must be valid JSON", f.Name)
			}
			obj[f.Name] = anyVal
		default:
			obj[f.Name] = raw
		}
	}
	if len(obj) == 0 {
		return nil, nil
	}
	// Keep key order matching fields for clean readable JSON.
	var b strings.Builder
	b.WriteByte('{')
	written := 0
	for _, f := range fields {
		v, ok := obj[f.Name]
		if !ok {
			continue
		}
		if written > 0 {
			b.WriteString(", ")
		}
		kb, _ := json.Marshal(f.Name)
		vb, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteString(": ")
		b.Write(vb)
		written++
	}
	b.WriteByte('}')
	return json.RawMessage(b.String()), nil
}

// FormatDuration formats milliseconds as a concise human-readable duration.
func FormatDuration(ms int64) string {
	if ms <= 0 {
		return "0s"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := ms / 1000
	switch {
	case sec < 60:
		if ms%1000 != 0 {
			return fmt.Sprintf("%.1fs", float64(ms)/1000)
		}
		return fmt.Sprintf("%ds", sec)
	case sec < 3600:
		m, s := sec/60, sec%60
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		h, m := sec/3600, (sec%3600)/60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	}
}

func appendUnique(ss []string, v string) []string {
	if v == "" || slices.Contains(ss, v) {
		return ss
	}
	return append(ss, v)
}
