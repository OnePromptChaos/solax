package desktop

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func projectionDB(t *testing.T) (*model.Store, *service.Service, time.Time) {
	t.Helper()
	ctx := t.Context()
	store, err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	at := time.Date(2026, 11, 4, 10, 11, 12, 123456789, time.UTC)
	err = store.Atomic(ctx, func(tx *model.Queries) error {
		return errors.Join(
			tx.CreateOwner(ctx, "o", at),
			tx.CreateOwner(ctx, "outside", at),
			tx.SaveMachine(ctx, model.SaveMachineParams{ID: "machine", OwnerID: "o", State: model.MachineApproved}),
			tx.SaveMachine(ctx, model.SaveMachineParams{ID: "outside-machine", OwnerID: "outside", State: model.MachineApproved, TokenHash: "h-out"}),
			tx.SaveBot(ctx, model.SaveBotParams{ID: "a", MachineID: "machine", Name: "coder", Runtime: protocol.KindClaude}),
			tx.SaveBot(ctx, model.SaveBotParams{ID: "a-out", MachineID: "outside-machine", Name: "coder", Runtime: protocol.KindClaude}),
			tx.SaveProject(ctx, model.SaveProjectParams{ID: "p", OwnerID: "o", Kind: model.SourceLocal, Path: "/code", MachineID: "machine"}),
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, service.New(store, nil, nil), at
}

func TestListRootsWithTiedTimestamps(t *testing.T) {
	ctx := t.Context()
	store, svc, at := projectionDB(t)
	if err := store.Atomic(ctx, func(tx *model.Queries) error {
		for i := range rootsPerPage + 1 {
			if err := tx.SaveTask(ctx, model.SaveTaskParams{
				OwnerID: "o", ID: fmt.Sprintf("t-%03d", i), TargetKind: protocol.TargetBot, BotID: "a",
				MachineID: "machine", Runtime: protocol.KindClaude, RequestedBy: model.AuthorHuman,
				State: model.TaskDone, UpdatedAt: at, CreatedAt: at,
			}); err != nil {
				return err
			}
		}
		return errors.Join(
			tx.SaveTask(ctx, model.SaveTaskParams{
				OwnerID: "outside", ID: "hidden", TargetKind: protocol.TargetBot, BotID: "a-out",
				MachineID: "outside-machine", Runtime: protocol.KindClaude, RequestedBy: model.AuthorHuman,
				State: model.TaskDone, UpdatedAt: at, CreatedAt: at,
			}),
			tx.SaveTask(ctx, model.SaveTaskParams{
				OwnerID: "o", ID: "private", TargetKind: protocol.TargetBot, BotID: "a",
				MachineID: "machine", Runtime: protocol.KindClaude, RequestedBy: model.AuthorDelegate,
				ParentSessionID: "task/t-000", State: model.TaskDone, UpdatedAt: at, CreatedAt: at,
			}),
			tx.SaveTask(ctx, model.SaveTaskParams{
				OwnerID: "o", ID: "zzz-direct", TargetKind: protocol.TargetBot, BotID: "a",
				MachineID: "machine", Runtime: protocol.KindClaude, ProjectID: "p", Number: 19,
				RequestedBy: model.AuthorHuman, State: model.TaskRunning, UpdatedAt: at, CreatedAt: at.Add(-time.Minute),
			}),
		)
	}); err != nil {
		t.Fatal(err)
	}
	first, err := listSessionRoots(ctx, svc, "o", "", acp.ListSessionsRequest{})
	if err != nil || len(first.Sessions) != rootsPerPage || first.NextCursor == nil || first.Sessions[0].SessionID != "task/zzz-direct" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	last, err := listSessionRoots(ctx, svc, "o", "", acp.ListSessionsRequest{Cursor: first.NextCursor})
	if err != nil || len(last.Sessions) != 2 || last.NextCursor != nil || last.Sessions[1].SessionID != "task/t-000" {
		t.Fatalf("last page = %+v, %v", last, err)
	}
	oldest, ok, err := last.Sessions[1].Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || oldest.ReadOnly || *last.Sessions[1].UpdatedAt != at.Format(time.RFC3339Nano) {
		t.Errorf("oldest task = %+v, %v", oldest, err)
	}
	cwd := acp.AbsolutePath("/code")
	filtered, err := listSessionRoots(ctx, svc, "o", "", acp.ListSessionsRequest{Cwd: &cwd})
	if err != nil || len(filtered.Sessions) != 1 || filtered.Sessions[0].Cwd != cwd {
		t.Fatalf("filtered = %+v, %v", filtered, err)
	}
	obj, ok, err := filtered.Sessions[0].Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || obj.Kind != "task" || obj.Code != "T-19" || obj.ID != "zzz-direct" || obj.ProjectID != "p" ||
		obj.TargetKind != protocol.TargetBot || obj.Runtime != protocol.KindClaude || obj.MachineID != "machine" ||
		obj.BotID != "a" || obj.Bot != "coder" || obj.RequestedBy != "human" || obj.State != "running" || !obj.CreatedAt.Equal(at.Add(-time.Minute)) {
		t.Errorf("task metadata = %+v, %v", obj, err)
	}
	bad := acp.SessionListCursor("not-a-cursor")
	if _, err := listSessionRoots(ctx, svc, "o", "", acp.ListSessionsRequest{Cursor: &bad}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("invalid cursor: %v", err)
	}
}

func TestProjectionTreeAndMirroredResults(t *testing.T) {
	ctx := t.Context()
	store, svc, at := projectionDB(t)
	workflow := model.SaveWorkflowParams{
		OwnerID: "o", ID: "w", ParentSessionID: "task/root", RequestedBy: model.AuthorDelegate,
		Title: "Build", State: model.WorkflowWaiting, CreatedAt: at, UpdatedAt: at,
	}
	err := store.Atomic(ctx, func(tx *model.Queries) error {
		if err := tx.SaveTask(ctx, model.SaveTaskParams{
			OwnerID: "o", ID: "root", TargetKind: protocol.TargetBot, BotID: "a",
			MachineID: "machine", Runtime: protocol.KindClaude, RequestedBy: model.AuthorHuman,
			State: model.TaskDone, CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			return err
		}
		if err := tx.SaveWorkflow(ctx, workflow); err != nil {
			return err
		}
		if err := tx.SaveTask(ctx, model.SaveTaskParams{
			OwnerID: "o", ID: "t", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude,
			WorkflowID: "w", Number: 42, RequestedBy: model.AuthorWorkflow, State: model.TaskRunning, UpdatedAt: at, CreatedAt: at,
		}); err != nil {
			return err
		}
		_, err := tx.ClaimStep(ctx, model.ClaimStepParams{
			WorkflowID: "w", Key: "test", Seq: 1, Kind: "task", TargetID: "t", State: model.StepPending,
			CreatedAt: at, UpdatedAt: at,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readSessionTree(ctx, svc, "outside", "", "task/root", nil); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("cross-owner read: %v", err)
	}
	if _, err := readSessionTree(ctx, svc, "o", "", "workflow/w", nil); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("resumed child directly: %v", err)
	}
	nodes, err := readSessionTree(ctx, svc, "o", "", "task/root", nil)
	if err != nil || len(nodes) != 3 {
		t.Fatalf("tree = %+v, %v", nodes, err)
	}
	root, run, task := nodes[0], nodes[1], nodes[2]
	if run.ParentID != root.ID || task.ParentID != run.ID || run.High != 1 || len(run.Events) != 0 {
		t.Fatalf("wrong hierarchy or unsolicited history: %+v", nodes)
	}
	bg := root.State.(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateEndTurn).Background
	if len(bg) != 1 || bg[0].(acp.BackgroundWorkSubagent).SessionID != "workflow/w" {
		t.Errorf("root background = %+v", bg)
	}
	if bg := run.State.(acp.StateUpdateRequiresAction).Background; bg == nil || len(bg) != 0 {
		t.Errorf("workflow background = %+v, want an empty list", bg)
	}
	replayed, current := task.association(true), task.association(false)
	caps, hasCaps := current.Capabilities.Get()
	if !replayed.State.IsZero() || !replayed.Capabilities.IsZero() || !hasCaps || caps.Cancel == nil || task.ReadOnly || current.State.Or(nil).Tag() != "running" {
		t.Fatalf("child replay / current = %+v / %+v", replayed, current)
	}
	workflow.State, workflow.Result = model.WorkflowDone, `"ready"`
	err = store.Atomic(ctx, func(tx *model.Queries) error {
		if _, err := tx.CompleteStep(ctx, model.CompleteStepParams{
			WorkflowID: "w", Kind: "task", Key: "test", OutputJSON: `{"result":"built"}`, UpdatedAt: at,
		}); err != nil {
			return err
		}
		return tx.SaveWorkflow(ctx, workflow)
	})
	if err != nil {
		t.Fatal(err)
	}
	live, err := readSessionTree(ctx, svc, "o", "", "task/root", map[string]uint64{run.ID: run.High})
	if err != nil || len(live[1].Events) != 3 || len(live[2].Events) != 1 {
		t.Fatalf("live = %+v, %v", live, err)
	}
	stepIn := live[1].Events[1].Update.(acp.SessionUpdateSessionMessage)
	stepOut := live[2].Events[0].Update.(acp.SessionUpdateSessionMessage)
	if stepIn.SenderSessionID.Or("") != "task/t" || stepIn.RecipientSessionID.Or("") != "workflow/w" ||
		stepIn.SenderMessageID.Or("") != stepOut.MessageID || stepOut.RecipientMessageID.Or("") != stepIn.MessageID ||
		protocol.Text(stepIn.Content.Or(nil)) != "built" || !reflect.DeepEqual(stepIn.Content, stepOut.Content) {
		t.Errorf("linked task messages = %+v, %+v", stepIn, stepOut)
	}
	if bg := live[0].State.(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateEndTurn).Background; bg == nil || len(bg) != 0 {
		t.Errorf("background after completion = %+v", bg)
	}
	replay, err := readSessionTree(ctx, svc, "o", "", "task/root", map[string]uint64{})
	if err != nil || !reflect.DeepEqual(replay[1].Events[1:], live[1].Events) {
		t.Fatalf("replay diverged: %+v, %v", replay, err)
	}

	if err := store.Write.SaveTask(ctx, model.SaveTaskParams{
		OwnerID: "o", ID: "other", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude,
		ParentSessionID: "task/root", RequestedBy: model.AuthorDelegate, CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	roots, err := listSessionRoots(ctx, svc, "o", root.ID, acp.ListSessionsRequest{})
	if err != nil || len(roots.Sessions) != 2 {
		t.Fatalf("delegate roots = %+v, %v", roots, err)
	}
	for _, info := range roots.Sessions {
		obj, ok, err := info.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		if err != nil || !ok || obj.RootID != string(info.SessionID) || obj.ParentID != "" {
			t.Errorf("delegate root metadata = %+v, %v", obj, err)
		}
	}
	private, err := readSessionTree(ctx, svc, "o", root.ID, run.ID, map[string]uint64{})
	if err != nil || len(private) != 2 || private[0].ID != run.ID || private[1].ID != task.ID ||
		private[0].ParentID != "" || private[1].ParentID != run.ID || private[1].RootID != run.ID ||
		!reflect.DeepEqual(private[0].Events, replay[1].Events) || !reflect.DeepEqual(private[1].Events, replay[2].Events) {
		t.Fatalf("delegate tree = %+v, %v", private, err)
	}
	status, err := getSessionNode(ctx, svc, "o", root.ID, task.ID)
	if err != nil || !reflect.DeepEqual(status.Info, private[1].Info) {
		t.Fatalf("delegate child status = %+v, %v", status, err)
	}
	for _, id := range []string{root.ID, task.ID} {
		if _, err := readSessionTree(ctx, svc, "o", root.ID, id, nil); !errors.Is(err, errs.ErrNotFound) {
			t.Errorf("delegate resumed %s as a root: %v", id, err)
		}
	}
	if _, err := getSessionNode(ctx, svc, "o", root.ID, root.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Errorf("delegate read its parent session: %v", err)
	}
}

func TestPublicRuntimeSequenceAndRollback(t *testing.T) {
	ctx := t.Context()
	store, svc, at := projectionDB(t)
	if err := store.Atomic(ctx, func(tx *model.Queries) error {
		return errors.Join(
			tx.SaveSession(ctx, model.SaveSessionParams{ID: "runtime", TaskID: "t", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, State: protocol.SessionBusy, UpdatedAt: at}),
			tx.SaveTask(ctx, model.SaveTaskParams{
				OwnerID: "o", ID: "t", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, SessionID: "runtime", RequestedBy: model.AuthorHuman,
				State: model.TaskRunning, CreatedAt: at, UpdatedAt: at,
			}),
			tx.SaveACPPrompt(ctx, model.SaveACPPromptParams{OwnerID: "o", SessionID: "task/t", MessageID: "input", Text: "hello", CreatedAt: at}),
		)
	}); err != nil {
		t.Fatal(err)
	}
	ev := protocol.NewEvent("turn", protocol.UserMessage("input", "hello"))
	ev.SessionID, ev.At, ev.Seq = "runtime", at, 21
	rollback := errors.New("rollback")
	if err := store.Atomic(ctx, func(tx *model.Queries) error {
		if _, err := tx.AddSessionEvent(ctx, ev); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rollback: %v", err)
	}
	peek, err := readSessionTree(ctx, svc, "o", "", "task/t", nil)
	if err != nil || peek[0].High != 1 || len(peek[0].Events) != 0 {
		t.Fatalf("uncommitted data on resume: %+v, %v", peek, err)
	}
	for _, want := range []bool{true, false} {
		if added, err := store.Write.AddSessionEvent(ctx, ev); err != nil || added != want {
			t.Fatalf("duplicate runtime event: added %v, %v", added, err)
		}
	}
	ev.Seq++
	ev.Update = acp.SessionUpdateToolCallUpdate{ToolCallID: "tool", Title: optional.Null[string]()}
	if _, err := store.Write.AddSessionEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	nodes, err := readSessionTree(ctx, svc, "o", "", "task/t", map[string]uint64{})
	if err != nil || nodes[0].High != 3 || len(nodes[0].Events) != 3 {
		t.Fatalf("events = %+v, %v", nodes, err)
	}
	events := nodes[0].Events
	accepted := events[0].Update.(acp.SessionUpdateUserMessage)
	echo := events[1].Update.(acp.SessionUpdateUserMessage)
	if accepted.MessageID != "input" || echo.MessageID != accepted.MessageID || !echo.Content.IsZero() || protocol.Text(accepted.Content.Or(nil)) != "hello" {
		t.Fatalf("accepted and echoed prompt = %+v and %+v", accepted, echo)
	}
	tool := events[2].Update.(acp.SessionUpdateToolCallUpdate)
	if !tool.Title.IsNull() || !tool.Kind.IsZero() || events[2].Seq != 3 {
		t.Errorf("tool patch = %+v, want title null and absent kind", events[2])
	}
	ev.Update = protocol.MessageChunk("reply", "A")
	chunk, ok := liveEvent(nodes[0], ev)
	if !ok || chunk.Seq != 0 || chunk.SessionID != "task/t" {
		t.Fatalf("live chunk = %+v, %v", chunk, ok)
	}
	ev.SessionID = "other-runtime"
	if _, ok := liveEvent(nodes[0], ev); ok {
		t.Error("accepted chunk from the wrong runtime")
	}
}

func TestProjectionEmitsUpdatedTaskTitle(t *testing.T) {
	ctx := t.Context()
	store, svc, at := projectionDB(t)
	task := model.SaveTaskParams{
		OwnerID: "o", ID: "t-title", TargetKind: protocol.TargetBot, BotID: "a",
		MachineID: "machine", Runtime: protocol.KindClaude, ProjectID: "p", Number: 7,
		RequestedBy: model.AuthorHuman, Title: "hello!", State: model.TaskDone,
		CreatedAt: at, UpdatedAt: at,
	}
	if err := store.Write.SaveTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	node1, err := getSessionNode(ctx, svc, "o", "", "task/t-title")
	if err != nil || node1.Info.Title == nil || *node1.Info.Title != "hello!" {
		t.Fatalf("initial node = %+v, %v", node1.Info, err)
	}
	task.Title = "Fix WebSocket Reconnect"
	task.UpdatedAt = at.Add(time.Second)
	if err := store.Write.SaveTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	node2, err := getSessionNode(ctx, svc, "o", "", "task/t-title")
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(node1.Info, node2.Info) {
		t.Fatal("expected sessionNode.Info to change after title update")
	}
	u := infoUpdate(node2)
	if u.Title.Or("") != "Fix WebSocket Reconnect" {
		t.Fatalf("infoUpdate title = %q, want %q", u.Title.Or(""), "Fix WebSocket Reconnect")
	}
}
