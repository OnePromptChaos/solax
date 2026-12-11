package ir

import (
	"encoding/json"
	"fmt"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// Chunk holds a streamed ACP update. Its JSON encoding is the Solax v1 delta.
type Chunk struct {
	Update acp.SessionUpdate
}

func MessageChunk(turnID, itemID, text string) Event {
	update := acp.SessionUpdateAgentMessageChunk{MessageID: acp.MessageID(itemID), Content: textContent(text)}
	return Event{Type: ItemDelta, TurnID: turnID, Chunk: &Chunk{acp.NewSessionUpdate(update)}}
}

func ThoughtChunk(turnID, itemID, text string) Event {
	update := acp.SessionUpdateAgentThoughtChunk{MessageID: acp.MessageID(itemID), Content: textContent(text)}
	return Event{Type: ItemDelta, TurnID: turnID, Chunk: &Chunk{acp.NewSessionUpdate(update)}}
}

func ToolOutputChunk(turnID, itemID, text string) Event {
	content := acp.NewToolCallContent(acp.ToolCallContentContent{Content: textContent(text)})
	update := acp.SessionUpdateToolCallContentChunk{ToolCallID: acp.ToolCallID(itemID), Content: content}
	return Event{Type: ItemDelta, TurnID: turnID, Chunk: &Chunk{acp.NewSessionUpdate(update)}}
}

func textContent(text string) acp.ContentBlock {
	return acp.NewContentBlock(acp.ContentBlockText{Text: text})
}

func (c Chunk) TextDelta() (Delta, bool) {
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

func (c Chunk) MarshalJSON() ([]byte, error) {
	delta, ok := c.TextDelta()
	if !ok {
		return nil, fmt.Errorf("cannot encode %T as a Solax text delta", c.Update.Variant())
	}
	return json.Marshal(delta)
}

func (c *Chunk) UnmarshalJSON(data []byte) error {
	var delta Delta
	if err := json.Unmarshal(data, &delta); err != nil {
		return err
	}
	var event Event
	switch delta.Kind {
	case "text":
		event = MessageChunk("", delta.ItemID, delta.Text)
	case "reasoning":
		event = ThoughtChunk("", delta.ItemID, delta.Text)
	case "tool_output":
		event = ToolOutputChunk("", delta.ItemID, delta.Text)
	default:
		return fmt.Errorf("unknown Solax delta kind %q", delta.Kind)
	}
	*c = *event.Chunk
	return nil
}
