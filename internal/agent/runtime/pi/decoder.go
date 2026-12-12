package pi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/pkg/protocol"
)

type pendingInput struct {
	id      string
	text    string
	emitted bool
}

type Decoder struct {
	Run        string
	turns      int
	turn       string
	running    bool
	pending    int
	msgs       int
	answer     string
	lastErr    string
	usage      protocol.Usage
	partial    map[string]string
	args       map[string]json.RawMessage
	compact    int
	compacting bool
	inputs     []pendingInput
	lead       leadText
	inline     bool
}

type leadText struct {
	thought agent.InlineThought
	split   bool
	sent    int
}

func NewDecoder() *Decoder {
	return &Decoder{partial: map[string]string{}, args: map[string]json.RawMessage{}}
}

func (d *Decoder) NoteInput() { d.pending++ }

func (d *Decoder) NotePrompt(id, text string) {
	d.inputs = append(d.inputs, pendingInput{id: id, text: text, emitted: true})
}

func (d *Decoder) NotePending(id, text string) {
	d.inputs = append(d.inputs, pendingInput{id: id, text: text})
}

func (d *Decoder) DropInput(id string) {
	for i := len(d.inputs) - 1; i >= 0; i-- {
		if d.inputs[i].id == id {
			d.inputs = append(d.inputs[:i], d.inputs[i+1:]...)
			return
		}
	}
}

func (d *Decoder) Handled() { d.pending = max(d.pending-1, 0) }

func (d *Decoder) Busy() bool { return d.turn != "" }

func (d *Decoder) TurnID() string { return d.turn }

type record struct {
	Type    string   `json:"type"`
	Message *message `json:"message"`
	Event   *struct {
		Type         string `json:"type"`
		ContentIndex int    `json:"contentIndex"`
		Delta        string `json:"delta"`
	} `json:"assistantMessageEvent"`
	ToolCallID    string          `json:"toolCallId"`
	ToolName      string          `json:"toolName"`
	Args          json.RawMessage `json:"args"`
	PartialResult *toolResult     `json:"partialResult"`
	Result        *toolResult     `json:"result"`
	IsError       bool            `json:"isError"`
	Aborted       bool            `json:"aborted"`
	Attempt       int             `json:"attempt"`
	MaxAttempts   int             `json:"maxAttempts"`
	ErrorMessage  string          `json:"errorMessage"`
	Success       bool            `json:"success"`
	FinalError    string          `json:"finalError"`
	Error         string          `json:"error"`
	Reason        string          `json:"reason"`
}

type message struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	Usage        *struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Cost       struct {
			Total float64 `json:"total"`
		} `json:"cost"`
	} `json:"usage"`
}

type toolResult struct {
	Content           json.RawMessage `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
}

func (t *toolResult) exitCode() *int {
	var sc struct {
		ExitCode *int `json:"exit_code"`
	}
	if json.Unmarshal(t.StructuredContent, &sc) != nil {
		return nil
	}
	return sc.ExitCode
}

func (d *Decoder) Decode(rec []byte) ([]protocol.Event, error) {
	var r record
	if err := json.Unmarshal(rec, &r); err != nil {
		return nil, fmt.Errorf("pi: decode: %w", err)
	}
	switch r.Type {
	case "agent_start":
		out := d.open()
		d.running = true
		return out, nil
	case "turn_start":
		d.answer = ""
	case "turn_end":
		d.answer = stepAnswer(r.Message)
	case "message_start":
		if r.Message != nil && r.Message.Role == "assistant" {
			d.msgs++
			d.lead = leadText{}
		}
	case "message_update":
		return d.update(r), nil
	case "message_end":
		return d.messageEnd(r), nil
	case "tool_execution_start":
		out := d.open()
		d.args[r.ToolCallID] = r.Args
		return append(out, agent.ItemStarted(d.turn, protocol.Item{
			ID: r.ToolCallID, Kind: protocol.ItemToolCall, Native: r.ToolName,
			Tool: &protocol.ToolCall{Name: r.ToolName, Class: agent.ClassOf(toolClass, r.ToolName), Input: r.Args},
		})), nil
	case "tool_execution_update":
		return d.toolUpdate(r), nil
	case "tool_execution_end":
		return d.toolEnd(r), nil
	case "compaction_start":
		var out []protocol.Event
		if r.Reason == "threshold" || r.Reason == "overflow" {
			out = d.open()
		}
		d.compact++
		d.compacting = true
		return append(out, agent.ItemStarted(d.turn, protocol.Item{ID: d.compactID(), Kind: protocol.ItemCompaction, Native: "compaction"})), nil
	case "compaction_end":
		if !d.compacting {
			d.compact++
		}
		d.compacting = false
		it := protocol.Item{ID: d.compactID(), Kind: protocol.ItemCompaction, Native: "compaction"}
		switch {
		case r.Aborted:
			it.Status = protocol.StatusInterrupted
		case r.ErrorMessage != "":
			it.Status, it.Text = protocol.StatusFailed, r.ErrorMessage
		}
		return []protocol.Event{agent.ItemCompleted(d.turn, it)}, nil
	case "auto_retry_start":
		return []protocol.Event{agent.Notice(d.turn, "warn", "retry",
			fmt.Sprintf("retry %d/%d: %s", r.Attempt, r.MaxAttempts, r.ErrorMessage))}, nil
	case "auto_retry_end":
		if !r.Success {
			return []protocol.Event{agent.Notice(d.turn, "error", "retry_failed", r.FinalError)}, nil
		}
	case "extension_error":
		return []protocol.Event{agent.Notice(d.turn, "error", "extension_error", r.Error)}, nil
	case "agent_settled":
		return d.settled(r), nil
	}
	return nil, nil
}

func (d *Decoder) open() []protocol.Event {
	if d.turn != "" {
		return nil
	}
	d.turns++
	d.turn = agent.RunScoped(d.Run, fmt.Sprintf("turn-%d", d.turns))
	d.msgs, d.lastErr, d.usage = 0, "", protocol.Usage{}
	cause := protocol.CauseAuto
	if d.pending > 0 {
		cause = protocol.CauseInput
	}
	return []protocol.Event{agent.TurnStarted(d.turn, cause)}
}

func (d *Decoder) blockID(idx int) string { return fmt.Sprintf("%s:m%d:%d", d.turn, d.msgs, idx) }

func (d *Decoder) compactID() string {
	if d.turn == "" {
		return agent.RunScoped(d.Run, fmt.Sprintf("compact-%d", d.compact))
	}
	return fmt.Sprintf("%s:compact-%d", d.turn, d.compact)
}

func (d *Decoder) update(r record) []protocol.Event {
	if r.Event == nil {
		return nil
	}
	out := d.open()
	id := d.blockID(r.Event.ContentIndex)
	switch r.Event.Type {
	case "text_start":
		kind := protocol.ItemAgentMessage
		if r.Event.ContentIndex == 0 && d.inline {
			kind = protocol.ItemReasoning
		}
		out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: id, Kind: kind, Native: "text"}))
	case "thinking_start":
		out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: id, Kind: protocol.ItemReasoning, Native: "thinking"}))
	case "text_delta":
		if r.Event.ContentIndex == 0 {
			return append(out, d.leadDelta(id, r.Event.Delta)...)
		}
		out = append(out, protocol.MessageChunk(d.turn, id, r.Event.Delta))
	case "thinking_delta":
		out = append(out, protocol.ThoughtChunk(d.turn, id, r.Event.Delta))
	}
	return out
}

func (d *Decoder) leadDelta(id, delta string) []protocol.Event {
	l := &d.lead
	l.thought.Write(delta)
	thought, answer, ok := l.thought.Parts()
	if !ok {
		if d.inline {
			return []protocol.Event{protocol.ThoughtChunk(d.turn, id, delta)}
		}
		return []protocol.Event{protocol.MessageChunk(d.turn, id, delta)}
	}
	var out []protocol.Event
	if !l.split {
		l.split, d.inline = true, true
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, Kind: protocol.ItemReasoning, Text: thought, Native: "text"}))
	}
	if len(answer) > l.sent {
		aid := answerID(id)
		if l.sent == 0 {
			out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: aid, Kind: protocol.ItemAgentMessage, Native: "text"}))
		}
		out = append(out, protocol.MessageChunk(d.turn, aid, answer[l.sent:]))
		l.sent = len(answer)
	}
	return out
}

func (d *Decoder) leadDone(id, text string) []protocol.Event {
	thought, answer, ok := agent.SplitThought(text)
	if !ok {
		return []protocol.Event{agent.ItemCompleted(d.turn, protocol.Item{ID: id, Kind: protocol.ItemAgentMessage, Text: text, Native: "text"})}
	}
	var out []protocol.Event
	if !d.lead.split {
		d.inline = true
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, Kind: protocol.ItemReasoning, Text: thought, Native: "text"}))
	}
	if answer != "" || d.lead.sent > 0 {
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: answerID(id), Kind: protocol.ItemAgentMessage, Text: answer, Native: "text"}))
	}
	return out
}

func answerID(id string) string { return id + ":answer" }

func (d *Decoder) messageEnd(r record) []protocol.Event {
	m := r.Message
	if m == nil {
		return nil
	}
	if m.Role == "user" {
		if len(d.inputs) == 0 {
			return nil
		}
		in := d.inputs[0]
		d.inputs = d.inputs[1:]
		if in.emitted {
			return nil
		}
		return []protocol.Event{agent.ItemCompleted(d.turn, protocol.Item{ID: in.id, Kind: protocol.ItemUserMessage, Text: in.text})}
	}
	if m.Role != "assistant" {
		return nil
	}
	out := d.open()
	var blocks []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	}
	_ = json.Unmarshal(m.Content, &blocks)
	for i, b := range blocks {
		switch b.Type {
		case "text":
			if i == 0 {
				out = append(out, d.leadDone(d.blockID(i), b.Text)...)
			} else {
				out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: d.blockID(i), Kind: protocol.ItemAgentMessage, Text: b.Text, Native: "text"}))
			}
		case "thinking":
			out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: d.blockID(i), Kind: protocol.ItemReasoning, Text: b.Thinking, Native: "thinking"}))
		}
	}
	d.lastErr = ""
	if m.StopReason == "error" {
		d.lastErr = m.ErrorMessage
		if d.lastErr == "" {
			d.lastErr = "provider error"
		}
	}
	if u := m.Usage; u != nil && (u.Input|u.Output|u.CacheRead|u.CacheWrite) != 0 {
		d.usage.Input += u.Input
		d.usage.Output += u.Output
		d.usage.CacheRead += u.CacheRead
		d.usage.CacheWrite += u.CacheWrite
		d.usage.CostUSD += u.Cost.Total
		out = append(out, agent.UsageUpdated(d.turn, d.usage))
	}
	return out
}

func (d *Decoder) toolUpdate(r record) []protocol.Event {
	if r.PartialResult == nil {
		return nil
	}
	text := agent.TextOf(r.PartialResult.Content)
	prev := d.partial[r.ToolCallID]
	d.partial[r.ToolCallID] = text
	delta := text
	if strings.HasPrefix(text, prev) {
		delta = text[len(prev):]
	}
	if delta == "" {
		return nil
	}
	return []protocol.Event{protocol.ToolOutputChunk(d.turn, r.ToolCallID, delta)}
}

func (d *Decoder) toolEnd(r record) []protocol.Event {
	delete(d.partial, r.ToolCallID)
	in := r.Args
	if len(in) == 0 {
		in = d.args[r.ToolCallID]
	}
	delete(d.args, r.ToolCallID)
	tc := &protocol.ToolCall{Name: r.ToolName, Class: agent.ClassOf(toolClass, r.ToolName), Input: in}
	if r.Result != nil {
		tc.Output = agent.CapOutput(agent.TextOf(r.Result.Content))
		tc.ExitCode = r.Result.exitCode()
	}
	it := protocol.Item{ID: r.ToolCallID, Kind: protocol.ItemToolCall, Native: r.ToolName, Tool: tc}
	if r.IsError {
		it.Status = protocol.StatusFailed
	}
	return []protocol.Event{agent.ItemCompleted(d.turn, it)}
}

func stepAnswer(m *message) string {
	if m == nil || m.Role != "assistant" || (m.StopReason != "stop" && m.StopReason != "length") {
		return ""
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(m.Content, &blocks) != nil {
		return ""
	}
	var text []string
	for i, b := range blocks {
		switch b.Type {
		case "toolCall":
			return ""
		case "text":
			t := b.Text
			if i == 0 {
				if _, answer, ok := agent.SplitThought(t); ok {
					t = answer
				}
			}
			if t != "" {
				text = append(text, t)
			}
		}
	}
	return strings.Join(text, "\n")
}

func (d *Decoder) settled(r record) []protocol.Event {
	if d.turn == "" {
		return nil
	}
	status, msg := protocol.TurnOK, ""
	switch {
	case r.Aborted:
		status = protocol.TurnInterrupted
	case d.lastErr != "":
		status, msg = protocol.TurnFailed, d.lastErr
	}
	if status == protocol.TurnOK {
		msg = d.answer
	}
	d.pending = max(d.pending-1, 0)
	return []protocol.Event{d.finish(status, msg)}
}

func (d *Decoder) Refused(reason string) []protocol.Event {
	d.pending = max(d.pending-1, 0)
	if d.turn == "" || d.running {
		return nil
	}
	return []protocol.Event{d.finish(protocol.TurnFailed, reason)}
}

func (d *Decoder) finish(status protocol.TurnStatus, msg string) protocol.Event {
	var u *protocol.Usage
	if d.usage != (protocol.Usage{}) {
		cp := d.usage
		u = &cp
	}
	done := agent.TurnCompleted(d.turn, status, msg, u)
	d.turn, d.running, d.answer = "", false, ""
	d.inputs = nil
	clear(d.partial)
	clear(d.args)
	return done
}
