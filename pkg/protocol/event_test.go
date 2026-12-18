package protocol_test

import (
	"encoding/json"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

// roundTrip encodes e, checks that the result is a valid ACP session/update
// notification and decodes it.
func roundTrip(t *testing.T, e protocol.Event) (protocol.Event, []byte) {
	t.Helper()
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.UpdateSessionNotification](data); err != nil {
		t.Fatalf("invalid ACP notification: %v: %s", err, data)
	}
	var got protocol.Event
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return got, data
}

func TestEventKeepsCoordinates(t *testing.T) {
	at := time.Date(2026, 12, 12, 8, 30, 0, 0, time.UTC)
	e := protocol.NewEvent("turn-1", protocol.AgentMessage("m1", "hello"))
	e.SessionID, e.Seq, e.At = "ses_1", 42, at
	e.Meta = acp.Meta{"example.org/trace": []byte(`"abc"`)}

	got, data := roundTrip(t, e)
	if got.Seq != 42 || got.TurnID != "turn-1" || got.SessionID != "ses_1" || !got.At.Equal(at) {
		t.Fatalf("coordinates of %s = %+v", data, got)
	}
	if string(got.Meta["example.org/trace"]) != `"abc"` || len(got.Meta) != 1 {
		t.Fatalf("_meta = %v, want only the foreign key", got.Meta)
	}
	if u, ok := got.Update.(acp.SessionUpdateAgentMessage); !ok || protocol.Text(u.Content.Or(nil)) != "hello" {
		t.Fatalf("update = %+v, want the agent message", got.Update)
	}
	if len(e.Meta) != 1 {
		t.Fatalf("Marshal changed the _meta of the event: %v", e.Meta)
	}
}

func TestEventWithoutCoordinates(t *testing.T) {
	_, data := roundTrip(t, protocol.NewEvent("", protocol.Running(protocol.CauseAuto)))
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["_meta"]; ok {
		t.Fatalf("event without coordinates has _meta: %s", data)
	}
}

func TestForeignUpdateSurvivesForwarding(t *testing.T) {
	for _, update := range []string{
		`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"image","mimeType":"image/png","data":"YWJj"},"_meta":{"example.org/key":7}}`,
		`{"sessionUpdate":"_example/new","value":{"data":3}}`,
	} {
		source := `{"sessionId":"s","update":` + update + `,"_meta":{"example.org/id":"test"}}`
		var e protocol.Event
		if err := json.Unmarshal([]byte(source), &e); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if !sameJSON(t, data, []byte(source)) {
			t.Fatalf("forwarded %s as %s", source, data)
		}
	}
}

func TestEventNeedsUpdate(t *testing.T) {
	var e protocol.Event
	if _, err := json.Marshal(e); err == nil {
		t.Fatal("encoded a notification without an update")
	}
	for _, data := range []string{
		`{"sessionId":"s"}`,
		`{"sessionId":"s","update":null}`,
		`{"sessionId":"s","update":null,"update":{"sessionUpdate":"_test/update"}}`,
	} {
		if err := json.Unmarshal([]byte(data), &e); err == nil {
			t.Errorf("decoded %s", data)
		}
	}
}

func TestChannelOf(t *testing.T) {
	live := []acp.SessionUpdate{
		protocol.MessageChunk("m", "a"),
		protocol.ThoughtChunk("m", "a"),
		protocol.ToolOutputChunk("c", "a"),
	}
	for _, u := range live {
		if protocol.ChannelOf(u) != protocol.ChannelLive {
			t.Errorf("%s goes on the reliable channel, want live", u.Tag())
		}
	}
	reliable := []acp.SessionUpdate{
		protocol.MessageStart("m"),
		protocol.AgentMessage("m", "a"),
		protocol.UserMessage("u", "a"),
		protocol.Running(protocol.CauseInput),
		protocol.Lifecycle{Kind: protocol.LifecycleStarted}.Update(),
	}
	for _, u := range reliable {
		if protocol.ChannelOf(u) != protocol.ChannelReliable {
			t.Errorf("%s goes on the live channel, want reliable", u.Tag())
		}
	}
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}
