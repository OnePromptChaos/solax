package agy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Decoder struct {
	Kind      protocol.Kind
	SessionID string
	Run       string

	model       string
	cmds        []command.Command
	turns       int
	turn        string
	inputs      []queuedInput
	read        bool
	interrupted bool
	cumUsage    usageCounts

	started map[int]bool
	texts   map[int]string
	tools   map[int]*protocol.ToolCall
}

type queuedInput struct {
	id, text string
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
		tools:   map[int]*protocol.ToolCall{},
	}
}

func (d *Decoder) Commands() []command.Command { return slices.Clone(d.cmds) }

func (d *Decoder) Model() string { return d.model }

func (d *Decoder) NoteInput(id, text string) {
	d.inputs = append(d.inputs, queuedInput{id: id, text: text})
}

func (d *Decoder) Interrupted() { d.interrupted = true }

func (d *Decoder) Busy() bool { return d.turn != "" || len(d.inputs) > 0 }

func (d *Decoder) TurnID() string { return d.turn }

func (d *Decoder) AbortTurn(reason string) []protocol.Event {
	var out []protocol.Event
	if d.turn == "" && len(d.inputs) > 0 {
		in := d.inputs[0]
		d.inputs = d.inputs[1:]
		d.read = true
		out = append(out, agent.ItemCompleted("", protocol.Item{ID: in.id, Kind: protocol.ItemUserMessage, Text: in.text}))
		out = append(out, d.open()...)
	}
	if d.turn == "" {
		d.interrupted = false
		return out
	}
	for idx, call := range d.tools {
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{
			ID: d.stepID(idx), Kind: protocol.ItemToolCall, Status: protocol.StatusInterrupted, Tool: call,
		}))
	}
	status := protocol.TurnFailed
	if d.interrupted {
		status = protocol.TurnInterrupted
		reason = ""
	}
	out = append(out, agent.TurnCompleted(d.turn, status, reason, nil))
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
	clear(d.tools)
}

type record struct {
	Event          string      `json:"event"`
	ConversationID string      `json:"conversation_id"`
	Init           *initInfo   `json:"init"`
	StepUpdate     *stepUpdate `json:"step_update"`
	Result         *resultInfo `json:"result"`
}

type initInfo struct {
	Cwd            string   `json:"cwd"`
	Model          string   `json:"model"`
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
	}
	return nil, nil
}

func (d *Decoder) ref() protocol.SessionRef {
	return protocol.SessionRef{Kind: d.Kind, NativeID: d.SessionID}
}

func (d *Decoder) updateSession(convID, model string) []protocol.Event {
	changed := false
	if convID != "" && convID != d.SessionID {
		d.SessionID = convID
		changed = true
	}
	if model != "" && model != d.model {
		d.model = model
		changed = true
	}
	if !changed {
		return nil
	}
	return []protocol.Event{agent.SessionUpdated(d.ref(), d.model, d.Commands())}
}

func (d *Decoder) decodeInit(r record) []protocol.Event {
	model := ""
	if r.Init != nil {
		model = r.Init.Model
	}
	return d.updateSession(r.ConversationID, model)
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
	return []protocol.Event{agent.TurnStarted(d.turn, cause)}
}

func (d *Decoder) stepID(idx int) string {
	return agent.RunScoped(d.Run, fmt.Sprintf("turn-%d:step-%d", d.turns, idx))
}

func (d *Decoder) decodeStep(su stepUpdate) []protocol.Event {
	out := d.updateSession(su.ConversationID, "")
	switch su.StepType {
	case "user_input":
		if len(d.inputs) > 0 {
			in := d.inputs[0]
			d.inputs = d.inputs[1:]
			d.read = true
			out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: in.id, Kind: protocol.ItemUserMessage, Text: in.text}))
		}
		out = append(out, d.open()...)
		return out
	case "agent_response":
		return append(out, d.decodeTextStep(su, protocol.ItemAgentMessage, protocol.MessageChunk)...)
	case "thinking", "thought", "reasoning":
		return append(out, d.decodeTextStep(su, protocol.ItemReasoning, protocol.ThoughtChunk)...)
	case "tool", "subagent":
		return append(out, d.decodeToolStep(su)...)
	default:
		if su.ToolInfo != nil || len(su.SubagentInfo) > 0 {
			return append(out, d.decodeToolStep(su)...)
		}
	}
	return out
}

func (d *Decoder) decodeTextStep(su stepUpdate, kind protocol.ItemKind, chunk func(string, string, string) protocol.Event) []protocol.Event {
	out := d.open()
	id := d.stepID(su.StepIndex)
	d.texts[su.StepIndex] += su.TextDelta
	switch su.State {
	case "ACTIVE":
		if !d.started[su.StepIndex] {
			d.started[su.StepIndex] = true
			out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: id, Kind: kind, Native: su.StepType}))
		}
		if su.TextDelta != "" {
			out = append(out, chunk(d.turn, id, su.TextDelta))
		}
	case "DONE":
		if d.started[su.StepIndex] && su.TextDelta != "" {
			out = append(out, chunk(d.turn, id, su.TextDelta))
		}
		text := strings.TrimSuffix(d.texts[su.StepIndex], "\n")
		delete(d.texts, su.StepIndex)
		delete(d.started, su.StepIndex)
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, Kind: kind, Text: text, Native: su.StepType}))
	}
	return out
}

func (d *Decoder) decodeToolStep(su stepUpdate) []protocol.Event {
	out := d.open()
	id := d.stepID(su.StepIndex)
	call := d.buildToolCall(su)
	switch su.State {
	case "ACTIVE":
		d.tools[su.StepIndex] = call
		if !d.started[su.StepIndex] {
			d.started[su.StepIndex] = true
			out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: id, Kind: protocol.ItemToolCall, Tool: call, Native: su.StepType}))
		}
	case "DONE":
		delete(d.tools, su.StepIndex)
		delete(d.started, su.StepIndex)
		status := protocol.StatusCompleted
		if su.ToolInfo != nil && su.ToolInfo.Error != nil {
			status = protocol.StatusFailed
		}
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, Kind: protocol.ItemToolCall, Status: status, Tool: call, Native: su.StepType}))
	}
	return out
}

func (d *Decoder) buildToolCall(su stepUpdate) *protocol.ToolCall {
	var call protocol.ToolCall
	if prev, ok := d.tools[su.StepIndex]; ok && prev != nil {
		call = *prev
	}
	name := su.ToolName
	if name == "" && su.ToolInfo != nil {
		name = su.ToolInfo.Name
	}
	if name == "" && len(su.SubagentInfo) > 0 {
		name = "invoke_subagent"
	}
	if name != "" {
		call.Name = name
		call.Class = agent.ClassOf(toolClass, name)
	}
	if len(su.SubagentInfo) > 0 && call.Class == "" {
		call.Class = protocol.ToolSubagent
	}
	if call.Class == "" {
		call.Class = protocol.ToolOther
	}
	if su.ToolInfo != nil {
		if len(su.ToolInfo.Parameters) > 0 && string(su.ToolInfo.Parameters) != "null" {
			call.Input = su.ToolInfo.Parameters
		}
		output := su.ToolInfo.Output
		if output == "" && su.ToolInfo.Error != nil {
			output = su.ToolInfo.Error.Message
		}
		if output != "" {
			call.Output = agent.CapOutput(output)
		}
	} else if len(su.SubagentInfo) > 0 && len(call.Input) == 0 {
		call.Input = su.SubagentInfo
	}
	return &call
}

func (d *Decoder) decodeResult(res resultInfo) []protocol.Event {
	out := d.updateSession(res.ConversationID, "")
	if len(d.inputs) > 0 && d.turn == "" {
		in := d.inputs[0]
		d.inputs = d.inputs[1:]
		d.read = true
		out = append(out, agent.ItemCompleted("", protocol.Item{ID: in.id, Kind: protocol.ItemUserMessage, Text: in.text}))
	}
	out = append(out, d.open()...)
	for idx, call := range d.tools {
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{
			ID: d.stepID(idx), Kind: protocol.ItemToolCall, Status: protocol.StatusInterrupted, Tool: call,
		}))
	}
	var u *protocol.Usage
	if res.Usage != nil {
		u = d.turnUsage(*res.Usage)
		out = append(out, agent.UsageUpdated(d.turn, *u))
	}
	status := protocol.TurnOK
	msg := ""
	switch {
	case d.interrupted || res.Status == "INTERRUPTED" || res.Status == "CANCELED":
		status = protocol.TurnInterrupted
	case res.Status != "SUCCESS":
		status = protocol.TurnFailed
		msg = res.Error
		if msg == "" {
			msg = strings.TrimSpace(res.Response)
		}
		if msg == "" {
			msg = res.Status
		}
	default:
		msg = strings.TrimSuffix(res.Response, "\n")
	}
	out = append(out, agent.TurnCompleted(d.turn, status, msg, u))
	d.resetTurn()
	return out
}

func (d *Decoder) turnUsage(cur usageCounts) *protocol.Usage {
	inTok := cur.InputTokens - d.cumUsage.InputTokens
	outTok := cur.OutputTokens - d.cumUsage.OutputTokens
	cacheTok := cur.CacheReadTokens - d.cumUsage.CacheReadTokens
	if inTok < 0 || outTok < 0 || cacheTok < 0 {
		inTok, outTok, cacheTok = cur.InputTokens, cur.OutputTokens, cur.CacheReadTokens
	}
	d.cumUsage = cur
	return &protocol.Usage{
		Input:     inTok,
		Output:    outTok,
		CacheRead: cacheTok,
	}
}
