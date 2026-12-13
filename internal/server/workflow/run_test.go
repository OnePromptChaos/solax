package workflow

import (
	"context"
	jsonv2 "encoding/json/v2"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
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
	w, err = service.BeginExecution(ctx, w.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	rn := &run{id: w.ID, w: w, r: r, child: &childProcess{session: "runner"}}
	stream := updates{rn: rn}
	runCtx, stop := context.WithCancelCause(r.ctx)
	line := func(seq int, msg string) {
		t.Helper()
		notice := acp.SessionUpdateNotice{Severity: acp.NoticeSeverityInfo, Title: msg}
		if err := notice.Meta.Set(workflowrpc.LogKey, workflowrpc.Log{Seq: seq, Text: msg}); err != nil {
			t.Fatal(err)
		}
		params, err := jsonv2.Marshal(acp.UpdateSessionNotification{SessionID: "runner", Update: notice})
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.receive(runCtx, acprpc.Message{Method: acp.ClientMethodsSessionUpdate, Params: params}); err != nil {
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
