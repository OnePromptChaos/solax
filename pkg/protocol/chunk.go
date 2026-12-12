package protocol

import acp "github.com/austiecodes/solax/pkg/acp/v2"

func MessageChunk(turnID, itemID, text string) Event {
	update := acp.SessionUpdateAgentMessageChunk{MessageID: acp.MessageID(itemID), Content: textContent(text)}
	return NewEvent(turnID, acp.NewSessionUpdate(update))
}

func ThoughtChunk(turnID, itemID, text string) Event {
	update := acp.SessionUpdateAgentThoughtChunk{MessageID: acp.MessageID(itemID), Content: textContent(text)}
	return NewEvent(turnID, acp.NewSessionUpdate(update))
}

func ToolOutputChunk(turnID, itemID, text string) Event {
	content := acp.NewToolCallContent(acp.ToolCallContentContent{Content: textContent(text)})
	update := acp.SessionUpdateToolCallContentChunk{ToolCallID: acp.ToolCallID(itemID), Content: content}
	return NewEvent(turnID, acp.NewSessionUpdate(update))
}

func textContent(text string) acp.ContentBlock {
	return acp.NewContentBlock(acp.ContentBlockText{Text: text})
}

func (c Event) TextDelta() (Delta, bool) {
	var id, kind string
	var content acp.ContentBlock
	switch u := c.Update.Variant().(type) {
	case acp.SessionUpdateAgentMessageChunk:
		id, kind, content = string(u.MessageID), "text", u.Content
	case acp.SessionUpdateAgentThoughtChunk:
		id, kind, content = string(u.MessageID), "reasoning", u.Content
	case acp.SessionUpdateToolCallContentChunk:
		block, ok := u.Content.As[acp.ToolCallContentContent]()
		if !ok {
			return Delta{}, false
		}
		id, kind, content = string(u.ToolCallID), "tool_output", block.Content
	default:
		return Delta{}, false
	}
	text, ok := content.As[acp.ContentBlockText]()
	return Delta{ItemID: id, Kind: kind, Text: text.Text}, ok
}
