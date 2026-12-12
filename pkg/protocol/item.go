package protocol

import (
	"encoding/json"
	"encoding/json/jsontext"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

type itemDetails struct {
	ParentID  string       `json:"parentId,omitzero"`
	Native    string       `json:"native,omitzero"`
	Class     ToolClass    `json:"class,omitzero"`
	OutputRef string       `json:"outputRef,omitzero"`
	ExitCode  *int         `json:"exitCode,omitzero"`
	Files     []FileChange `json:"files,omitzero"`
	Declined  bool         `json:"declined,omitzero"`
}

func StartItem(it Item) acp.SessionUpdate {
	it.Status = StatusInProgress
	return itemUpdate(it, true)
}

func FinishItem(it Item) acp.SessionUpdate {
	if it.Status == "" {
		it.Status = StatusCompleted
	}
	return itemUpdate(it, false)
}

func itemUpdate(it Item, start bool) acp.SessionUpdate {
	var content optional.Value[[]acp.ContentBlock]
	if !start {
		content = optional.Of([]acp.ContentBlock{textContent(it.Text)})
	}
	details := itemDetails{ParentID: it.ParentID, Native: it.Native}
	var meta optional.Value[acp.Meta]
	if it.Native != "" || it.ParentID != "" {
		meta = optional.Of(metadata("item", details))
	}
	id := acp.MessageID(it.ID)
	switch it.Kind {
	case ItemUserMessage:
		return acp.NewSessionUpdate(acp.SessionUpdateUserMessage{MessageID: id, Content: content, Meta: meta})
	case ItemReasoning:
		return acp.NewSessionUpdate(acp.SessionUpdateAgentThought{MessageID: id, Content: content, Meta: meta})
	case ItemToolCall:
		return toolUpdate(it, details)
	case ItemCompaction:
		status := acp.CompactionStatus(it.Status)
		if it.Status == StatusInterrupted {
			status = acp.CompactionStatusCancelled
		}
		u := acp.SessionUpdateCompactionUpdate{CompactionID: acp.CompactionID(it.ID), Status: optional.Of(status), Meta: meta}
		if status == acp.CompactionStatusFailed {
			u.Error = optional.Of(it.Text)
		} else if it.Text != "" {
			u.Summary = content
		}
		return acp.NewSessionUpdate(u)
	case ItemPlan:
		plan := acp.PlanUpdateContentMarkdown{PlanID: acp.PlanID(it.ID), Content: it.Text}
		m := meta.Or(nil)
		if start {
			m.Set(extension+"started", true)
		}
		return acp.NewSessionUpdate(acp.SessionUpdatePlanUpdate{Plan: acp.NewPlanUpdateContent(plan), Meta: m})
	default:
		return acp.NewSessionUpdate(acp.SessionUpdateAgentMessage{MessageID: id, Content: content, Meta: meta})
	}
}

func toolKind(class ToolClass) acp.ToolKind {
	switch class {
	case ToolShell, ToolScript:
		return acp.ToolKindExecute
	case ToolFileChange:
		return acp.ToolKindEdit
	case ToolFileRead:
		return acp.ToolKindRead
	case ToolFileSearch:
		return acp.ToolKindSearch
	case ToolWeb:
		return acp.ToolKindFetch
	default:
		return acp.ToolKindOther
	}
}

func toolUpdate(it Item, d itemDetails) acp.SessionUpdate {
	status := acp.ToolCallStatus(it.Status)
	if it.Status == StatusInterrupted || it.Status == StatusDeclined {
		status = acp.ToolCallStatusCancelled
		d.Declined = it.Status == StatusDeclined
	}
	u := acp.SessionUpdateToolCallUpdate{ToolCallID: acp.ToolCallID(it.ID), Status: optional.Of(status)}
	if tool := it.Tool; tool != nil {
		d.Class, d.OutputRef, d.ExitCode, d.Files = tool.Class, tool.OutputRef, tool.ExitCode, tool.Files
		u.Name = optional.Of(tool.Name)
		u.Kind = optional.Of(toolKind(tool.Class))
		u.RawInput = jsontext.Value(tool.Input)
		if tool.Output != "" || status != acp.ToolCallStatusInProgress {
			block := acp.NewToolCallContent(acp.ToolCallContentContent{Content: textContent(tool.Output)})
			u.Content = optional.Of([]acp.ToolCallContent{block})
		}
	}
	if it.Text != "" {
		u.Title = optional.Of(it.Text)
	}
	u.Meta = optional.Of(metadata("item", d))
	return acp.NewSessionUpdate(u)
}

func blockText(blocks []acp.ContentBlock) string {
	if len(blocks) == 1 {
		if text, ok := blocks[0].As[acp.ContentBlockText](); ok {
			return text.Text
		}
	}
	var b strings.Builder
	for _, block := range blocks {
		if t, ok := block.As[acp.ContentBlockText](); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// Item projects an ACP update for transcript rendering and task accounting.
func (e Event) Item() *Item {
	var id acp.MessageID
	var content optional.Value[[]acp.ContentBlock]
	var m acp.Meta
	it := Item{Status: StatusCompleted}
	switch u := e.Update.Variant().(type) {
	case acp.SessionUpdateAgentMessage:
		it.Kind, id, content, m = ItemAgentMessage, u.MessageID, u.Content, u.Meta.Or(nil)
	case acp.SessionUpdateUserMessage:
		it.Kind, id, content, m = ItemUserMessage, u.MessageID, u.Content, u.Meta.Or(nil)
	case acp.SessionUpdateAgentThought:
		it.Kind, id, content, m = ItemReasoning, u.MessageID, u.Content, u.Meta.Or(nil)
	case acp.SessionUpdatePlanUpdate:
		p, ok := u.Plan.As[acp.PlanUpdateContentMarkdown]()
		if !ok {
			return nil
		}
		it.Kind, it.ID, it.Text, m = ItemPlan, string(p.PlanID), p.Content, u.Meta
	case acp.SessionUpdateCompactionUpdate:
		it.Kind, it.ID, content, m = ItemCompaction, string(u.CompactionID), u.Summary, u.Meta.Or(nil)
		it.Status = ItemStatus(u.Status.Or(acp.CompactionStatusCompleted))
		it.Text = u.Error.Or("")
		if it.Status == "cancelled" {
			it.Status = StatusInterrupted
		}
	case acp.SessionUpdateToolCallUpdate:
		return toolItem(u)
	default:
		return nil
	}
	if id != "" {
		it.ID = string(id)
	}
	if e.Type() == ItemStarted {
		it.Status = StatusInProgress
	}
	if blocks, ok := content.Get(); ok {
		it.Text = blockText(blocks)
	}
	d := readMeta[itemDetails](m, "item")
	it.Native, it.ParentID = d.Native, d.ParentID
	return &it
}

func toolItem(u acp.SessionUpdateToolCallUpdate) *Item {
	d := readMeta[itemDetails](u.Meta.Or(nil), "item")
	it := Item{Kind: ItemToolCall, ID: string(u.ToolCallID), ParentID: d.ParentID, Native: d.Native, Text: u.Title.Or(""), Status: ItemStatus(u.Status.Or(acp.ToolCallStatusInProgress))}
	if it.Status == "cancelled" {
		it.Status = StatusInterrupted
		if d.Declined {
			it.Status = StatusDeclined
		}
	}
	tool := &ToolCall{Name: u.Name.Or(""), Class: d.Class, Input: json.RawMessage(u.RawInput), Files: d.Files, OutputRef: d.OutputRef, ExitCode: d.ExitCode}
	if tool.Class == "" {
		switch u.Kind.Or(acp.ToolKindOther) {
		case acp.ToolKindRead:
			tool.Class = ToolFileRead
		case acp.ToolKindEdit, acp.ToolKindDelete, acp.ToolKindMove:
			tool.Class = ToolFileChange
		case acp.ToolKindSearch:
			tool.Class = ToolFileSearch
		case acp.ToolKindExecute:
			tool.Class = ToolShell
		case acp.ToolKindFetch:
			tool.Class = ToolWeb
		default:
			tool.Class = ToolOther
		}
	}
	var out strings.Builder
	for _, entry := range u.Content.Or(nil) {
		if c, ok := entry.As[acp.ToolCallContentContent](); ok {
			if text, ok := c.Content.As[acp.ContentBlockText](); ok {
				out.WriteString(text.Text)
			}
		}
	}
	tool.Output = out.String()
	it.Tool = tool
	return &it
}
