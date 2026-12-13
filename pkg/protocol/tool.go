package protocol

import (
	"maps"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

// ToolClass refines acp.ToolKind for tools that ACP has no kind for.
type ToolClass string

const (
	ToolSubagent ToolClass = "subagent"
	ToolScript   ToolClass = "script"
)

const metaTool = metaPrefix + "tool"

// ToolMeta holds the facts about a tool call that ACP has no field for. It is
// encoded in the _meta of the tool call under "solax.dev/tool".
type ToolMeta struct {
	Class    ToolClass `json:"class,omitzero"`
	ExitCode *int      `json:"exitCode,omitzero"`
	Declined bool      `json:"declined,omitzero"`
	Parent   string    `json:"parent,omitzero"`
}

// Meta returns m as the _meta of a tool call update. It is absent when m is
// zero.
func (m ToolMeta) Meta() optional.Value[acp.Meta] {
	if m.Class == "" && m.ExitCode == nil && !m.Declined && m.Parent == "" {
		return optional.Value[acp.Meta]{}
	}
	return optional.Of(meta(metaTool, m))
}

func ToolMetaOf(u acp.SessionUpdateToolCallUpdate) ToolMeta {
	m, _ := readMeta[ToolMeta](u.Meta.Or(nil), metaTool)
	return m
}

// ToolOutput returns text as the content of a tool call.
func ToolOutput(text string) optional.Value[[]acp.ToolCallContent] {
	return optional.Of([]acp.ToolCallContent{toolText(text)})
}

func ToolOutputChunk(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateToolCallContentChunk{ToolCallID: acp.ToolCallID(id), Content: toolText(text)}
}

// ToolText returns the text output in the content of a tool call.
func ToolText(content []acp.ToolCallContent) string {
	var b strings.Builder
	for _, c := range content {
		if c, ok := c.(acp.ToolCallContentContent); ok {
			if t, ok := c.Content.(acp.ContentBlockText); ok {
				b.WriteString(t.Text)
			}
		}
	}
	return b.String()
}

// FileDiff returns the change of one file as the content of a tool call.
// patch is the diff of the file in git patch format; it can be empty.
func FileDiff(change acp.DiffChange, patch string) acp.ToolCallContent {
	d := acp.ToolCallContentDiff{Changes: []acp.DiffChange{change}}
	if patch != "" {
		d.Patch = &acp.DiffPatch{Format: acp.DiffPatchFormatGitPatch, Text: patch}
	}
	return d
}

// MergeToolCall applies the update next to the tool call prev. ACP sends a
// tool call as a series of updates: a member that next sets replaces the
// member of prev, and a member that next leaves out keeps its value. The keys
// of _meta merge.
func MergeToolCall(prev, next acp.SessionUpdateToolCallUpdate) acp.SessionUpdateToolCallUpdate {
	prev.ToolCallID = next.ToolCallID
	replace(&prev.Name, next.Name)
	replace(&prev.Title, next.Title)
	replace(&prev.Kind, next.Kind)
	replace(&prev.Status, next.Status)
	replace(&prev.Content, next.Content)
	replace(&prev.Locations, next.Locations)
	replace(&prev.Capabilities, next.Capabilities)
	if len(next.RawInput) > 0 {
		prev.RawInput = next.RawInput
	}
	if len(next.RawOutput) > 0 {
		prev.RawOutput = next.RawOutput
	}
	prev.Meta = MergeMeta(prev.Meta, next.Meta)
	return prev
}

func MergeMeta(prev, next optional.Value[acp.Meta]) optional.Value[acp.Meta] {
	if next.IsZero() {
		return prev
	}
	patch, ok := next.Get()
	if !ok {
		return next
	}
	out := make(acp.Meta, len(prev.Or(nil))+len(patch))
	maps.Copy(out, prev.Or(nil))
	for k, v := range patch {
		if v.Kind() == 'n' {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return optional.Of(out)
}

func replace[T any](dst *optional.Value[T], src optional.Value[T]) {
	if !src.IsZero() {
		*dst = src
	}
}

func toolText(text string) acp.ToolCallContent {
	return acp.ToolCallContentContent{Content: acp.ContentBlockText{Text: text}}
}
