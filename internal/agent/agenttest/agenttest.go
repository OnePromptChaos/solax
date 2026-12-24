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

func progress(u acp.SessionUpdate) (id string, started, ok bool) {
	switch v := u.(type) {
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

func Lines(evs []protocol.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		parts := []string{e.TurnID, e.Update.Tag(), ID(e.Update)}
		switch u := e.Update.(type) {
		case acp.SessionUpdateStateUpdate:
			switch s := u.Value.(type) {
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

func ID(u acp.SessionUpdate) string {
	switch v := u.(type) {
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

func TurnStarted(e protocol.Event) bool {
	_, ok := protocol.StateOf(e.Update).(acp.StateUpdateRunning)
	return ok
}

func TurnEnded(e protocol.Event) bool { return End(e) != nil }

func Tagged[T ~string](tag T) func(protocol.Event) bool {
	return func(e protocol.Event) bool { return e.Update.Tag() == string(tag) }
}

func Call(evs []protocol.Event, id string) (acp.SessionUpdateToolCallUpdate, bool) {
	var call acp.SessionUpdateToolCallUpdate
	found := false
	for _, e := range evs {
		if u, ok := e.Update.(acp.SessionUpdateToolCallUpdate); ok && string(u.ToolCallID) == id {
			call, found = protocol.MergeToolCall(call, u), true
		}
	}
	return call, found
}

func Text(u acp.SessionUpdate) string {
	switch v := u.(type) {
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

func End(e protocol.Event) acp.IdleStateUpdate {
	idle, ok := protocol.StateOf(e.Update).(acp.StateUpdateIdle)
	if !ok {
		return nil
	}
	return idle.Value
}

func Noticed(code string) func(protocol.Event) bool {
	return func(e protocol.Event) bool {
		n, ok := e.Update.(acp.SessionUpdateNotice)
		return ok && protocol.NoticeCode(n) == code
	}
}
