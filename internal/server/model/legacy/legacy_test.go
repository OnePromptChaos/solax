package legacy

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

var update = flag.Bool("update", false, "rewrite testdata/current.jsonl")

// The fixtures hold one session in the layouts of earlier versions. The
// v1.jsonl events come from the code of commit 1332836. first_acp.jsonl is the
// same session that the code of commit 9f14414 read and wrote again, and
// c41c0d5.jsonl the same session in the layout of commit c41c0d5.
func TestConvert(t *testing.T) {
	got := convertFile(t, "testdata/v1.jsonl")
	for _, name := range []string{"first_acp.jsonl", "c41c0d5.jsonl"} {
		if other := convertFile(t, "testdata/"+name); !bytes.Equal(got, other) {
			t.Errorf("v1.jsonl and %s convert to different events:\n--- v1 ---\n%s\n--- %s ---\n%s", name, got, name, other)
		}
	}
	const golden = "testdata/current.jsonl"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("converted events differ from %s (run with -update after a review)\n--- got ---\n%s", golden, got)
	}
}

func TestConvertKeepsCurrentEvents(t *testing.T) {
	for line := range bytes.Lines(readFile(t, "testdata/current.jsonl")) {
		line = bytes.TrimSuffix(line, []byte("\n"))
		if err := acp.Validate[acp.UpdateSessionNotification](line); err != nil {
			t.Errorf("invalid ACP notification: %v: %s", err, line)
		}
		evs, err := Convert(line)
		if err != nil || len(evs) != 1 {
			t.Fatalf("Convert(%s) = %d events (%v), want 1", line, len(evs), err)
		}
		if again, _ := json.Marshal(evs[0]); !bytes.Equal(again, line) {
			t.Errorf("Convert changed a current event\n got: %s\nwant: %s", again, line)
		}
	}
}

func TestConvertRejectsUnknownV1Events(t *testing.T) {
	for _, payload := range []string{
		`{"seq":1,"session_id":"s","type":"turn.paused"}`,
		`{"seq":1,"session_id":"s","type":"item.completed","item":{"id":"i","kind":"image"}}`,
		`not json`,
	} {
		if evs, err := Convert([]byte(payload)); err == nil {
			t.Errorf("Convert(%s) = %d events, want an error", payload, len(evs))
		}
	}
}

func convertFile(t *testing.T, path string) []byte {
	t.Helper()
	var out bytes.Buffer
	for line := range bytes.Lines(readFile(t, path)) {
		evs, err := Convert(line)
		if err != nil {
			t.Fatalf("Convert(%s): %v", line, err)
		}
		for _, e := range evs {
			b, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			out.Write(b)
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
