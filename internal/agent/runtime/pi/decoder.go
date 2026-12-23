package pi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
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
	title      string
	running    bool
	pending    int
	msgs       int
	answer     string
	lastErr    string
	tokens     agent.Tokens
	partial    map[string]string
	args       map[string]json.RawMessage
	ended      map[int]endedBlock
	blocks     map[int]*textBlock
	compact    int
	compacting bool
	inputs     []pendingInput
	closeOnly  bool
}

type streamMode uint8

const (
	streamPending streamMode = iota
	streamMessage
	streamThought
)

type textBlock struct {
	thought agent.InlineThought
	mode    streamMode
	opened  bool
	split   bool
	tSent   int
	aSent   int
}

type endedBlock struct {
	kind string
	text string
}

func NewDecoder() *Decoder {
	return &Decoder{
		partial: map[string]string{},
		args:    map[string]json.RawMessage{},
		ended:   map[int]endedBlock{},
		blocks:  map[int]*textBlock{},
	}
}

// ResetInline clears the per-model close-only </think> heuristic (for example
// after a model switch or /new session reset).
func (d *Decoder) ResetInline() { d.closeOnly = false }

// NoteTitle records a normalized session title and returns a session_info_update when it changes.
func (d *Decoder) NoteTitle(raw string) (protocol.Event, bool) {
	title := agent.NormalizeTitle(raw)
	if title == "" || title == d.title {
		return protocol.Event{}, false
	}
	d.title = title
	return agent.SessionTitle(title)
}

// ResetTitle clears the last observed session title after a session reset.
func (d *Decoder) ResetTitle() { d.title = "" }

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
	Name    string   `json:"name"`
	Message *message `json:"message"`
	Event   *struct {
		Type         string  `json:"type"`
		ContentIndex int     `json:"contentIndex"`
		Delta        string  `json:"delta"`
		Content      *string `json:"content"`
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
	} `json:"usage"`
}

type toolResult struct {
	Content           json.RawMessage `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
}

type exitStatus struct {
	ExitCode *int `json:"exit_code"`
}

func (t *toolResult) exitCode() *int {
	var sc exitStatus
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
			clear(d.blocks)
			clear(d.ended)
		}
	case "message_update":
		return d.update(r), nil
	case "message_end":
		return d.messageEnd(r), nil
	case "tool_execution_start":
		out := d.open()
		d.args[r.ToolCallID] = r.Args
		call := tools.Call(r.ToolCallID, r.ToolName, r.Args, protocol.ToolMeta{})
		return append(out, d.event(call)), nil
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
		return append(out, d.event(protocol.Compaction(d.compactID(), acp.CompactionStatusInProgress, ""))), nil
	case "compaction_end":
		if !d.compacting {
			d.compact++
		}
		d.compacting = false
		status := acp.CompactionStatusCompleted
		switch {
		case r.Aborted:
			status = acp.CompactionStatusCancelled
		case r.ErrorMessage != "":
			status = acp.CompactionStatusFailed
		}
		return []protocol.Event{d.event(protocol.Compaction(d.compactID(), status, r.ErrorMessage))}, nil
	case "auto_retry_start":
		msg := fmt.Sprintf("retry %d/%d: %s", r.Attempt, r.MaxAttempts, r.ErrorMessage)
		return []protocol.Event{d.event(protocol.Notice(acp.NoticeSeverityWarning, "retry", msg))}, nil
	case "auto_retry_end":
		if !r.Success {
			return []protocol.Event{d.event(protocol.Notice(acp.NoticeSeverityError, "retry_failed", r.FinalError))}, nil
		}
	case "extension_error":
		return []protocol.Event{d.event(protocol.Notice(acp.NoticeSeverityError, "extension_error", r.Error))}, nil
	case "session_info_changed":
		if ev, ok := d.NoteTitle(r.Name); ok {
			return []protocol.Event{ev}, nil
		}
		return nil, nil
	case "agent_settled":
		return d.settled(r), nil
	}
	return nil, nil
}

func (d *Decoder) event(u acp.SessionUpdate) protocol.Event { return protocol.NewEvent(d.turn, u) }

func (d *Decoder) open() []protocol.Event {
	if d.turn != "" {
		return nil
	}
	d.turns++
	d.turn = agent.RunScoped(d.Run, fmt.Sprintf("turn-%d", d.turns))
	d.msgs, d.lastErr, d.tokens = 0, "", agent.Tokens{}
	cause := protocol.CauseAuto
	if d.pending > 0 {
		cause = protocol.CauseInput
	}
	return []protocol.Event{d.event(protocol.Running(cause))}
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
		b := d.textBlock(r.Event.ContentIndex)
		if r.Event.ContentIndex == 0 && d.closeOnly {
			b.mode = streamThought
			out = append(out, d.event(protocol.ThoughtStart(id)))
		}
	case "thinking_start":
		out = append(out, d.event(protocol.ThoughtStart(id)))
	case "text_delta":
		return append(out, d.textDelta(r.Event.ContentIndex, id, r.Event.Delta)...)
	case "thinking_delta":
		out = append(out, d.event(protocol.ThoughtChunk(id, r.Event.Delta)))
	case "text_end":
		if r.Event.Content == nil {
			break
		}
		d.ended[r.Event.ContentIndex] = endedBlock{kind: "text", text: *r.Event.Content}
		return append(out, d.textDone(r.Event.ContentIndex, id, *r.Event.Content)...)
	case "thinking_end":
		if r.Event.Content == nil {
			break
		}
		d.ended[r.Event.ContentIndex] = endedBlock{kind: "thinking", text: *r.Event.Content}
		out = append(out, d.event(protocol.AgentThought(id, *r.Event.Content)))
	}
	return out
}

func (d *Decoder) textBlock(idx int) *textBlock {
	b := d.blocks[idx]
	if b == nil {
		b = &textBlock{}
		d.blocks[idx] = b
	}
	return b
}

func (d *Decoder) textDelta(idx int, id, delta string) []protocol.Event {
	b := d.textBlock(idx)
	b.thought.Write(delta)
	open := b.thought.OpenState()
	if open == agent.ThoughtOpenYes {
		b.opened = true
	}
	thought, answer, closed := b.thought.Parts()
	if !closed || (idx != 0 && !b.opened) {
		var out []protocol.Event
		switch b.mode {
		case streamPending:
			switch open {
			case agent.ThoughtOpenPending:
				return nil
			case agent.ThoughtOpenYes:
				b.mode = streamThought
				out = append(out, d.event(protocol.ThoughtStart(id)))
			default:
				b.mode = streamMessage
				out = append(out, d.event(protocol.MessageStart(id)))
				if full := b.thought.Text(); full != "" {
					out = append(out, d.event(protocol.MessageChunk(id, full)))
				}
				return out
			}
		case streamMessage:
			return []protocol.Event{d.event(protocol.MessageChunk(id, delta))}
		}
		if safe := b.thought.StreamThought(); len(safe) > b.tSent {
			out = append(out, d.event(protocol.ThoughtChunk(id, safe[b.tSent:])))
			b.tSent = len(safe)
		}
		return out
	}
	var out []protocol.Event
	if !b.split {
		b.split = true
		if !b.opened && idx == 0 {
			d.closeOnly = true
		}
		if b.mode == streamMessage {
			out = append(out, d.event(protocol.ClearAgentMessage(id)))
		}
		out = append(out, d.event(protocol.AgentThought(id, thought)))
	}
	if len(answer) > b.aSent {
		aid := answerID(id)
		if b.aSent == 0 {
			out = append(out, d.event(protocol.MessageStart(aid)))
		}
		out = append(out, d.event(protocol.MessageChunk(aid, answer[b.aSent:])))
		b.aSent = len(answer)
	}
	return out
}

func (d *Decoder) textDone(idx int, id, text string) []protocol.Event {
	b := d.blocks[idx]
	var (
		thought, answer string
		ok              bool
	)
	if idx == 0 {
		thought, answer, ok = agent.SplitThought(text)
	} else {
		thought, answer, ok = agent.SplitExplicitThought(text)
	}
	var out []protocol.Event
	if !ok {
		if b != nil && b.mode == streamThought {
			out = append(out, d.event(protocol.ClearAgentThought(id)))
		}
		return append(out, d.event(protocol.AgentMessage(id, text)))
	}
	alreadySplit := b != nil && b.split
	if !alreadySplit {
		if b != nil {
			b.split = true
			if b.mode == streamMessage {
				out = append(out, d.event(protocol.ClearAgentMessage(id)))
			}
		}
		if idx == 0 && !strings.HasPrefix(strings.TrimLeft(text, " \t\r\n"), "<think>") {
			d.closeOnly = true
		}
		out = append(out, d.event(protocol.AgentThought(id, thought)))
	}
	if answer != "" || (b != nil && b.aSent > 0) {
		out = append(out, d.event(protocol.AgentMessage(answerID(id), answer)))
	}
	return out
}

func answerID(id string) string { return id + ":answer" }

type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Thinking string `json:"thinking"`
}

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
		return []protocol.Event{d.event(protocol.UserMessage(in.id, in.text))}
	}
	if m.Role != "assistant" {
		return nil
	}
	out := d.open()
	var blocks []contentBlock
	_ = json.Unmarshal(m.Content, &blocks)
	for i, b := range blocks {
		switch b.Type {
		case "text":
			if d.ended[i] == (endedBlock{kind: "text", text: b.Text}) {
				continue
			}
			out = append(out, d.textDone(i, d.blockID(i), b.Text)...)
		case "thinking":
			if d.ended[i] == (endedBlock{kind: "thinking", text: b.Thinking}) {
				continue
			}
			out = append(out, d.event(protocol.AgentThought(d.blockID(i), b.Thinking)))
		}
	}
	clear(d.ended)
	d.lastErr = ""
	if m.StopReason == "error" {
		d.lastErr = m.ErrorMessage
		if d.lastErr == "" {
			d.lastErr = "provider error"
		}
	}
	if u := m.Usage; u != nil {
		d.tokens.Add(agent.Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite})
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
	return []protocol.Event{d.event(protocol.ToolOutputChunk(r.ToolCallID, delta))}
}

func (d *Decoder) toolEnd(r record) []protocol.Event {
	delete(d.partial, r.ToolCallID)
	in := r.Args
	if len(in) == 0 {
		in = d.args[r.ToolCallID]
	}
	delete(d.args, r.ToolCallID)
	var m protocol.ToolMeta
	var output string
	if r.Result != nil {
		output = agent.CapOutput(agent.TextOf(r.Result.Content))
		m.ExitCode = r.Result.exitCode()
	}
	call := tools.Call(r.ToolCallID, r.ToolName, in, m)
	call.Status = optional.Of(acp.ToolCallStatusCompleted)
	if r.IsError {
		call.Status = optional.Of(acp.ToolCallStatusFailed)
	}
	if output != "" {
		call.Content = protocol.ToolOutput(output)
	}
	return []protocol.Event{d.event(call)}
}

func stepAnswer(m *message) string {
	if m == nil || m.Role != "assistant" || (m.StopReason != "stop" && m.StopReason != "length") {
		return ""
	}
	var blocks []contentBlock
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
			} else if _, answer, ok := agent.SplitExplicitThought(t); ok {
				t = answer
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
	d.pending = max(d.pending-1, 0)
	usage := d.tokens.Usage()
	end := protocol.EndTurn(d.answer, usage)
	switch {
	case r.Aborted:
		end = protocol.Cancelled(usage)
	case d.lastErr != "":
		end = protocol.Failed(d.lastErr, usage)
	}
	return []protocol.Event{d.finish(end)}
}

func (d *Decoder) Refused(reason string) []protocol.Event {
	d.pending = max(d.pending-1, 0)
	if d.turn == "" || d.running {
		return nil
	}
	return []protocol.Event{d.finish(protocol.Failed(reason, d.tokens.Usage()))}
}

func (d *Decoder) finish(end acp.SessionUpdate) protocol.Event {
	done := d.event(end)
	d.turn, d.running, d.answer = "", false, ""
	d.inputs = nil
	clear(d.partial)
	clear(d.args)
	clear(d.ended)
	clear(d.blocks)
	return done
}
