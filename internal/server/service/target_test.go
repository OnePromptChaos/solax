package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestTaskTargetValidation(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a', botDef{Name: "coder", Runtime: "claude"})
	other := e.machine(t, "other", 'b')
	p, err := service.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/app"})
	is(t, err, nil)
	for _, tc := range []struct {
		name  string
		setup protocol.ACPSetup
	}{
		{"empty", protocol.ACPSetup{}},
		{"machine only", protocol.ACPSetup{Machine: m.ID}},
		{"project only", protocol.ACPSetup{Project: p.Name}},
		{"bot with runtime", protocol.ACPSetup{Bot: "coder", Runtime: "claude", Project: p.Name}},
		{"bot with machine", protocol.ACPSetup{Bot: "coder", Machine: m.ID}},
		{"machine mismatch", protocol.ACPSetup{Runtime: "claude", Machine: other.Name, Project: p.Name}},
		{"no machine", protocol.ACPSetup{Runtime: "codex"}},
		{"invalid runtime name", protocol.ACPSetup{Runtime: "My CLI", Machine: m.ID}},
		{"unreported runtime", protocol.ACPSetup{Runtime: "unknown", Project: p.ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup.Kind = "task"
			_, err := service.NewACPSession(ctx, e.human, tc.setup)
			is(t, err, errs.ErrInvalid)
		})
	}
	for _, runtime := range protocol.BuiltinKinds {
		id, err := service.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Machine: m.Name, Project: p.Name, Runtime: runtime})
		is(t, err, nil)
		d, err := model.Read.GetACPDraft(ctx, e.owner.ID, id)
		if err != nil || d.BotID != "" || d.MachineID != m.ID || d.Runtime != runtime || d.TargetKind != protocol.TargetDirect || d.ProjectID != p.ID {
			t.Fatalf("draft = %+v, %v", d, err)
		}
	}
}

func TestDirectForkConfigAndDelivery(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a')
	other := e.machine(t, "other", 'b')
	stub(t, &service.Online, func(string) bool { return true })
	for _, machine := range []model.Machine{m, other} {
		is(t, service.MachineConnected(ctx, machine.ID, protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{
			{Kind: "claude", Models: []protocol.ModelInfo{{ID: "unrelated"}}},
			{Kind: "my-fork", OK: true, Models: []protocol.ModelInfo{{ID: "model-" + machine.Name}}, Commands: []command.Command{{Name: "vim", Unsupported: command.UnsupportedTerminal}}},
		}}), nil)
	}
	for _, machine := range []model.Machine{m, other} {
		id, err := service.NewACPSession(ctx, e.human, protocol.ACPSetup{Kind: "task", Machine: machine.Name, Runtime: "my-fork"})
		is(t, err, nil)
		checkModels := func() {
			t.Helper()
			opts, ok, err := service.ACPSessionConfig(ctx, e.human, id)
			is(t, err, nil)
			raw, err := json.Marshal(opts)
			is(t, err, nil)
			if !ok || !strings.Contains(string(raw), "model-"+machine.Name) || strings.Contains(string(raw), "unrelated") {
				t.Fatalf("models = %s", raw)
			}
		}
		checkModels()
		_, err = service.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: id, Text: "/vim"})
		is(t, err, errs.ErrInvalid)
		_, err = service.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: id, Text: "build"})
		is(t, err, nil)
		checkModels()
		_, err = service.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: id, Text: "/vim"})
		is(t, err, errs.ErrInvalid)
	}
	ds, err := service.PendingDeliveries(ctx)
	if err != nil || len(ds) != 2 || ds[0].SlotKey == ds[1].SlotKey {
		t.Fatalf("delivery slots = %+v, %v", ds, err)
	}
	for _, d := range ds {
		if d.Ensure == nil || d.Ensure.SlotKey != "direct:my-fork" || d.Ensure.MaxConcurrent != service.DefaultMaxConcurrent || d.Ensure.Workspace.Kind != protocol.WorkspaceManaged {
			t.Fatalf("delivery = %+v", d)
		}
		is(t, service.DeliveryFailed(ctx, d.SessionID, "start failed"), nil)
		j, err := model.Read.GetTask(ctx, d.Ensure.Task)
		if err != nil || j.State != model.TaskFailed || j.Error != "start failed" {
			t.Fatalf("failed task = %+v, %v", j, err)
		}
	}
}

func TestBotSlotUsesID(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.machine(t, "host", 'a', botDef{Name: "coder", Runtime: "claude"})
	stub(t, &service.Online, func(string) bool { return true })
	j, err := dispatchTask(ctx, e.human, "coder", "", "first")
	is(t, err, nil)
	ds, err := service.PendingDeliveries(ctx)
	if err != nil || len(ds) != 1 || ds[0].Ensure == nil {
		t.Fatalf("deliveries = %+v, %v", ds, err)
	}
	s := ds[0].Ensure
	if s.TargetKind != protocol.TargetBot || s.Bot != "coder" || s.BotID != string(j.BotID) || s.SlotKey != "bot:"+s.BotID || !strings.HasPrefix(s.BotID, "bot_") {
		t.Fatalf("bot slot = %q, id = %q", s.SlotKey, s.BotID)
	}
	is(t, service.DeleteBot(ctx, e.human, s.BotID), nil)
	if ds, err := service.PendingDeliveries(ctx); err != nil || len(ds) != 0 {
		t.Fatalf("delivery after bot deletion = %+v, %v", ds, err)
	}
	delegate := model.Actor{Kind: model.AuthorDelegate, OwnerID: e.owner.ID, ID: s.BotID, SessionID: j.SessionID, TaskID: j.ID}
	_, err = service.DelegationParent(ctx, model.Read, delegate)
	is(t, err, errs.ErrForbidden)
}
