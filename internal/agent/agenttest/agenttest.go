package agenttest

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/agent/framing"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

var update = flag.Bool("update", false, "rewrite golden ACP notifications")

type Decoder interface {
	Decode(record []byte) ([]protocol.Event, error)
}

func Transcript(kind protocol.Kind, name string) string {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	return filepath.Join(root, "testdata", "transcripts", string(kind), name)
}

func Decode(t *testing.T, d Decoder, path string) []protocol.Event {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	switch n := d.(type) {
	case interface{ NoteInput() }:
		n.NoteInput()
	case interface{ NoteInput(id, text string) }:
		n.NoteInput("input-1", "prompt")
	}
	var out []protocol.Event
	r := framing.NewReader(f)
	for {
		rec, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		evs, err := d.Decode(rec)
		if err != nil {
			t.Fatalf("decode %s: %v", rec, err)
		}
		out = append(out, evs...)
	}
	return out
}

func Replay(t *testing.T, d Decoder, path string) []protocol.Event {
	t.Helper()
	evs := Decode(t, d, path)
	for i, e := range evs {
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := acp.Validate[acp.UpdateSessionNotification](data); err != nil {
			t.Fatalf("event %d: %v: %s", i, err, data)
		}
		var decoded protocol.Event
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		again, err := json.Marshal(decoded)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(again, data) {
			t.Fatalf("event %d changed in a round trip:\n%s\n%s", i, data, again)
		}
		evs[i] = decoded
	}
	got, err := json.MarshalIndent(evs, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := path + ".acp.json"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return evs
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run the test with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("ACP notifications differ from %s (run with -update after a review)\n--- got ---\n%s", golden, got)
	}
	return evs
}

// CheckTurns checks that the turns in evs do not overlap and that each
// message, thought, tool call and compaction that starts also ends.
func CheckTurns(t *testing.T, evs []protocol.Event) {
	t.Helper()
	turn := ""
	open := map[string]bool{}
	for i, e := range evs {
		switch protocol.StateOf(e.Update).(type) {
		case acp.StateUpdateRunning:
			if turn != "" {
				t.Fatalf("event %d: turn %q started inside turn %q", i, e.TurnID, turn)
			}
			turn = e.TurnID
		case acp.StateUpdateIdle:
			if turn == "" || e.TurnID != turn {
				t.Fatalf("event %d: turn %q ended, open turn %q", i, e.TurnID, turn)
			}
			turn = ""
		}
		if id, started, ok := progress(e.Update); ok {
			open[id] = started
		}
	}
	if turn != "" {
		t.Errorf("turn %q never ended", turn)
	}
	for id, started := range open {
		if started {
			t.Errorf("%s started and never ended", id)
		}
	}
}

// progress returns the ID of the part of a turn that u reports on, and
// whether the part is still in progress after u. A message and a thought
// share their IDs: a message can turn out to be a thought.
func progress(u acp.SessionUpdate) (id string, started, ok bool) {
	switch v := u.Variant().(type) {
	case acp.SessionUpdateAgentMessage:
		return "message " + string(v.MessageID), v.Content.IsZero(), true
	case acp.SessionUpdateAgentThought:
		return "message " + string(v.MessageID), v.Content.IsZero(), true
	case acp.SessionUpdateToolCallUpdate:
		status, ok := v.Status.Get()
		return "tool call " + string(v.ToolCallID), status == acp.ToolCallStatusPending || status == acp.ToolCallStatusInProgress, ok
	case acp.SessionUpdateCompactionUpdate:
		status, ok := v.Status.Get()
		return "compaction " + string(v.CompactionID), status == acp.CompactionStatusInProgress, ok
	}
	return "", false, false
}

// Lines describes each event in one line: the turn, the kind of the update,
// its ID and the facts that tell updates of one kind apart. For example:
//
//	turn-1 running input
//	turn-1 agent_message m1 start
//	turn-1 tool_call_update t1 completed
//	turn-1 end_turn
//	user_message input-1
func Lines(evs []protocol.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		parts := []string{e.TurnID, e.Update.Tag(), ID(e.Update)}
		switch u := e.Update.Variant().(type) {
		case acp.SessionUpdateStateUpdate:
			switch s := u.Value.Variant().(type) {
			case acp.StateUpdateRunning:
				parts[1] = s.Tag()
				parts = append(parts, string(protocol.CauseOf(s)))
			case acp.StateUpdateIdle:
				parts[1] = s.Value.Tag()
			}
		case acp.SessionUpdateAgentMessage:
			if u.Content.IsZero() {
				parts = append(parts, "start")
			}
		case acp.SessionUpdateAgentThought:
			if u.Content.IsZero() {
				parts = append(parts, "start")
			}
		case acp.SessionUpdateToolCallUpdate:
			parts = append(parts, string(u.Status.Or("")))
		case acp.SessionUpdateCompactionUpdate:
			parts = append(parts, string(u.Status.Or("")))
		case acp.SessionUpdateNotice:
			parts = append(parts, string(u.Severity), protocol.NoticeCode(u))
		}
		out[i] = strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " ")
	}
	return out
}

// ID returns the ID of the message, tool call or compaction that u reports
// on, and "" for other updates.
func ID(u acp.SessionUpdate) string {
	switch v := u.Variant().(type) {
	case acp.SessionUpdateUserMessage:
		return string(v.MessageID)
	case acp.SessionUpdateAgentMessage:
		return string(v.MessageID)
	case acp.SessionUpdateAgentThought:
		return string(v.MessageID)
	case acp.SessionUpdateAgentMessageChunk:
		return string(v.MessageID)
	case acp.SessionUpdateAgentThoughtChunk:
		return string(v.MessageID)
	case acp.SessionUpdateToolCallUpdate:
		return string(v.ToolCallID)
	case acp.SessionUpdateToolCallContentChunk:
		return string(v.ToolCallID)
	case acp.SessionUpdateCompactionUpdate:
		return string(v.CompactionID)
	}
	return ""
}

// TurnStarted matches the events that start a turn.
func TurnStarted(e protocol.Event) bool {
	_, ok := protocol.StateOf(e.Update).(acp.StateUpdateRunning)
	return ok
}

// TurnEnded matches the events that end a turn.
func TurnEnded(e protocol.Event) bool { return End(e) != nil }

// Tagged returns a predicate that matches the updates with the tag.
func Tagged[T ~string](tag T) func(protocol.Event) bool {
	return func(e protocol.Event) bool { return e.Update.Tag() == string(tag) }
}

// Call merges the updates of the tool call id in evs.
func Call(evs []protocol.Event, id string) (acp.SessionUpdateToolCallUpdate, bool) {
	var call acp.SessionUpdateToolCallUpdate
	found := false
	for _, e := range evs {
		if u, ok := e.Update.As[acp.SessionUpdateToolCallUpdate](); ok && string(u.ToolCallID) == id {
			call, found = protocol.MergeToolCall(call, u), true
		}
	}
	return call, found
}

// Text returns the text of a message, a thought or a chunk of one.
func Text(u acp.SessionUpdate) string {
	switch v := u.Variant().(type) {
	case acp.SessionUpdateUserMessage:
		return protocol.Text(v.Content.Or(nil))
	case acp.SessionUpdateAgentMessage:
		return protocol.Text(v.Content.Or(nil))
	case acp.SessionUpdateAgentThought:
		return protocol.Text(v.Content.Or(nil))
	case acp.SessionUpdateAgentMessageChunk:
		return protocol.Text([]acp.ContentBlock{v.Content})
	case acp.SessionUpdateAgentThoughtChunk:
		return protocol.Text([]acp.ContentBlock{v.Content})
	}
	return ""
}

// End returns how e ends a turn, and nil if e does not end one.
func End(e protocol.Event) acp.IdleStateUpdateVariant {
	idle, ok := protocol.StateOf(e.Update).(acp.StateUpdateIdle)
	if !ok {
		return nil
	}
	return idle.Value.Variant()
}

// Noticed returns a predicate that matches the notices with the code.
func Noticed(code string) func(protocol.Event) bool {
	return func(e protocol.Event) bool {
		n, ok := e.Update.As[acp.SessionUpdateNotice]()
		return ok && protocol.NoticeCode(n) == code
	}
}
