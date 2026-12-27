package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/workflowrunner"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMain(m *testing.M) {
	if workflowrunner.RunCommand() {
		return
	}
	m.Run()
}

func waitForRun(t *testing.T, c *client.Client, id string, state protocol.WorkflowState) protocol.Workflow {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		item, err := c.Workflow(t.Context(), id)
		if err != nil || item.Run == nil {
			t.Fatalf("workflow %s: %v, %v", id, item, err)
		}
		if item.Run.State == state {
			return *item.Run
		}
		if item.Run.State.Terminal() || time.Now().After(deadline) {
			t.Fatalf("expected %s, got %+v", state, item.Run)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAnswerWorkflowByStep(t *testing.T) {
	c, _ := cliServer(t)
	file := filepath.Join(t.TempDir(), "ship.ts")
	const src = `export async function run(wf, args) {
  const result = await wf.ask(args.prompt, ["yes", "no"]);
  return result.choice + " " + result.text;
}`
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	w := runJSON[protocol.Workflow](t, "workflow", "run", file, "--args", `{"prompt":"Ship?"}`)
	waiting := waitForRun(t, c, w.ID, protocol.WorkflowWaiting)
	if len(waiting.Steps) != 1 {
		t.Fatalf("steps = %+v", waiting.Steps)
	}
	key := waiting.Steps[0].Key
	out, err := run(t, "workflow", "list", w.ID)
	if err != nil || !strings.Contains(out, key) || !strings.Contains(out, "Ship? [yes | no]") {
		t.Fatalf("list = %q, %v", out, err)
	}
	if _, err := run(t, "workflow", "answer", w.ID, "yes"); err == nil {
		t.Fatal("accepted an answer without a step key")
	}
	if _, err := run(t, "workflow", "answer", w.ID, "--step", key, "maybe"); err == nil {
		t.Fatal("accepted an invalid choice")
	}
	answer := runJSON[protocol.Workflow](t, "workflow", "answer", w.ID, "--step", key, "yes", "--text", "after lunch")
	if answer.ID != w.ID {
		t.Fatalf("answer = %+v", answer)
	}
	done := waitForRun(t, c, w.ID, protocol.WorkflowDone)
	if string(done.Result) != `"yes after lunch"` {
		t.Fatalf("result = %s", done.Result)
	}
	next := runJSON[protocol.Workflow](t, "workflow", "run", "--resume", w.ID)
	waitForRun(t, c, next.ID, protocol.WorkflowWaiting)
	if cancelled := runJSON[protocol.Workflow](t, "workflow", "cancel", next.ID); cancelled.State != protocol.WorkflowCancelled {
		t.Fatalf("cancelled = %+v", cancelled)
	}
}
