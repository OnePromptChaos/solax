package agy

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Decoder struct {
	Kind           protocol.Kind
	SessionID      string
	Run            string
	NormalizeModel func(raw string) (model, effort string)

	model       string
	effort      string
	title       string
	cmds        []command.Command
	turns       int
	turn        string
	inputs      []queuedInput
	read        bool
	interrupted bool
	cumUsage    usageCounts

	started map[int]bool
	texts   map[int]string
	steps   map[int]toolStep
}

type queuedInput struct {
	id, text string
}

// toolStep collects what the step updates of one tool report.
type toolStep struct {
	name     string
	input    json.RawMessage
	output   string
	subagent bool
}

type usageCounts struct {
	InputTokens     int64 `json:"input_tokens"`
	OutputTokens    int64 `json:"output_tokens"`
	ThinkingTokens  int64 `json:"thinking_tokens"`
	CacheReadTokens int64 `json:"cache_read_tokens"`
	TotalTokens     int64 `json:"total_tokens"`
}

func NewDecoder() *Decoder {
	return &Decoder{
		Kind:    protocol.KindAgy,
		cmds:    command.Merge(builtinCommands, terminalCommands),
		started: map[int]bool{},
		texts:   map[int]string{},
		steps:   map[int]toolStep{},
	}
}

func (d *Decoder) Commands() []command.Command { return slices.Clone(d.cmds) }

func (d *Decoder) Model() string { return d.model }

// NoteTitle records a normalized session title and returns a session_info_update when it changes.
func (d *Decoder) NoteTitle(raw string) (protocol.Event, bool) {
	title := agent.NormalizeTitle(raw)
	if title == "" || strings.EqualFold(title, "(untitled)") || title == d.title {
		return protocol.Event{}, false
	}
	d.title = title
	return agent.SessionTitle(title)
}

// ResetTitle clears the last observed session title after a session reset.
func (d *Decoder) ResetTitle() { d.title = "" }

func (d *Decoder) NoteInput(id, text string) {
	d.inputs = append(d.inputs, queuedInput{id: id, text: text})
}

func (d *Decoder) Interrupted() { d.interrupted = true }

func (d *Decoder) Busy() bool { return d.turn != "" || len(d.inputs) > 0 }

func (d *Decoder) TurnID() string { return d.turn }

func (d *Decoder) AbortTurn(reason string) []protocol.Event {
	var out []protocol.Event
	if d.turn == "" && len(d.inputs) > 0 {
		out = append(out, d.takeInput("")...)
		out = append(out, d.open()...)
	}
	if d.turn == "" {
		d.interrupted = false
		return out
	}
	out = append(out, d.cancelOpenSteps()...)
	end := protocol.Failed(reason, nil)
	if d.interrupted {
		end = protocol.Cancelled(nil)
	}
	out = append(out, d.event(end))
	d.resetTurn()
	return out
}

func (d *Decoder) ResetProcess() {
	d.inputs = nil
	d.cumUsage = usageCounts{}
	d.resetTurn()
}

func (d *Decoder) resetTurn() {
	d.turn = ""
	d.interrupted = false
	d.read = false
	clear(d.started)
	clear(d.texts)
	clear(d.steps)
}

type record struct {
	Event          string       `json:"event"`
	ConversationID string       `json:"conversation_id"`
	Title          string       `json:"title"`
	SessionInfo    *sessionInfo `json:"session_info"`
	Init           *initInfo    `json:"init"`
	StepUpdate     *stepUpdate  `json:"step_update"`
	Result         *resultInfo  `json:"result"`
}

type sessionInfo struct {
	Title string `json:"title"`
}

type initInfo struct {
	Cwd            string   `json:"cwd"`
	Model          string   `json:"model"`
	Title          string   `json:"title"`
	Agent          string   `json:"agent"`
	Tools          []string `json:"tools"`
	PermissionMode string   `json:"permission_mode"`
}

type stepUpdate struct {
	ConversationID string          `json:"conversation_id"`
	StepIndex      int             `json:"step_index"`
	State          string          `json:"state"`
	StepType       string          `json:"step_type"`
	ToolName       string          `json:"tool_name"`
	TextDelta      string          `json:"text_delta"`
	Usage          *usageCounts    `json:"usage"`
	ToolInfo       *toolInfo       `json:"tool_info"`
	SubagentInfo   json.RawMessage `json:"subagent_info"`
}

type toolInfo struct {
	Name       string          `json:"name"`
	Parameters json.RawMessage `json:"parameters"`
	Output     string          `json:"output"`
	Error      *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type resultInfo struct {
	ConversationID string       `json:"conversation_id"`
	Status         string       `json:"status"`
	Title          string       `json:"title"`
	Response       string       `json:"response"`
	Error          string       `json:"error"`
	NumTurns       int          `json:"num_turns"`
	Usage          *usageCounts `json:"usage"`
}

func (d *Decoder) Decode(rec []byte) ([]protocol.Event, error) {
	var r record
	if err := json.Unmarshal(rec, &r); err != nil {
		return nil, fmt.Errorf("agy: decode: %w", err)
	}
	switch r.Event {
	case "init":
		return d.decodeInit(r), nil
	case "step_update":
		if r.StepUpdate == nil {
			return nil, nil
		}
		return d.decodeStep(*r.StepUpdate), nil
	case "result":
		if r.Result == nil {
			return nil, nil
		}
		return d.decodeResult(*r.Result), nil
	case "session_info_update", "title_update":
		out := d.updateSession(r.ConversationID, "")
		title := r.Title
		if title == "" && r.SessionInfo != nil {
			title = r.SessionInfo.Title
		}
		if ev, ok := d.NoteTitle(title); ok {
			out = append(out, ev)
		}
		return out, nil
	}
	return nil, nil
}

func (d *Decoder) event(u acp.SessionUpdate) protocol.Event { return protocol.NewEvent(d.turn, u) }

func (d *Decoder) ref() protocol.SessionRef {
	return protocol.SessionRef{Kind: d.Kind, NativeID: d.SessionID}
}

func (d *Decoder) updateSession(convID, model string) []protocol.Event {
	var effort string
	normalized := false
	if model != "" && d.NormalizeModel != nil {
		model, effort = d.NormalizeModel(model)
		normalized = true
	}
	changed := false
	if convID != "" && convID != d.SessionID {
		d.SessionID = convID
		changed = true
	}
	if model != "" && model != d.model {
		d.model = model
		changed = true
	}
	if normalized && effort != d.effort {
		d.effort = effort
		changed = true
	}
	if !changed {
		return nil
	}
	if d.effort != "" {
		ref := d.ref()
		evs := []protocol.Event{protocol.NewEvent("", protocol.Lifecycle{Kind: protocol.LifecycleUpdated, Ref: &ref}.Update())}
		return append(evs, protocol.NewEvent("", protocol.ConfigOptionUpdate(d.model, d.effort)))
	}
	return agent.SessionUpdated(d.ref(), d.model)
}

func (d *Decoder) decodeInit(r record) []protocol.Event {
	model, title := "", r.Title
	if r.Init != nil {
		model = r.Init.Model
		if title == "" {
			title = r.Init.Title
		}
	}
	out := d.updateSession(r.ConversationID, model)
	if ev, ok := d.NoteTitle(title); ok {
		out = append(out, ev)
	}
	return out
}

func (d *Decoder) open() []protocol.Event {
	if d.turn != "" {
		return nil
	}
	d.turns++
	d.turn = agent.RunScoped(d.Run, fmt.Sprintf("turn-%d", d.turns))
	cause := protocol.CauseAuto
	if d.read {
		cause = protocol.CauseInput
	}
	d.read = false
	return []protocol.Event{d.event(protocol.Running(cause))}
}

// takeInput reports the next queued input as the message of the user.
func (d *Decoder) takeInput(turnID string) []protocol.Event {
	if len(d.inputs) == 0 {
		return nil
	}
	in := d.inputs[0]
	d.inputs = d.inputs[1:]
	d.read = true
	return []protocol.Event{protocol.NewEvent(turnID, protocol.UserMessage(in.id, in.text))}
}

func (d *Decoder) stepID(idx int) string {
	return agent.RunScoped(d.Run, fmt.Sprintf("turn-%d:step-%d", d.turns, idx))
}

func (d *Decoder) decodeStep(su stepUpdate) []protocol.Event {
	out := d.updateSession(su.ConversationID, "")
	switch su.StepType {
	case "user_input":
		out = append(out, d.takeInput(d.turn)...)
		return append(out, d.open()...)
	case "agent_response":
		return append(out, d.decodeTextStep(su, replyText)...)
	case "thinking", "thought", "reasoning":
		return append(out, d.decodeTextStep(su, thoughtText)...)
	case "tool", "subagent":
		return append(out, d.decodeToolStep(su)...)
	default:
		if su.ToolInfo != nil || len(su.SubagentInfo) > 0 {
			return append(out, d.decodeToolStep(su)...)
		}
	}
	return out
}

// textUpdates builds the updates of one kind of streamed text.
type textUpdates struct {
	start       func(id string) acp.SessionUpdate
	chunk, done func(id, text string) acp.SessionUpdate
}

var (
	replyText   = textUpdates{protocol.MessageStart, protocol.MessageChunk, protocol.AgentMessage}
	thoughtText = textUpdates{protocol.ThoughtStart, protocol.ThoughtChunk, protocol.AgentThought}
)

func (d *Decoder) decodeTextStep(su stepUpdate, text textUpdates) []protocol.Event {
	out := d.open()
	idx := su.StepIndex
	id := d.stepID(idx)
	d.texts[idx] += su.TextDelta
	switch su.State {
	case "ACTIVE":
		if !d.started[idx] {
			d.started[idx] = true
			out = append(out, d.event(text.start(id)))
		}
		if su.TextDelta != "" {
			out = append(out, d.event(text.chunk(id, su.TextDelta)))
		}
	case "DONE":
		if d.started[idx] && su.TextDelta != "" {
			out = append(out, d.event(text.chunk(id, su.TextDelta)))
		}
		full := strings.TrimSuffix(d.texts[idx], "\n")
		delete(d.texts, idx)
		delete(d.started, idx)
		out = append(out, d.event(text.done(id, full)))
	}
	return out
}

func (d *Decoder) decodeToolStep(su stepUpdate) []protocol.Event {
	out := d.open()
	idx := su.StepIndex
	step := d.steps[idx].with(su)
	switch su.State {
	case "ACTIVE":
		d.steps[idx] = step
		if !d.started[idx] {
			d.started[idx] = true
			out = append(out, d.event(d.toolCall(idx, step, acp.ToolCallStatusInProgress)))
		}
	case "DONE":
		delete(d.steps, idx)
		delete(d.started, idx)
		status := acp.ToolCallStatusCompleted
		if su.ToolInfo != nil && su.ToolInfo.Error != nil {
			status = acp.ToolCallStatusFailed
		}
		out = append(out, d.event(d.toolCall(idx, step, status)))
	}
	return out
}

func (s toolStep) with(su stepUpdate) toolStep {
	name := su.ToolName
	if name == "" && su.ToolInfo != nil {
		name = su.ToolInfo.Name
	}
	if name == "" && len(su.SubagentInfo) > 0 {
		name = "invoke_subagent"
	}
	if name != "" {
		s.name = name
	}
	s.subagent = s.subagent || len(su.SubagentInfo) > 0
	switch {
	case su.ToolInfo != nil:
		if p := su.ToolInfo.Parameters; len(p) > 0 && string(p) != "null" {
			s.input = p
		}
		output := su.ToolInfo.Output
		if output == "" && su.ToolInfo.Error != nil {
			output = su.ToolInfo.Error.Message
		}
		if output != "" {
			s.output = agent.CapOutput(output)
		}
	case len(su.SubagentInfo) > 0 && len(s.input) == 0:
		s.input = su.SubagentInfo
	}
	return s
}

func (d *Decoder) toolCall(idx int, s toolStep, status acp.ToolCallStatus) acp.SessionUpdate {
	var m protocol.ToolMeta
	if s.subagent {
		m.Class = protocol.ToolSubagent
	}
	call := tools.Call(d.stepID(idx), s.name, s.input, m)
	call.Status = optional.Of(status)
	if s.output != "" {
		call.Content = protocol.ToolOutput(s.output)
	}
	return call
}

// cancelOpenSteps ends the tool steps that are still open when the turn stops.
func (d *Decoder) cancelOpenSteps() []protocol.Event {
	var out []protocol.Event
	for _, idx := range slices.Sorted(maps.Keys(d.steps)) {
		out = append(out, d.event(d.toolCall(idx, d.steps[idx], acp.ToolCallStatusCancelled)))
	}
	return out
}

func (d *Decoder) decodeResult(res resultInfo) []protocol.Event {
	out := d.updateSession(res.ConversationID, "")
	if d.turn == "" {
		out = append(out, d.takeInput("")...)
	}
	out = append(out, d.open()...)
	out = append(out, d.cancelOpenSteps()...)
	var usage *acp.Usage
	if res.Usage != nil {
		usage = d.turnTokens(*res.Usage).Usage()
	}
	var end acp.SessionUpdate
	switch {
	case d.interrupted || res.Status == "INTERRUPTED" || res.Status == "CANCELED":
		end = protocol.Cancelled(usage)
	case res.Status != "SUCCESS":
		msg := res.Error
		if msg == "" {
			msg = strings.TrimSpace(res.Response)
		}
		if msg == "" {
			msg = res.Status
		}
		end = protocol.Failed(msg, usage)
	default:
		end = protocol.EndTurn(strings.TrimSuffix(res.Response, "\n"), usage)
	}
	out = append(out, d.event(end))
	if ev, ok := d.NoteTitle(res.Title); ok {
		out = append(out, ev)
	}
	d.resetTurn()
	return out
}

// turnTokens returns the tokens of the turn: Agy reports the counts of the
// whole process.
func (d *Decoder) turnTokens(cur usageCounts) agent.Tokens {
	t := agent.Tokens{
		Input:     cur.InputTokens - d.cumUsage.InputTokens,
		Output:    cur.OutputTokens - d.cumUsage.OutputTokens,
		CacheRead: cur.CacheReadTokens - d.cumUsage.CacheReadTokens,
	}
	if t.Input < 0 || t.Output < 0 || t.CacheRead < 0 {
		t = agent.Tokens{Input: cur.InputTokens, Output: cur.OutputTokens, CacheRead: cur.CacheReadTokens}
	}
	d.cumUsage = cur
	return t
}
