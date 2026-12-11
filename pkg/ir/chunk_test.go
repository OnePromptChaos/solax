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
			var old struct {
				Event struct {
					Delta ir.Delta `json:"delta"`
				} `json:"event"`
			}
			if err := json.Unmarshal(frame, &old); err != nil {
				t.Fatal(err)
			}
			if want := (ir.Delta{Kind: tc.kind, ItemID: "m1", Text: "hi"}); old.Event.Delta != want {
				t.Fatalf("v1 delta = %+v, want %+v", old.Event.Delta, want)
			}
			var received protocol.SessionEvent
			if err := json.Unmarshal(frame, &received); err != nil {
				t.Fatal(err)
			}
			if received.Event.Chunk == nil || received.Event.TurnID != "turn1" {
				t.Fatalf("received event = %+v", received.Event)
			}
			got, err := jsonv2.Marshal(received.Event.Chunk.Update)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.update {
				t.Errorf("ACP update = %s, want %s", got, tc.update)
			}
		})
	}
}
