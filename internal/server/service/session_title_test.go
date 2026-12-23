package service_test

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSessionInfoUpdatePersistsTaskAndChatTitles(t *testing.T) {
	ctx := t.Context()
	is(t, model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")), nil)
	t.Cleanup(func() { model.Close() })

	o, err := service.InitOwner(ctx)
	is(t, err, nil)
	e := &env{owner: o, human: model.Actor{Kind: model.AuthorHuman, OwnerID: o.ID, ID: "client"}}
	m := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: protocol.KindClaude})
	p, err := service.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)

	pubID, err := service.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Bot: "coder", Project: p.Name})
	is(t, err, nil)
	_, err = service.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: pubID, Text: "hello!", IdempotencyKey: "k1"})
	is(t, err, nil)
	taskID := strings.TrimPrefix(pubID, "task/")
	taskBefore, err := service.Task(ctx, e.human, taskID)
	is(t, err, nil)
	if taskBefore.Title != "hello!" {
		t.Fatalf("initial title = %q, want hello!", taskBefore.Title)
	}

	var mu sync.Mutex
	var pushedTasks []protocol.Task
	stub(t, &service.Publish, func(_ context.Context, _ string, event string, payload any) {
		if event == service.PushTask {
			if j, ok := payload.(protocol.Task); ok {
				mu.Lock()
				pushedTasks = append(pushedTasks, j)
				mu.Unlock()
			}
		}
	})

	emit := func(sessionID string, seq uint64, update acp.SessionUpdate) {
		t.Helper()
		ev := protocol.NewEvent("", update)
		ev.SessionID = acp.SessionID(sessionID)
		ev.Seq = seq
		is(t, service.SessionEvent(ctx, m.ID, ev), nil)
	}

	// Start and complete a turn first.
	emit(taskBefore.SessionID, 1, protocol.Running(protocol.CauseInput))
	emit(taskBefore.SessionID, 2, protocol.EndTurn("hi there", nil))

	// Blank/whitespace title must not overwrite existing title or emit PushTask.
	mu.Lock()
	pushedTasks = nil
	mu.Unlock()
	emit(taskBefore.SessionID, 3, acp.SessionUpdateSessionInfoUpdate{Title: optional.Of("   \n\t ")})
	got, err := service.Task(ctx, e.human, taskBefore.ID)
	is(t, err, nil)
	if got.Title != "hello!" || len(pushedTasks) != 0 {
		t.Fatalf("blank title changed task: title=%q pushes=%d", got.Title, len(pushedTasks))
	}

	// Late title update after TaskDone updates SQLite tasks.title and publishes PushTask.
	emit(taskBefore.SessionID, 4, acp.SessionUpdateSessionInfoUpdate{Title: optional.Of("  Auto   Session\nTitle  ")})
	got, err = service.Task(ctx, e.human, taskBefore.ID)
	is(t, err, nil)
	if got.Title != "Auto Session Title" || got.State != model.TaskDone {
		t.Fatalf("task after title update = %+v, want title %q state done", got, "Auto Session Title")
	}
	if len(pushedTasks) != 1 || pushedTasks[0].Title != "Auto Session Title" {
		t.Fatalf("pushed tasks = %+v, want 1 push with updated title", pushedTasks)
	}

	// Identical title does not trigger another PushTask.
	mu.Lock()
	pushedTasks = nil
	mu.Unlock()
	emit(taskBefore.SessionID, 5, acp.SessionUpdateSessionInfoUpdate{Title: optional.Of("Auto Session Title")})
	if len(pushedTasks) != 0 {
		t.Fatalf("duplicate title triggered %d extra pushes", len(pushedTasks))
	}

	// Chat session title update persists into chats.title.
	now := time.Now().UTC().Truncate(time.Millisecond)
	chatID := "cht_title_1"
	chatSesID := "ses_chat_title_1"
	is(t, model.Atomic(ctx, func(tx *model.Queries) error {
		if err := tx.CreateChat(ctx, model.CreateChatParams{
			ID: chatID, OwnerID: o.ID, SessionID: chatSesID, Title: "Initial Chat", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		return tx.SaveSession(ctx, model.SaveSessionParams{
			ID: chatSesID, TargetKind: protocol.TargetBot, BotID: taskBefore.BotID,
			MachineID: m.ID, Runtime: protocol.KindClaude, State: protocol.SessionIdle, UpdatedAt: now,
		})
	}), nil)
	emit(chatSesID, 1, acp.SessionUpdateSessionInfoUpdate{Title: optional.Of("Renamed Chat Title")})
	ch, err := model.Read.GetChat(ctx, chatID)
	is(t, err, nil)
	if ch.Title != "Renamed Chat Title" {
		t.Fatalf("chat title = %q, want %q", ch.Title, "Renamed Chat Title")
	}
}

func TestLateTitleUpdateAfterDelegateDoneDoesNotRepeatReport(t *testing.T) {
	ctx := t.Context()
	p := newProjectParent(t)

	childPubID, err := service.NewACPSession(ctx, p.delegate, protocol.ACPSetup{Kind: "task", Bot: "reviewer"})
	is(t, err, nil)
	_, err = service.PromptACP(ctx, p.delegate, service.ACPPrompt{SessionID: childPubID, Text: "child prompt", IdempotencyKey: "c1"})
	is(t, err, nil)
	childTask, err := service.Task(ctx, p.human, strings.TrimPrefix(childPubID, "task/"))
	is(t, err, nil)

	p.emit(t, p.root, 2, protocol.EndTurn("waiting", nil))
	deliverInput(t, childTask)
	p.emit(t, childTask, 1, protocol.Running(protocol.CauseInput))
	p.emit(t, childTask, 2, protocol.EndTurn("child done", nil))
	p.checkReports(t, childPubID, "child done")

	pendingBefore, err := model.Read.ListPendingInputs(ctx, p.root.SessionID)
	is(t, err, nil)
	if len(pendingBefore) != 1 {
		t.Fatalf("pending parent inputs after done = %d, want 1", len(pendingBefore))
	}

	// Late title update after child completion must NOT enqueue a second completion report.
	p.emit(t, childTask, 3, acp.SessionUpdateSessionInfoUpdate{Title: optional.Of("Child Auto Title")})
	p.checkReports(t, childPubID, "child done")
	pendingAfter, err := model.Read.ListPendingInputs(ctx, p.root.SessionID)
	is(t, err, nil)
	if len(pendingAfter) != 1 {
		t.Fatalf("pending parent inputs grew to %d after late title update", len(pendingAfter))
	}
	updatedChild, err := service.Task(ctx, p.human, childTask.ID)
	is(t, err, nil)
	if updatedChild.Title != "Child Auto Title" {
		t.Fatalf("child title = %q, want %q", updatedChild.Title, "Child Auto Title")
	}
}
