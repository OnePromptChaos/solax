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
	"github.com/austiecodes/solax/pkg/ir"
)

var update = flag.Bool("update", false, "rewrite golden IR files")

type Decoder interface {
	Decode(record []byte) ([]ir.Event, error)
}

func Transcript(kind ir.Kind, name string) string {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	return filepath.Join(root, "testdata", "transcripts", string(kind), name)
}

func Decode(t *testing.T, d Decoder, path string) []ir.Event {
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
	var out []ir.Event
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

func Replay(t *testing.T, d Decoder, path string) []ir.Event {
	t.Helper()
	evs := Decode(t, d, path)
	got, err := json.MarshalIndent(evs, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := path + ".ir.json"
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
		t.Errorf("IR differs from %s (run with -update after a review)\n--- got ---\n%s", golden, got)
	}
	return evs
}

func CheckTurns(t *testing.T, evs []ir.Event) {
	t.Helper()
	open := ""
	items := map[string]bool{}
	for i, e := range evs {
		switch e.Type {
		case ir.TurnStarted:
			if open != "" {
				t.Fatalf("event %d: turn %q started inside turn %q", i, e.TurnID, open)
			}
			open = e.TurnID
		case ir.TurnCompleted:
			if open == "" || e.TurnID != open {
				t.Fatalf("event %d: turn %q completed, open turn %q", i, e.TurnID, open)
			}
			open = ""
		case ir.ItemStarted:
			items[e.Item.ID] = true
		case ir.ItemCompleted:
			delete(items, e.Item.ID)
		}
	}
	if open != "" {
		t.Errorf("turn %q never completed", open)
	}
	for id := range items {
		t.Errorf("item %q started and never completed", id)
	}
}
