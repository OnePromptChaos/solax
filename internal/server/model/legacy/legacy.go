package legacy

import (
	"encoding/json"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func Convert(payload []byte) ([]protocol.Event, error) {
	var probe struct {
		Update json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return nil, err
	}
	var e protocol.Event
	var updates []acp.SessionUpdate
	if probe.Update == nil {
		var v v1Event
		if err := json.Unmarshal(payload, &v); err != nil {
			return nil, err
		}
		e = protocol.Event{Seq: v.Seq, At: v.At, TurnID: v.TurnID}
		e.SessionID = acp.SessionID(v.SessionID)
		var err error
		if updates, err = v.updates(); err != nil {
			return nil, err
		}
	} else {
		if err := json.Unmarshal(payload, &e); err != nil {
			return nil, err
		}
		updates = fromACP(e.Update)
	}
	out := make([]protocol.Event, len(updates))
	for i, u := range updates {
		out[i] = e
		out[i].Update = u
	}
	return out, nil
}

type sessionInfo struct {
	Ref      protocol.SessionRef `json:"ref"`
	Model    string              `json:"model"`
	Commands []command.Command   `json:"commands"`
	ExitCode *int                `json:"exit_code"`
	Reason   string              `json:"reason"`
}

func (s sessionInfo) updates(kind protocol.LifecycleKind) []acp.SessionUpdate {
	var out []acp.SessionUpdate
	if s.Commands != nil {
		out = append(out, command.Update(s.Commands))
	}
	if s.Model != "" {
		out = append(out, protocol.ModelOption(s.Model))
	}
	l := protocol.Lifecycle{Kind: kind, ExitCode: s.ExitCode, Reason: s.Reason}
	if s.Ref != (protocol.SessionRef{}) {
		l.Ref = &s.Ref
	}
	if kind == protocol.LifecycleUpdated && l.Ref == nil {
		return out
	}
	return append(out, l.Update())
}

type toolFacts struct {
	Parent   string       `json:"parentId"`
	Class    string       `json:"class"`
	ExitCode *int         `json:"exitCode"`
	Files    []fileChange `json:"files"`
	Declined bool         `json:"declined"`
}

func (f toolFacts) apply(call acp.SessionUpdateToolCallUpdate, output string) acp.SessionUpdateToolCallUpdate {
	if call.Name.Or("") == "" {
		call.Name = optional.Value[string]{}
	}
	var content []acp.ToolCallContent
	if output != "" {
		content = protocol.ToolOutput(output).Or(nil)
	}
	for _, file := range f.Files {
		content = append(content, file.diff())
	}
	call.Content = optional.Value[[]acp.ToolCallContent]{}
	if content != nil {
		call.Content = optional.Of(content)
	}
	m := protocol.ToolMeta{ExitCode: f.ExitCode, Declined: f.Declined, Parent: f.Parent}
	if class := protocol.ToolClass(f.Class); class == protocol.ToolSubagent || class == protocol.ToolScript {
		m.Class = class
	}
	call.Meta = m.Meta()
	return call
}

type fileChange struct {
	Path string `json:"path"`
	Op   string `json:"op"`
	Diff string `json:"diff"`
}

func (f fileChange) diff() acp.ToolCallContent {
	path := acp.AbsolutePath(f.Path)
	var change acp.DiffChange = acp.DiffChangeModify{Path: path}
	switch f.Op {
	case "add":
		change = acp.DiffChangeAdd{Path: path}
	case "delete":
		change = acp.DiffChangeDelete{Path: path}
	}
	return protocol.FileDiff(change, f.Diff)
}

func idle(end acp.IdleStateUpdate) acp.SessionUpdate {
	return acp.SessionUpdateStateUpdate{Value: acp.StateUpdateIdle{Value: end}}
}
