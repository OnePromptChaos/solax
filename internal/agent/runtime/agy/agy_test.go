package agy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/pkg/ir"
)

func fakeAgy(t *testing.T) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "1.5.25"
  exit 0
fi
echo "$@" >> "` + argsFile + `"
turn=0
while IFS= read -r line; do
  turn=$((turn + 1))
  if [ "$turn" -eq 1 ]; then
    printf '%s\n' '{"event":"init","conversation_id":"conv-fake","init":{"cwd":"/tmp","permission_mode":"always-proceed"}}'
  fi
  printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-fake","step_index":0,"state":"DONE","step_type":"user_input"}}'
  printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-fake","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"ok-'"$turn"'\n"}}'
  printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-fake","status":"SUCCESS","response":"ok-'"$turn"'\n","num_turns":'"$turn"'}}'
done
`
	bin = filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile
}

func TestSessionEndToEndAndReset(t *testing.T) {
	bin, argsFile := fakeAgy(t)
	rt := New(Config{Binary: bin, StateDir: t.TempDir()})
	probe, err := rt.Probe(context.Background())
	if err != nil || !probe.OK || probe.Version != "1.5.25" {
		t.Fatalf("probe = %+v, %v", probe, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := rt.Start(ctx, agent.SessionSpec{
		SessionID:    "ses_agy_1",
		Dir:          t.TempDir(),
		Model:        "gemini-4-carbon-medium",
		Instructions: "Follow Solax worker rules.",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	if _, err := sess.Send(ctx, ir.Input{Mode: ir.ModePrompt, Ref: "r1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	var firstAnswer string
	for firstAnswer == "" {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for turn")
		case e := <-sess.Events():
			if e.Type == ir.TurnCompleted && e.Turn != nil && e.Turn.Answer != nil {
				firstAnswer = *e.Turn.Answer
			}
		}
	}
	if firstAnswer != "ok-1" {
		t.Fatalf("firstAnswer = %q, want ok-1", firstAnswer)
	}
	if got := sess.Ref(); got.Kind != ir.KindAgy || got.NativeID != "conv-fake" {
		t.Fatalf("ref = %+v", got)
	}

	acc, err := sess.Send(ctx, ir.Input{Mode: ir.ModeCommand, Text: "/model"})
	if err != nil || !acc.Handled {
		t.Fatalf("/model = %+v, %v", acc, err)
	}

	acc, err = sess.Send(ctx, ir.Input{Mode: ir.ModeCommand, Text: "/clear"})
	if err != nil || !acc.Handled {
		t.Fatalf("/clear = %+v, %v", acc, err)
	}

	b, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := string(b)
	for _, want := range []string{"--input-format stream-json", "--output-format stream-json", "--dangerously-skip-permissions", "--add-dir"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	if strings.Contains(args, "--agent ") {
		t.Errorf("args %q should not pass --agent", args)
	}
}
