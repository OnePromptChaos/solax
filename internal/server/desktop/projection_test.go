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
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func projectionDB(t *testing.T) time.Time {
	t.Helper()
	ctx := t.Context()
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { model.Close() })
	at := time.Date(2026, 11, 4, 10, 11, 12, 123456789, time.UTC)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		return errors.Join(
			tx.CreateOwner(ctx, "o", at),
			tx.CreateOwner(ctx, "outside", at),
			tx.SaveMachine(ctx, model.SaveMachineParams{ID: "machine", OwnerID: "o", State: model.MachineApproved}),
			tx.SaveBot(ctx, model.SaveBotParams{ID: "a", MachineID: "machine", Name: "coder", Runtime: protocol.KindClaude}),
			tx.SaveProject(ctx, model.SaveProjectParams{ID: "p", OwnerID: "o", Kind: model.SourceLocal, Path: "/code", MachineID: "machine"}),
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestListRootsWithTiedTimestamps(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	if err := model.Atomic(ctx, func(tx *model.Queries) error {
		for i := range rootsPerPage + 1 {
			if err := tx.CreateChat(ctx, model.CreateChatParams{
				OwnerID: "o", ID: fmt.Sprintf("c-%03d", i), UpdatedAt: at, CreatedAt: at,
			}); err != nil {
				return err
			}
		}
		return errors.Join(
			tx.CreateChat(ctx, model.CreateChatParams{OwnerID: "outside", ID: "hidden", UpdatedAt: at, CreatedAt: at}),
			tx.SaveTask(ctx, model.SaveTaskParams{OwnerID: "o", ID: "private", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, RequestedBy: model.AuthorSuper, ChatID: "c-000", UpdatedAt: at, CreatedAt: at}),
			tx.SaveTask(ctx, model.SaveTaskParams{OwnerID: "o", ID: "direct", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, ProjectID: "p", Number: 19,
				RequestedBy: model.AuthorHuman, State: model.TaskRunning, UpdatedAt: at, CreatedAt: at.Add(-time.Minute)}),
		)
	}); err != nil {
		t.Fatal(err)
	}
	first, err := listSessionRoots(ctx, "o", "", acp.ListSessionsRequest{})
	if err != nil || len(first.Sessions) != rootsPerPage || first.NextCursor == nil || first.Sessions[0].SessionID != "task/direct" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	last, err := listSessionRoots(ctx, "o", "", acp.ListSessionsRequest{Cursor: first.NextCursor})
	if err != nil || len(last.Sessions) != 2 || last.NextCursor != nil || last.Sessions[1].SessionID != "chat/c-000" {
		t.Fatalf("last page = %+v, %v", last, err)
	}
	def, ok, err := last.Sessions[1].Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || def.Default || !def.ReadOnly || *last.Sessions[1].UpdatedAt != at.Format(time.RFC3339Nano) {
		t.Errorf("default chat = %+v, %v", def, err)
	}
	cwd := acp.AbsolutePath("/code")
	filtered, err := listSessionRoots(ctx, "o", "", acp.ListSessionsRequest{Cwd: &cwd})
	if err != nil || len(filtered.Sessions) != 1 || filtered.Sessions[0].Cwd != cwd {
		t.Fatalf("filtered = %+v, %v", filtered, err)
	}
	obj, ok, err := filtered.Sessions[0].Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || obj.Kind != "task" || obj.Code != "T-19" || obj.ID != "direct" || obj.ProjectID != "p" ||
		obj.TargetKind != protocol.TargetBot || obj.Runtime != protocol.KindClaude || obj.MachineID != "machine" ||
		obj.BotID != "a" || obj.Bot != "coder" || obj.RequestedBy != "human" || obj.State != "running" || !obj.CreatedAt.Equal(at.Add(-time.Minute)) {
		t.Errorf("task metadata = %+v, %v", obj, err)
	}
	bad := acp.SessionListCursor("not-a-cursor")
	if _, err := listSessionRoots(ctx, "o", "", acp.ListSessionsRequest{Cursor: &bad}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("invalid cursor: %v", err)
	}
}

func TestProjectionTreeAndMirroredResults(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	workflow := model.SaveWorkflowParams{
		OwnerID: "o", ID: "w", ChatID: "c", RequestedBy: model.AuthorSuper,
		Title: "Build", State: model.WorkflowWaiting, CreatedAt: at, UpdatedAt: at,
	}
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		if err := tx.CreateChat(ctx, model.CreateChatParams{OwnerID: "o", ID: "c", UpdatedAt: at, CreatedAt: at}); err != nil {
			return err
		}
		if err := tx.SaveWorkflow(ctx, workflow); err != nil {
			return err
		}
		if err := tx.SaveTask(ctx, model.SaveTaskParams{
			OwnerID: "o", ID: "t", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, WorkflowID: "w", ChatID: "c", Number: 42,
			RequestedBy: model.AuthorWorkflow, State: model.TaskRunning, UpdatedAt: at, CreatedAt: at,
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
	if _, err := readSessionTree(ctx, "outside", "", "chat/c", nil); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("cross-owner read: %v", err)
	}
	if _, err := readSessionTree(ctx, "o", "", "workflow/w", nil); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("resumed child directly: %v", err)
	}
	nodes, err := readSessionTree(ctx, "o", "", "chat/c", nil)
	if err != nil || len(nodes) != 3 {
		t.Fatalf("tree = %+v, %v", nodes, err)
	}
	root, run, task := nodes[0], nodes[1], nodes[2]
	if run.ParentID != root.ID || task.ParentID != run.ID || run.High != 1 || len(run.Events) != 0 {
		t.Fatalf("wrong hierarchy or unsolicited history: %+v", nodes)
	}
	bg := root.State.(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateEndTurn).Background
	if len(bg) != 1 || bg[0].(acp.BackgroundWorkSubagent).SessionID != "workflow/w" {
		t.Errorf("chat background = %+v", bg)
	}
	if bg := run.State.(acp.StateUpdateRequiresAction).Background; bg == nil || len(bg) != 0 {
		t.Errorf("workflow background = %+v, want an empty list", bg)
	}
	replayed, current := task.association(true), task.association(false)
	caps, hasCaps := current.Capabilities.Get()
	if !replayed.State.IsZero() || !replayed.Capabilities.IsZero() || !hasCaps || caps.Cancel != nil || !task.ReadOnly || current.State.Or(nil).Tag() != "running" {
		t.Fatalf("child replay / current = %+v / %+v", replayed, current)
	}
	workflow.State, workflow.Result = model.WorkflowDone, `"ready"`
	var meta acp.Meta
	if err := meta.Set(protocol.ACPChildKey, protocol.Child{Kind: protocol.ChildWorkflow, State: "done"}); err != nil {
		t.Fatal(err)
	}
	child := acp.SessionUpdateSessionMessage{
		MessageID: "msg", SenderMessageID: optional.Of(acp.MessageID("report/msg")),
		SenderSessionID: optional.Of(acp.SessionID("workflow/w")), RecipientSessionID: optional.Of(acp.SessionID("chat/c")),
		Content: optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: workflow.Result}}), Meta: optional.Of(meta),
	}
	err = model.Atomic(ctx, func(tx *model.Queries) error {
		if _, err := tx.CompleteStep(ctx, model.CompleteStepParams{
			WorkflowID: "w", Kind: "task", Key: "test", OutputJSON: `{"result":"built"}`, UpdatedAt: at,
		}); err != nil {
			return err
		}
		if err := tx.SaveWorkflow(ctx, workflow); err != nil {
			return err
		}
		_, err := tx.AppendMessage(ctx, model.Message{
			ID: "msg", OwnerID: "o", ChatID: "c", AuthorKind: model.AuthorSystem,
			Kind: model.MessageSystem, Text: "Ready", Payload: model.MessagePayload{Update: child}, CreatedAt: at,
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	live, err := readSessionTree(ctx, "o", "", "chat/c", map[string]uint64{run.ID: run.High})
	if err != nil || len(live[0].Events) != 1 || len(live[1].Events) != 4 || len(live[2].Events) != 1 {
		t.Fatalf("live = %+v, %v", live, err)
	}
	in := live[0].Events[0].Update.(acp.SessionUpdateSessionMessage)
	out := live[1].Events[3].Update.(acp.SessionUpdateSessionMessage)
	if !reflect.DeepEqual(in, child) || !out.SenderMessageID.IsZero() ||
		in.SenderMessageID.Or("") != out.MessageID || out.RecipientMessageID.Or("") != in.MessageID ||
		out.SenderSessionID.Or("") != "workflow/w" || out.RecipientSessionID.Or("") != "chat/c" ||
		protocol.Text(out.Content.Or(nil)) != workflow.Result || !reflect.DeepEqual(in.Meta, out.Meta) {
		t.Errorf("linked messages = %+v, %+v", in, out)
	}
	stepIn := live[1].Events[1].Update.(acp.SessionUpdateSessionMessage)
	stepOut := live[2].Events[0].Update.(acp.SessionUpdateSessionMessage)
	if stepIn.SenderSessionID.Or("") != "task/t" || stepIn.RecipientSessionID.Or("") != "workflow/w" ||
		stepIn.SenderMessageID.Or("") != stepOut.MessageID || stepOut.RecipientMessageID.Or("") != stepIn.MessageID ||
		protocol.Text(stepIn.Content.Or(nil)) != "built" || !reflect.DeepEqual(stepIn.Content, stepOut.Content) {
		t.Errorf("linked task messages = %+v, %+v", stepIn, stepOut)
	}
	if ev := live[0].Events[0]; ev.Meta["solax.dev/message"] != nil || !ev.At.Equal(at) {
		t.Errorf("report metadata = %+v, time = %v", ev.Meta, ev.At)
	}
	if bg := live[0].State.(acp.StateUpdateIdle).Value.(acp.IdleStateUpdateEndTurn).Background; bg == nil || len(bg) != 0 {
		t.Errorf("background after completion = %+v", bg)
	}
	replay, err := readSessionTree(ctx, "o", "", "chat/c", map[string]uint64{})
	if err != nil || !reflect.DeepEqual(replay[1].Events[1:], live[1].Events) || !reflect.DeepEqual(replay[0].Events, live[0].Events) {
		t.Fatalf("replay diverged: %+v, %v", replay, err)
	}

	if err := model.Write.SaveTask(ctx, model.SaveTaskParams{
		OwnerID: "o", ID: "other", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, ChatID: "c", RequestedBy: model.AuthorSuper, CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	roots, err := listSessionRoots(ctx, "o", root.ID, acp.ListSessionsRequest{})
	if err != nil || len(roots.Sessions) != 2 {
		t.Fatalf("Super roots = %+v, %v", roots, err)
	}
	for _, info := range roots.Sessions {
		obj, ok, err := info.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		if err != nil || !ok || obj.RootID != string(info.SessionID) || obj.ParentID != "" {
			t.Errorf("Super root metadata = %+v, %v", obj, err)
		}
	}
	private, err := readSessionTree(ctx, "o", root.ID, run.ID, map[string]uint64{})
	if err != nil || len(private) != 2 || private[0].ID != run.ID || private[1].ID != task.ID ||
		private[0].ParentID != "" || private[1].ParentID != run.ID || private[1].RootID != run.ID ||
		!reflect.DeepEqual(private[0].Events, replay[1].Events[:4]) || !reflect.DeepEqual(private[1].Events, replay[2].Events) {
		t.Fatalf("Super tree = %+v, %v", private, err)
	}
	status, err := getSessionNode(ctx, "o", root.ID, task.ID)
	if err != nil || !reflect.DeepEqual(status.Info, private[1].Info) {
		t.Fatalf("Super child status = %+v, %v", status, err)
	}
	for _, id := range []string{root.ID, task.ID} {
		if _, err := readSessionTree(ctx, "o", root.ID, id, nil); !errors.Is(err, errs.ErrNotFound) {
			t.Errorf("Super resumed %s as a root: %v", id, err)
		}
	}
	if _, err := getSessionNode(ctx, "o", root.ID, root.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Errorf("Super read its parent chat: %v", err)
	}
}

func TestPublicRuntimeSequenceAndRollback(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	if err := model.Atomic(ctx, func(tx *model.Queries) error {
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
	if err := model.Atomic(ctx, func(tx *model.Queries) error {
		if _, err := tx.AddSessionEvent(ctx, ev); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rollback: %v", err)
	}
	peek, err := readSessionTree(ctx, "o", "", "task/t", nil)
	if err != nil || peek[0].High != 1 || len(peek[0].Events) != 0 {
		t.Fatalf("uncommitted data on resume: %+v, %v", peek, err)
	}
	for _, want := range []bool{true, false} {
		if added, err := model.Write.AddSessionEvent(ctx, ev); err != nil || added != want {
			t.Fatalf("duplicate runtime event: added %v, %v", added, err)
		}
	}
	ev.Seq++
	ev.Update = acp.SessionUpdateToolCallUpdate{ToolCallID: "tool", Title: optional.Null[string]()}
	if _, err := model.Write.AddSessionEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	nodes, err := readSessionTree(ctx, "o", "", "task/t", map[string]uint64{})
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

func TestWithdrawnChatMessage(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		if err := tx.CreateChat(ctx, model.CreateChatParams{OwnerID: "o", ID: "c", UpdatedAt: at, CreatedAt: at}); err != nil {
			return err
		}
		_, err := tx.AppendMessage(ctx, model.Message{OwnerID: "o", ID: "prompt", ChatID: "c", AuthorKind: model.AuthorHuman, Text: "queued", CreatedAt: at})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.Write.DeleteMessage(ctx, "o", "prompt"); err != nil {
		t.Fatal(err)
	}
	for _, after := range []uint64{0, 1} {
		nodes, err := readSessionTree(ctx, "o", "", "chat/c", map[string]uint64{"chat/c": after})
		if err != nil || nodes[0].High != 2 || len(nodes[0].Events) != 1 {
			t.Fatalf("after %d = %+v, %v", after, nodes, err)
		}
		ev := nodes[0].Events[0]
		patch := ev.Update.(acp.SessionUpdateUserMessage)
		if ev.Seq != 2 || patch.MessageID != "prompt" || !patch.Content.IsNull() || ev.Meta["solax.dev/message"] != nil {
			t.Fatalf("deleted prompt retained content: %+v", ev)
		}
	}
}

func TestNativeChatProjection(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	if err := model.Write.SaveSession(ctx, model.SaveSessionParams{
		ID: "runtime", TargetKind: protocol.TargetBot, BotID: "a", MachineID: "machine", Runtime: protocol.KindClaude, Live: true, State: protocol.SessionBusy, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	if err := model.Write.CreateChat(ctx, model.CreateChatParams{
		OwnerID: "o", ID: "c", SessionID: "runtime", UpdatedAt: at, CreatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	appendMessage := func(id string, author model.AuthorKind, update acp.SessionUpdate) {
		t.Helper()
		if _, err := model.Write.AppendMessage(ctx, model.Message{
			OwnerID: "o", ID: id, ChatID: "c", AuthorKind: author, Kind: model.MessageChat,
			Text: "same text", Payload: model.MessagePayload{Update: update}, CreatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var meta acp.Meta
	if err := meta.Set(protocol.ACPTargetKey, protocol.ACPTarget{SessionID: "task/t"}); err != nil {
		t.Fatal(err)
	}
	u := protocol.UserMessage("prompt", "same text").(acp.SessionUpdateUserMessage)
	u.Meta = optional.Of(meta)
	appendMessage("prompt", model.AuthorHuman, u)
	appendMessage("second", model.AuthorHuman, nil)
	for _, in := range []model.AddInputParams{
		{ID: "one", MessageID: "prompt"}, {ID: "two", MessageID: "second"}, {ID: "hidden", System: true},
	} {
		in.SessionID, in.Mode, in.CreatedAt = "runtime", protocol.ModeFollowUp, at
		if err := model.Write.AddInput(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := model.Write.ClaimInputs(ctx, "one", []string{"one", "two"}); err != nil || n != 2 {
		t.Fatalf("batch count = %d, %v", n, err)
	}
	agent := protocol.AgentMessage("reply", "same text")
	for i, update := range []acp.SessionUpdate{
		protocol.UserMessage("one", "expanded batch"),
		protocol.UserMessage("hidden", "private reminder"),
		protocol.MessageStart("reply"),
		agent,
		acp.SessionUpdateAgentMessage{MessageID: "reply", Meta: optional.Null[acp.Meta]()},
		acp.SessionUpdateUserMessage{MessageID: "one", Meta: optional.Null[acp.Meta]()},
		acp.SessionUpdateUserMessage{MessageID: "two", Content: optional.Null[[]acp.ContentBlock]()},
	} {
		ev := protocol.NewEvent("turn", update)
		ev.SessionID, ev.Seq, ev.At = "runtime", uint64(i+1), at
		if _, err := model.Write.AddSessionEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	appendMessage("copy", model.AuthorSuper, agent)
	appendMessage("direct", model.AuthorSuper, nil)
	nodes, err := readSessionTree(ctx, "o", "", "chat/c", map[string]uint64{})
	if err != nil || len(nodes) != 1 || len(nodes[0].Events) != 8 || nodes[0].High != 8 {
		t.Fatalf("chat tree = %+v, %v", nodes, err)
	}
	chat, ok, err := nodes[0].Info.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
	if err != nil || !ok || chat.Busy || chat.Queued || !chat.ReadOnly {
		t.Fatalf("chat activity = %+v, %v", chat, err)
	}
	events := nodes[0].Events
	for i, event := range events {
		if event.Meta["solax.dev/message"] != nil || event.Seq != uint64(i+1) {
			t.Fatalf("unexpected metadata for event %d: %+v", i, event)
		}
	}
	if !reflect.DeepEqual(events[0].Update, u) || !reflect.DeepEqual(events[1].Update, protocol.UserMessage("second", "same text")) {
		t.Fatalf("accepted prompts = %+v", events[:2])
	}
	if !reflect.DeepEqual(events[2].Update, protocol.MessageStart("reply")) || !reflect.DeepEqual(events[3].Update, agent) ||
		!events[4].Update.(acp.SessionUpdateAgentMessage).Meta.IsNull() || events[3].TurnID != "turn" {
		t.Fatalf("agent updates = %+v", events[2:5])
	}
	if patch := events[5].Update.(acp.SessionUpdateUserMessage); patch.MessageID != "prompt" || !patch.Meta.IsNull() || !patch.Content.IsZero() {
		t.Fatalf("user metadata patch = %+v", patch)
	}
	if patch := events[6].Update.(acp.SessionUpdateUserMessage); patch.MessageID != "second" || !patch.Content.IsNull() {
		t.Fatalf("user content patch = %+v", patch)
	}
	if !reflect.DeepEqual(events[7].Update, protocol.AgentMessage("direct", "same text")) {
		t.Fatalf("independent reply = %+v", events[7])
	}
}

func TestReportRequiresSameParentAndOwner(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	for _, chat := range []model.CreateChatParams{
		{ID: "c", OwnerID: "o"}, {ID: "other", OwnerID: "o"}, {ID: "external", OwnerID: "outside"},
	} {
		chat.CreatedAt, chat.UpdatedAt = at, at
		if err := model.Write.CreateChat(ctx, chat); err != nil {
			t.Fatal(err)
		}
		if err := model.Write.SaveWorkflow(ctx, model.SaveWorkflowParams{
			OwnerID: chat.OwnerID, ID: chat.ID, ChatID: chat.ID, RequestedBy: model.AuthorSuper,
			CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	report := func(sender, recipient string, rollback bool) error {
		return model.Atomic(ctx, func(tx *model.Queries) error {
			_, err := tx.AppendMessage(ctx, model.Message{
				ID: "m", OwnerID: "o", ChatID: "c", AuthorKind: model.AuthorSystem, CreatedAt: at,
				Payload: model.MessagePayload{Update: acp.SessionUpdateSessionMessage{
					MessageID: "m", SenderMessageID: optional.Of(acp.MessageID("report/m")),
					SenderSessionID: optional.Of(acp.SessionID(sender)), RecipientSessionID: optional.Of(acp.SessionID(recipient)),
					Content: optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: "result"}}),
				}},
			})
			if err != nil || !rollback {
				return err
			}
			return errs.ErrUnavailable
		})
	}
	for _, sender := range []string{"workflow/other", "workflow/external"} {
		if err := report(sender, "chat/c", false); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("unrelated report from %s: %v", sender, err)
		}
		if _, err := getSessionNode(ctx, "o", "chat/c", sender); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("Super accessed %s: %v", sender, err)
		}
	}
	if err := report("workflow/c", "chat/other", false); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("wrong recipient: %v", err)
	}
	if err := report("workflow/c", "chat/c", true); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("rollback: %v", err)
	}
	if marks, err := model.Read.SnapshotPublicWatermarks(ctx, "o"); err != nil || len(marks) != 0 {
		t.Fatalf("watermarks after rollback = %+v, %v", marks, err)
	}
	if err := report("workflow/c", "chat/c", false); err != nil {
		t.Fatal(err)
	}
	if marks, err := model.Read.SnapshotPublicWatermarks(ctx, "o"); err != nil || len(marks) != 2 || marks[0].High != 1 || marks[1].High != 1 {
		t.Fatalf("watermarks after retry = %+v, %v", marks, err)
	}
}

func TestProjectionEmitsUpdatedTaskTitle(t *testing.T) {
	ctx := t.Context()
	at := projectionDB(t)
	task := model.SaveTaskParams{
		OwnerID: "o", ID: "t-title", TargetKind: protocol.TargetBot, BotID: "a",
		MachineID: "machine", Runtime: protocol.KindClaude, ProjectID: "p", Number: 7,
		RequestedBy: model.AuthorHuman, Title: "hello!", State: model.TaskDone,
		CreatedAt: at, UpdatedAt: at,
	}
	if err := model.Write.SaveTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	node1, err := getSessionNode(ctx, "o", "", "task/t-title")
	if err != nil || node1.Info.Title == nil || *node1.Info.Title != "hello!" {
		t.Fatalf("initial node = %+v, %v", node1.Info, err)
	}
	task.Title = "Fix WebSocket Reconnect"
	task.UpdatedAt = at.Add(time.Second)
	if err := model.Write.SaveTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	node2, err := getSessionNode(ctx, "o", "", "task/t-title")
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
