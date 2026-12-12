package codex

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
	turnID string
	answer string
	usage  *protocol.Usage
	inputs []pendingInput
}

func NewDecoder() *Decoder { return &Decoder{} }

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
	Turn       *turn           `json:"turn"`
	Item       json.RawMessage `json:"item"`
	TokenUsage *struct {
		Total tokenCount `json:"total"`
	} `json:"tokenUsage"`
	Error     *turnError `json:"error"`
	WillRetry bool       `json:"willRetry"`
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
		d.turnID, d.answer = p.Turn.ID, ""
		d.usage = nil
		return []protocol.Event{agent.TurnStarted(p.Turn.ID, protocol.CauseInput)}, nil
	case "turn/completed":
		if p.Turn == nil {
			return nil, nil
		}
		status, msg := protocol.TurnOK, ""
		switch p.Turn.Status {
		case "interrupted":
			status = protocol.TurnInterrupted
		case "failed":
			status = protocol.TurnFailed
			msg = "turn failed"
			if p.Turn.Error != nil && p.Turn.Error.Message != "" {
				msg = p.Turn.Error.Message
			}
		}
		if status == protocol.TurnOK {
			if p.Turn.ID == d.turnID {
				msg = d.answer
			}
			if n := len(p.Turn.Items); n > 0 {
				msg = p.Turn.Items[n-1].answer()
			}
		}
		d.inputs = nil
		return []protocol.Event{agent.TurnCompleted(p.Turn.ID, status, msg, d.usage)}, nil
	case "item/started", "item/completed":
		var native item
		if json.Unmarshal(p.Item, &native) != nil || native.ID == "" {
			return nil, nil
		}
		if native.Type == "userMessage" {
			if method != "item/completed" || len(d.inputs) == 0 {
				return nil, nil
			}
			in := d.inputs[0]
			d.inputs = d.inputs[1:]
			if in.emitted {
				return nil, nil
			}
			return []protocol.Event{agent.ItemCompleted(p.TurnID, protocol.Item{ID: in.id, Kind: protocol.ItemUserMessage, Text: in.text})}, nil
		}
		if p.TurnID == d.turnID {
			d.answer = ""
			if method == "item/completed" {
				d.answer = native.answer()
			}
		}
		it, ok := mapItem(native)
		if !ok {
			return nil, nil
		}
		if method == "item/started" {
			it.Status = protocol.StatusInProgress
			return []protocol.Event{agent.ItemStarted(p.TurnID, it)}, nil
		}
		return []protocol.Event{agent.ItemCompleted(p.TurnID, it)}, nil
	case "item/agentMessage/delta":
		return []protocol.Event{protocol.MessageChunk(p.TurnID, p.ItemID, p.Delta)}, nil
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		return []protocol.Event{protocol.ThoughtChunk(p.TurnID, p.ItemID, p.Delta)}, nil
	case "item/commandExecution/outputDelta":
		return []protocol.Event{protocol.ToolOutputChunk(p.TurnID, p.ItemID, p.Delta)}, nil
	case "thread/tokenUsage/updated":
		if p.TokenUsage == nil {
			return nil, nil
		}
		t := p.TokenUsage.Total
		u := protocol.Usage{Input: t.InputTokens - t.CachedInputTokens, Output: t.OutputTokens, CacheRead: t.CachedInputTokens}
		d.usage = &u
		return []protocol.Event{agent.UsageUpdated(p.TurnID, u)}, nil
	case "error":
		if p.Error == nil {
			return nil, nil
		}
		level, code := "error", "error"
		if p.WillRetry {
			level, code = "warn", "retry"
		}
		return []protocol.Event{agent.Notice(p.TurnID, level, code, p.Error.Message)}, nil
	}
	return nil, nil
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

func mapItem(it item) (protocol.Item, bool) {
	out := protocol.Item{ID: it.ID, Native: it.Type, Status: itemStatus(it.Status)}
	switch it.Type {
	case "agentMessage":
		out.Kind, out.Text = protocol.ItemAgentMessage, it.Text
	case "reasoning":
		out.Kind = protocol.ItemReasoning
		out.Text = strings.Join(it.Summary, "\n")
		if out.Text == "" {
			out.Text = agent.TextOf(it.Content)
		}
	case "plan":
		out.Kind, out.Text = protocol.ItemPlan, it.Text
	case "contextCompaction":
		out.Kind = protocol.ItemCompaction
	case "commandExecution":
		out.Kind = protocol.ItemToolCall
		in, _ := json.Marshal(map[string]string{"command": it.Command, "cwd": it.Cwd})
		tc := &protocol.ToolCall{Name: it.Type, Class: protocol.ToolShell, Input: in, ExitCode: it.ExitCode}
		if it.AggregatedOutput != nil {
			tc.Output = agent.CapOutput(*it.AggregatedOutput)
		}
		out.Tool = tc
	case "fileChange":
		out.Kind = protocol.ItemToolCall
		tc := &protocol.ToolCall{Name: it.Type, Class: protocol.ToolFileChange}
		for _, c := range it.Changes {
			tc.Files = append(tc.Files, protocol.FileChange{Path: c.Path, Op: changeOp(c.Kind), Diff: c.Diff})
		}
		out.Tool = tc
	case "mcpToolCall":
		out.Kind = protocol.ItemToolCall
		tc := &protocol.ToolCall{Name: "mcp__" + it.Server + "__" + it.Tool, Class: protocol.ToolMCP, Input: it.Arguments}
		if len(it.Result) > 0 && string(it.Result) != "null" {
			tc.Output = agent.CapOutput(string(it.Result))
		}
		out.Tool = tc
	case "webSearch":
		out.Kind = protocol.ItemToolCall
		in, _ := json.Marshal(map[string]string{"query": it.Query})
		out.Tool = &protocol.ToolCall{Name: it.Type, Class: protocol.ToolWeb, Input: in}
	default:
		class, ok := itemClass[it.Type]
		if !ok {
			return protocol.Item{}, false
		}
		out.Kind = protocol.ItemToolCall
		out.Tool = &protocol.ToolCall{Name: it.Type, Class: class}
	}
	return out, true
}

func itemStatus(s string) protocol.ItemStatus {
	switch s {
	case "failed":
		return protocol.StatusFailed
	case "declined":
		return protocol.StatusDeclined
	case "inProgress", "in_progress":
		return protocol.StatusInProgress
	case "interrupted":
		return protocol.StatusInterrupted
	}
	return ""
}

func changeOp(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var o struct {
			Type     string `json:"type"`
			MovePath string `json:"move_path"`
		}
		_ = json.Unmarshal(raw, &o)
		s = o.Type
		if o.MovePath != "" {
			return "rename"
		}
	}
	switch s {
	case "add", "create":
		return "add"
	case "delete", "remove":
		return "delete"
	}
	return "modify"
}
