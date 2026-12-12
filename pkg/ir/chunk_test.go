package ir_test

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"testing"

	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSessionEventChunk(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		make   func(string, string, string) ir.Event
		update string
	}{
		{"text", ir.MessageChunk, `{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"hi"}}`},
		{"reasoning", ir.ThoughtChunk, `{"sessionUpdate":"agent_thought_chunk","messageId":"m1","content":{"type":"text","text":"hi"}}`},
		{"tool_output", ir.ToolOutputChunk, `{"sessionUpdate":"tool_call_content_chunk","toolCallId":"m1","content":{"type":"content","content":{"type":"text","text":"hi"}}}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			sent := protocol.SessionEvent{Channel: protocol.ChannelLive, Event: tc.make("turn1", "m1", "hi")}
			frame, err := json.Marshal(sent)
			if err != nil {
				t.Fatal(err)
			}
			var received protocol.SessionEvent
			if err := json.Unmarshal(frame, &received); err != nil {
				t.Fatal(err)
			}
			if received.Event.Update.Variant() == nil || received.Event.TurnID != "turn1" {
				t.Fatalf("received event = %+v", received.Event)
			}
			delta, ok := received.Event.TextDelta()
			if !ok || delta.Kind != tc.kind || delta.ItemID != "m1" || delta.Text != "hi" {
				t.Fatalf("wrong delta: %+v", delta)
			}
			got, err := jsonv2.Marshal(received.Event.Update)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.update {
				t.Errorf("ACP update = %s, want %s", got, tc.update)
			}
		})
	}
}
