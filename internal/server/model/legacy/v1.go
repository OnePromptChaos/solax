package legacy

import (
	"encoding/json"
	"fmt"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

type v1Event struct {
	SessionID string      `json:"session_id"`
	Seq       uint64      `json:"seq"`
	TurnID    string      `json:"turn_id"`
	At        time.Time   `json:"at"`
	Type      string      `json:"type"`
	Session   sessionInfo `json:"session"`
	Item      item        `json:"item"`
	Turn      turn        `json:"turn"`
	Notice    notice      `json:"notice"`
}

var v1Lifecycle = map[string]protocol.LifecycleKind{
	"session.started":   protocol.LifecycleStarted,
	"session.updated":   protocol.LifecycleUpdated,
	"session.reset":     protocol.LifecycleReset,
	"session.exited":    protocol.LifecycleExited,
	"command.completed": protocol.LifecycleCommandDone,
}

func (v v1Event) updates() ([]acp.SessionUpdate, error) {
	if kind, ok := v1Lifecycle[v.Type]; ok {
		return v.Session.updates(kind), nil
	}
	var u acp.SessionUpdate
	switch v.Type {
	case "turn.started":
		u = protocol.Running(v.Turn.Cause)
	case "turn.completed":
		u = v.Turn.end()
	case "item.started", "item.completed":
		return v.Item.updates(v.Type == "item.completed")
	case "notice":
		severity := acp.NoticeSeverity(v.Notice.Level)
		if v.Notice.Level == "warn" {
			severity = acp.NoticeSeverityWarning
		}
		u = protocol.Notice(severity, v.Notice.Code, v.Notice.Message)
	case "item.delta", "usage.updated", "request.opened", "request.resolved":
		return nil, nil
	default:
		return nil, fmt.Errorf("legacy: unknown v1 event type %q", v.Type)
	}
	return []acp.SessionUpdate{u}, nil
}

type item struct {
	ID       string    `json:"id"`
	ParentID string    `json:"parent_id"`
	Kind     string    `json:"kind"`
	Status   string    `json:"status"`
	Text     string    `json:"text"`
	Tool     *toolCall `json:"tool"`
}

type toolCall struct {
	Name     string          `json:"name"`
	Class    string          `json:"class"`
	Input    json.RawMessage `json:"input"`
	Output   string          `json:"output"`
	ExitCode *int            `json:"exit_code"`
	Files    []fileChange    `json:"files"`
}

// updates returns the start of the item, or the item when it is done. The
// current layout does not store the start of a plan or a user message.
func (it item) updates(done bool) ([]acp.SessionUpdate, error) {
	var u acp.SessionUpdate
	switch {
	case it.Kind == "agent_message" && done:
		u = protocol.AgentMessage(it.ID, it.Text)
	case it.Kind == "agent_message":
		u = protocol.MessageStart(it.ID)
	case it.Kind == "reasoning" && done:
		u = protocol.AgentThought(it.ID, it.Text)
	case it.Kind == "reasoning":
		u = protocol.ThoughtStart(it.ID)
	case it.Kind == "user_message" && done:
		u = protocol.UserMessage(it.ID, it.Text)
	case it.Kind == "plan" && done:
		u = protocol.Plan(it.ID, it.Text)
	case it.Kind == "user_message", it.Kind == "plan":
		return nil, nil
	case it.Kind == "compaction":
		u = it.compaction(done)
	case it.Kind == "tool_call":
		u = acp.NewSessionUpdate(it.toolCall(done))
	default:
		return nil, fmt.Errorf("legacy: unknown v1 item kind %q", it.Kind)
	}
	return []acp.SessionUpdate{u}, nil
}

func (it item) compaction(done bool) acp.SessionUpdate {
	switch {
	case !done:
		return protocol.Compaction(it.ID, acp.CompactionStatusInProgress, "")
	case it.Status == "failed":
		return protocol.Compaction(it.ID, acp.CompactionStatusFailed, it.Text)
	case it.Status == "interrupted":
		return protocol.Compaction(it.ID, acp.CompactionStatusCancelled, "")
	}
	return protocol.Compaction(it.ID, acp.CompactionStatusCompleted, "")
}

func (it item) toolCall(done bool) acp.SessionUpdateToolCallUpdate {
	status, facts := acp.ToolCallStatusInProgress, toolFacts{Parent: it.ParentID}
	if done {
		switch it.Status {
		case "failed":
			status = acp.ToolCallStatusFailed
		case "declined":
			status, facts.Declined = acp.ToolCallStatusCancelled, true
		case "interrupted":
			status = acp.ToolCallStatusCancelled
		default:
			status = acp.ToolCallStatusCompleted
		}
	}
	call := acp.SessionUpdateToolCallUpdate{ToolCallID: acp.ToolCallID(it.ID), Status: optional.Of(status)}
	if it.Text != "" {
		call.Title = optional.Of(it.Text)
	}
	var output string
	if t := it.Tool; t != nil {
		call.Name = optional.Of(t.Name)
		call.Kind = optional.Of(toolKind(t.Class))
		call.RawInput = []byte(t.Input)
		facts.Class, facts.ExitCode, facts.Files = t.Class, t.ExitCode, t.Files
		output = t.Output
	}
	return facts.apply(call, output)
}

func toolKind(class string) acp.ToolKind {
	switch class {
	case "shell", "script":
		return acp.ToolKindExecute
	case "file_change":
		return acp.ToolKindEdit
	case "file_read":
		return acp.ToolKindRead
	case "file_search":
		return acp.ToolKindSearch
	case "web":
		return acp.ToolKindFetch
	}
	return acp.ToolKindOther
}

type turn struct {
	Answer *string            `json:"answer"`
	Cause  protocol.TurnCause `json:"cause"`
	Status string             `json:"status"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage *usage `json:"usage"`
}

// end returns the state update that ends the turn. A turn without an answer
// keeps no answer, so that a task keeps the last agent message as its result.
func (t turn) end() acp.SessionUpdate {
	usage := t.Usage.counts()
	switch t.Status {
	case "interrupted":
		return protocol.Cancelled(usage)
	case "failed":
		if t.Error == nil {
			return idle(acp.IdleStateUpdateError{Usage: usage})
		}
		return protocol.Failed(t.Error.Message, usage)
	}
	if t.Answer == nil {
		return idle(acp.IdleStateUpdateEndTurn{Usage: usage})
	}
	return protocol.EndTurn(*t.Answer, usage)
}

type usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
}

func (u *usage) counts() *acp.Usage {
	if u == nil {
		return nil
	}
	in, out := uint64(max(u.Input, 0)), uint64(max(u.Output, 0))
	read, write := uint64(max(u.CacheRead, 0)), uint64(max(u.CacheWrite, 0))
	c := &acp.Usage{TotalTokens: in + out + read + write, InputTokens: in, OutputTokens: out}
	if read > 0 {
		c.CachedReadTokens = &read
	}
	if write > 0 {
		c.CachedWriteTokens = &write
	}
	return c
}

type notice struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
