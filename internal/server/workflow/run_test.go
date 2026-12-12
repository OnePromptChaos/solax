package workflow

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/js"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
)

func TestStoppedRunWritesNoLog(t *testing.T) {
	ctx := context.Background()
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { model.Close() })
	owner, err := service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	w := model.Workflow{ID: model.NewIDAt(model.PrefixWorkflow, now), OwnerID: owner.ID, RequestedBy: model.AuthorHuman,
		Source: "x", State: model.WorkflowRunning, CreatedAt: now, UpdatedAt: now}
	if err := model.Write.SaveWorkflow(ctx, model.SaveWorkflowParams(w)); err != nil {
		t.Fatal(err)
	}
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(r.Close)
	rn := &run{id: w.ID, r: r}
	runCtx, stop := context.WithCancelCause(r.ctx)
	line := func(seq int, msg string) {
		t.Helper()
		b, _ := json.Marshal(msg)
		if _, err := rn.log(runCtx, js.Call{Seq: seq, Args: []json.RawMessage{b}}); err != nil {
			t.Fatal(err)
		}
	}

	line(1, "phase: Code")
	stop(errStopped)
	line(2, "parallel item 0 failed: workflow: stopped")
	line(3, "updated 2 packages")
	got, err := model.Read.GetWorkflow(ctx, w.ID)
	if err != nil || got.Logs != "phase: Code" || got.LogSeq != 1 {
		t.Fatalf("logs = %q (seq %d), %v; want only the line from before the stop", got.Logs, got.LogSeq, err)
	}
}
