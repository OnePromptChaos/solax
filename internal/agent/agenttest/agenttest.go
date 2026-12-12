package agenttest

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
		if decoded.Type() != e.Type() || decoded.TurnID != e.TurnID {
			t.Fatalf("event %d: %s changed to %s", i, e.Type(), decoded.Type())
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
	open := ""
	items := map[string]bool{}
	for i, e := range evs {
		switch e.Type() {
		case protocol.TurnStarted:
			if open != "" {
				t.Fatalf("event %d: turn %q started inside turn %q", i, e.TurnID, open)
			}
			open = e.TurnID
		case protocol.TurnCompleted:
			if open == "" || e.TurnID != open {
				t.Fatalf("event %d: turn %q completed, open turn %q", i, e.TurnID, open)
			}
			open = ""
		case protocol.ItemStarted:
			items[e.Item().ID] = true
		case protocol.ItemCompleted:
			delete(items, e.Item().ID)
		}
	}
	if open != "" {
		t.Errorf("turn %q never completed", open)
	}
	for id := range items {
		t.Errorf("item %q started and never completed", id)
	}
}
