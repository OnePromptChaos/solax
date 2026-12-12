// Package legacy converts the data that earlier versions of Solax stored to
// the current layout: session events, and system messages of the super chat
// (see ChildUpdate). Earlier versions used three layouts for session events:
//
//   - v1: a Solax event with a type, such as "item.completed", and one member
//     for the payload of the type.
//   - The first ACP layout: an ACP session/update notification that kept the
//     Solax facts in _meta, under keys such as "solax.dev/item" and
//     "solax.dev/session".
//   - The layout of commit c41c0d5: the current layout, but the custom
//     lifecycle updates held the model and the caps of the runtime, and a
//     custom update ended a slash command that ran without the model.
package legacy

import (
	"encoding/json"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

// Convert returns a stored event in the current layout. It returns no event
// for an event that the current layout does not store, such as token usage or
// a permission request. It returns two events for a session event with
// commands: the commands come first. The events keep the coordinates of the
// stored event, its seq too. An event in the current layout does not change.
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

// sessionInfo is the state of a session that v1 kept in its session member
// and the first ACP layout in _meta under "solax.dev/session".
type sessionInfo struct {
	Ref      protocol.SessionRef `json:"ref"`
	Model    string              `json:"model"`
	Commands []command.Command   `json:"commands"`
	ExitCode *int                `json:"exit_code"`
	Reason   string              `json:"reason"`
}

// updates returns the session in the order of the current layout: the
// commands of the session, if it has a list, its model, and the lifecycle
// update of kind. An update of the session without a native session has no
// lifecycle update.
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

// toolFacts are the facts about a tool call that ACP has no member for. v1
// kept them in the item, and the first ACP layout in _meta under
// "solax.dev/item".
type toolFacts struct {
	Parent   string       `json:"parentId"`
	Class    string       `json:"class"`
	ExitCode *int         `json:"exitCode"`
	Files    []fileChange `json:"files"`
	Declined bool         `json:"declined"`
}

// apply puts the facts in call as the current layout keeps them. output is
// the text output of the tool.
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

// diff returns the change as ACP diff content. A rename becomes a change of
// the old path, because the earlier layouts did not keep the new path.
func (f fileChange) diff() acp.ToolCallContent {
	path := acp.AbsolutePath(f.Path)
	change := acp.NewDiffChange(acp.DiffChangeModify{Path: path})
	switch f.Op {
	case "add":
		change = acp.NewDiffChange(acp.DiffChangeAdd{Path: path})
	case "delete":
		change = acp.NewDiffChange(acp.DiffChangeDelete{Path: path})
	}
	return protocol.FileDiff(change, f.Diff)
}

func idle[T acp.IdleStateUpdateVariants](v T) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateStateUpdate{
		Value: acp.NewStateUpdate(acp.StateUpdateIdle{Value: acp.NewIdleStateUpdate(v)}),
	})
}
