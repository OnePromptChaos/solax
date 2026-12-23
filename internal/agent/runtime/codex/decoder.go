package codex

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
	turnID string
	answer string
	title  string
	tokens agent.Tokens
	inputs []pendingInput
}

func NewDecoder() *Decoder { return &Decoder{} }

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

func (d *Decoder) NotePrompt(id, text string) {
	d.inputs = append(d.inputs, pendingInput{id: id, text: text, emitted: true})
}

func (d *Decoder) NoteSteer(id, text string) {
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

type envelope struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (d *Decoder) Decode(rec []byte) ([]protocol.Event, error) {
	var e envelope
	if err := json.Unmarshal(rec, &e); err != nil {
		return nil, fmt.Errorf("codex: decode: %w", err)
	}
	if e.Method == "" {
		return nil, nil
	}
	return d.Notification(e.Method, e.Params)
}

type params struct {
	TurnID     string          `json:"turnId"`
	ItemID     string          `json:"itemId"`
	Delta      string          `json:"delta"`
	ThreadName string          `json:"threadName"`
	Thread     *threadInfo     `json:"thread"`
	Turn       *turn           `json:"turn"`
	Item       json.RawMessage `json:"item"`
	TokenUsage *struct {
		Total tokenCount `json:"total"`
	} `json:"tokenUsage"`
	Error     *turnError `json:"error"`
	WillRetry bool       `json:"willRetry"`
}

type threadInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type turn struct {
	Items  []answerItem `json:"items"`
	ID     string       `json:"id"`
	Status string       `json:"status"`
	Error  *turnError   `json:"error"`
}

type turnError struct {
	Message string `json:"message"`
}

type tokenCount struct {
	InputTokens       int64 `json:"inputTokens"`
	CachedInputTokens int64 `json:"cachedInputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
}

func (d *Decoder) Notification(method string, raw json.RawMessage) ([]protocol.Event, error) {
	var p params
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("codex: %s: %w", method, err)
		}
	}
	switch method {
	case "turn/started":
		if p.Turn == nil {
			return nil, nil
		}
		d.turnID, d.answer, d.tokens = p.Turn.ID, "", agent.Tokens{}
		return []protocol.Event{protocol.NewEvent(p.Turn.ID, protocol.Running(protocol.CauseInput))}, nil
	case "turn/completed":
		if p.Turn == nil {
			return nil, nil
		}
		d.inputs = nil
		return []protocol.Event{protocol.NewEvent(p.Turn.ID, d.end(*p.Turn))}, nil
	case "item/started", "item/completed":
		var native item
		if json.Unmarshal(p.Item, &native) != nil || native.ID == "" {
			return nil, nil
		}
		done := method == "item/completed"
		if native.Type == "userMessage" {
			if !done || len(d.inputs) == 0 {
				return nil, nil
			}
			in := d.inputs[0]
			d.inputs = d.inputs[1:]
			if in.emitted {
				return nil, nil
			}
			return []protocol.Event{protocol.NewEvent(p.TurnID, protocol.UserMessage(in.id, in.text))}, nil
		}
		if p.TurnID == d.turnID {
			d.answer = ""
			if done {
				d.answer = native.answer()
			}
		}
		u, ok := update(native, done)
		if !ok {
			return nil, nil
		}
		return []protocol.Event{protocol.NewEvent(p.TurnID, u)}, nil
	case "item/agentMessage/delta":
		return []protocol.Event{protocol.NewEvent(p.TurnID, protocol.MessageChunk(p.ItemID, p.Delta))}, nil
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		return []protocol.Event{protocol.NewEvent(p.TurnID, protocol.ThoughtChunk(p.ItemID, p.Delta))}, nil
	case "item/commandExecution/outputDelta":
		return []protocol.Event{protocol.NewEvent(p.TurnID, protocol.ToolOutputChunk(p.ItemID, p.Delta))}, nil
	case "thread/name/updated":
		if ev, ok := d.NoteTitle(p.ThreadName); ok {
			return []protocol.Event{ev}, nil
		}
		return nil, nil
	case "thread/started":
		if p.Thread != nil {
			if ev, ok := d.NoteTitle(p.Thread.Name); ok {
				return []protocol.Event{ev}, nil
			}
		}
		return nil, nil
	case "thread/tokenUsage/updated":
		if p.TokenUsage != nil {
			t := p.TokenUsage.Total
			d.tokens = agent.Tokens{Input: t.InputTokens - t.CachedInputTokens, Output: t.OutputTokens, CacheRead: t.CachedInputTokens}
		}
		return nil, nil
	case "error":
		if p.Error == nil {
			return nil, nil
		}
		severity, code := acp.NoticeSeverityError, "error"
		if p.WillRetry {
			severity, code = acp.NoticeSeverityWarning, "retry"
		}
		return []protocol.Event{protocol.NewEvent(p.TurnID, protocol.Notice(severity, code, p.Error.Message))}, nil
	}
	return nil, nil
}

func (d *Decoder) end(t turn) acp.SessionUpdate {
	usage := d.tokens.Usage()
	switch t.Status {
	case "interrupted":
		return protocol.Cancelled(usage)
	case "failed":
		msg := "turn failed"
		if t.Error != nil && t.Error.Message != "" {
			msg = t.Error.Message
		}
		return protocol.Failed(msg, usage)
	}
	answer := ""
	if t.ID == d.turnID {
		answer = d.answer
	}
	if n := len(t.Items); n > 0 {
		answer = t.Items[n-1].answer()
	}
	return protocol.EndTurn(answer, usage)
}

type answerItem struct {
	Type  string `json:"type"`
	Phase string `json:"phase"`
	Text  string `json:"text"`
}

func (it answerItem) answer() string {
	if it.Type == "agentMessage" && (it.Phase == "final_answer" || it.Phase == "") {
		return it.Text
	}
	return ""
}

type item struct {
	answerItem
	ID               string          `json:"id"`
	Status           string          `json:"status"`
	Summary          []string        `json:"summary"`
	Content          json.RawMessage `json:"content"`
	Command          string          `json:"command"`
	Cwd              string          `json:"cwd"`
	AggregatedOutput *string         `json:"aggregatedOutput"`
	ExitCode         *int            `json:"exitCode"`
	Changes          []struct {
		Path string          `json:"path"`
		Kind json.RawMessage `json:"kind"`
		Diff string          `json:"diff"`
	} `json:"changes"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Result    json.RawMessage `json:"result"`
	Error     json.RawMessage `json:"error"`
	Query     string          `json:"query"`
}

// update maps a native item to an ACP update. done tells whether the item
// completed or only started.
func update(it item, done bool) (acp.SessionUpdate, bool) {
	switch it.Type {
	case "agentMessage":
		if !done {
			return protocol.MessageStart(it.ID), true
		}
		return protocol.AgentMessage(it.ID, it.Text), true
	case "reasoning":
		if !done {
			return protocol.ThoughtStart(it.ID), true
		}
		text := strings.Join(it.Summary, "\n")
		if text == "" {
			text = agent.TextOf(it.Content)
		}
		return protocol.AgentThought(it.ID, text), true
	case "plan":
		if !done {
			return nil, false
		}
		return protocol.Plan(it.ID, it.Text), true
	case "contextCompaction":
		return protocol.Compaction(it.ID, compactionStatus(it.Status, done), ""), true
	}
	if _, ok := tools.Kinds[it.Type]; !ok {
		return nil, false
	}
	return toolCall(it, done), true
}

func toolCall(it item, done bool) acp.SessionUpdateToolCallUpdate {
	status, declined := toolStatus(it.Status, done)
	m := protocol.ToolMeta{Declined: declined}
	name, input, output := it.Type, json.RawMessage(nil), ""
	var diffs []acp.ToolCallContent
	switch it.Type {
	case "commandExecution":
		input, _ = json.Marshal(map[string]string{"command": it.Command, "cwd": it.Cwd})
		m.ExitCode = it.ExitCode
		if it.AggregatedOutput != nil {
			output = agent.CapOutput(*it.AggregatedOutput)
		}
	case "fileChange":
		for _, c := range it.Changes {
			diffs = append(diffs, protocol.FileDiff(diffChange(c.Path, c.Kind), c.Diff))
		}
	case "mcpToolCall":
		name, input = "mcp__"+it.Server+"__"+it.Tool, it.Arguments
		if len(it.Result) > 0 && string(it.Result) != "null" {
			output = agent.CapOutput(string(it.Result))
		}
	case "webSearch":
		input, _ = json.Marshal(map[string]string{"query": it.Query})
	}
	call := tools.Call(it.ID, name, input, m)
	call.Status = optional.Of(status)
	switch {
	case len(diffs) > 0:
		call.Content = optional.Of(diffs)
	case output != "":
		call.Content = protocol.ToolOutput(output)
	}
	return call
}

func toolStatus(s string, done bool) (status acp.ToolCallStatus, declined bool) {
	switch {
	case !done:
		return acp.ToolCallStatusInProgress, false
	case s == "failed":
		return acp.ToolCallStatusFailed, false
	case s == "declined":
		return acp.ToolCallStatusCancelled, true
	case s == "interrupted":
		return acp.ToolCallStatusCancelled, false
	}
	return acp.ToolCallStatusCompleted, false
}

func compactionStatus(s string, done bool) acp.CompactionStatus {
	switch {
	case !done:
		return acp.CompactionStatusInProgress
	case s == "failed":
		return acp.CompactionStatusFailed
	case s == "declined", s == "interrupted":
		return acp.CompactionStatusCancelled
	}
	return acp.CompactionStatusCompleted
}

type diffKind struct {
	Type     string `json:"type"`
	MovePath string `json:"move_path"`
}

func diffChange(path string, kind json.RawMessage) acp.DiffChange {
	var op string
	if json.Unmarshal(kind, &op) != nil {
		var o diffKind
		_ = json.Unmarshal(kind, &o)
		if o.MovePath != "" {
			return acp.DiffChangeMove{OldPath: acp.AbsolutePath(path), Path: acp.AbsolutePath(o.MovePath)}
		}
		op = o.Type
	}
	switch op {
	case "add", "create":
		return acp.DiffChangeAdd{Path: acp.AbsolutePath(path)}
	case "delete", "remove":
		return acp.DiffChangeDelete{Path: acp.AbsolutePath(path)}
	}
	return acp.DiffChangeModify{Path: acp.AbsolutePath(path)}
}
