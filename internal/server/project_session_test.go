package server_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestDesktopProjectSessions(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "reply: " + text })
	ag, err := r.client.CreateBot(ctx, protocol.CreateBotRequest{
		Machine: "mac", Name: "Reviewer", Runtime: protocol.KindClaude,
	})
	if err != nil {
		t.Fatal(err)
	}
	project, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var live desktopLog
	c := desktopClient(t, r, client.ACPHandlers{Update: live.add})
	start := func(text string) protocol.Task {
		t.Helper()
		id := newDesktopSession(t, c, protocol.ACPSetup{Kind: "task", Bot: ag.ID, Project: project.ID})
		out, err := c.Prompt(ctx, desktopPrompt(id, text, "first"))
		if err != nil {
			t.Fatal(err)
		}
		result, _, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
		if err != nil || result.Task == nil {
			t.Fatalf("missing project session: %v", err)
		}
		j := *result.Task
		if protocol.PublicSessionID("task", j.ID) != string(id) || j.BotID != ag.ID || j.ProjectID != project.ID ||
			j.RequestedBy != "human" || j.ChatID != "" || j.WorkflowID != "" || j.SessionID == "" {
			t.Fatalf("unexpected project session: %+v", j)
		}
		return j
	}
	first, second := start("alpha"), start("beta")
	if first.SessionID == second.SessionID {
		t.Fatal("two project sessions share a runtime")
	}
	a := acp.SessionID(protocol.PublicSessionID("task", first.ID))
	b := acp.SessionID(protocol.PublicSessionID("task", second.ID))
	waitReplies := func(id acp.SessionID, want ...string) {
		t.Helper()
		waitFor(t, "live replies on "+string(id), func() bool {
			var got []string
			for _, e := range live.snapshot() {
				if u, ok := e.Update.(acp.SessionUpdateAgentMessage); ok && e.SessionID == id && !u.Content.IsZero() {
					got = append(got, protocol.Text(u.Content.Or(nil)))
				}
			}
			if len(got) < len(want) {
				return false
			}
			if !slices.Equal(got, want) {
				t.Fatalf("session %s received %q, want %q", id, got, want)
			}
			return true
		})
	}
	waitReplies(a, "reply: alpha")
	waitReplies(b, "reply: beta")
	if _, err := c.Prompt(ctx, desktopPrompt(a, "continue", "second")); err != nil {
		t.Fatal(err)
	}
	waitReplies(a, "reply: alpha", "reply: continue")
	waitReplies(b, "reply: beta")
	starts := r.fake.Starts()
	if len(starts) != 2 {
		t.Fatalf("got %d runtime starts, want 2", len(starts))
	}
	for _, spec := range starts {
		if spec.Dir != project.Path {
			t.Fatalf("session %s opened %q, want %q", spec.SessionID, spec.Dir, project.Path)
		}
		claims, err := auth.Verify(ctx, spec.Env["SOLAX_TOKEN"])
		if err != nil || !claims.Delegate || claims.Subject != ag.ID || claims.SessionID != spec.SessionID ||
			claims.Task == "" || claims.Task != spec.Env["SOLAX_TASK"] {
			t.Fatalf("invalid project session permissions: %+v, %v", claims, err)
		}
	}
}

func TestDesktopProjectSessionRejectsAnotherMachine(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(*rig, agent.SessionSpec, string) string { return "ok" })
	r.addBot(t, "reviewer")
	token, err := auth.NewToken(auth.PrefixMachine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.client.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "other", TokenHash: auth.Hash(token)}); err != nil {
		t.Fatal(err)
	}
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "remote", Machine: "other", Path: "/srv/remote"})
	if err != nil {
		t.Fatal(err)
	}
	req := acp.NewSessionRequest{Cwd: "/"}
	if err := req.Meta.Set(protocol.ACPSetupKey, protocol.ACPSetup{Kind: "task", Bot: "reviewer", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.wire.New(ctx, req); err == nil || !strings.Contains(err.Error(), "another machine") {
		t.Fatalf("cross-machine project session: %v", err)
	}
}

func TestDesktopProjectSessionSharesBotLimitWithChild(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string { return "reply: " + text })
	ag, err := r.client.CreateBot(ctx, protocol.CreateBotRequest{
		Name: "coder", Machine: "mac", Runtime: protocol.KindClaude, MaxConcurrent: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	root, err := r.client.Dispatch(ctx, protocol.DispatchRequest{Bot: ag.ID, Project: p.ID, Prompt: "start"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle parent", func() bool {
		got, err := r.client.Task(ctx, root.ID)
		return err == nil && got.State == protocol.TaskDone
	})
	parent := client.New(r.url, taskToken(t, r, root))
	child, err := parent.Dispatch(ctx, protocol.DispatchRequest{Bot: ag.ID, Prompt: "review"})
	if err != nil || child.BotID != root.BotID || child.SessionID == root.SessionID {
		t.Fatalf("child = %+v, %v", child, err)
	}
	waitFor(t, "parent resumes after the child completes", func() bool {
		got, err := r.client.Task(ctx, root.ID)
		return err == nil && got.State == protocol.TaskDone && strings.Contains(got.Result, "reply: review")
	})
	starts := r.fake.Starts()
	if len(starts) != 3 || starts[2].Resume == nil || starts[2].SessionID != starts[0].SessionID {
		t.Fatalf("expected parent eviction and resume, got %d starts", len(starts))
	}
	for i, spec := range starts {
		if spec.Dir != p.Path {
			t.Fatalf("start %d: got %q, want %q", i, spec.Dir, p.Path)
		}
		claims, err := auth.Verify(ctx, spec.Env["SOLAX_TOKEN"])
		if err != nil || claims.Delegate != (i != 1) {
			t.Fatalf("unexpected credentials at start %d: %+v, %v", i, claims, err)
		}
	}
}

func TestDirectProjectSession(t *testing.T) {
	ctx := t.Context()
	hold := make(chan struct{})
	defer close(hold)
	r := newRig(t, func(_ *rig, _ agent.SessionSpec, text string) string {
		if text == "hold" {
			<-hold
		}
		return "reply: " + text
	}, func(f *agenttest.FakeRuntime) {
		f.SetConfig = func(_, key, value string) (agent.SessionConfig, error) {
			if key != "model" {
				return agent.SessionConfig{}, errs.ErrInvalid
			}
			return agent.SessionConfig{Model: value}, nil
		}
	})
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c := r.wire
	draft, err := c.CreateSession(ctx, protocol.ACPSetup{Kind: "task", Runtime: "claude", Project: "app"})
	if err != nil {
		t.Fatal(err)
	}
	id := draft.SessionID
	checkObject := func(meta acp.Meta) {
		t.Helper()
		obj, ok, err := meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
		if !ok || err != nil || obj.TargetKind != protocol.TargetDirect || obj.Bot != "" || obj.BotID != "" ||
			obj.MachineID != p.MachineID || obj.Machine != "mac" || obj.Runtime != "claude" || obj.ProjectID != p.ID {
			t.Fatalf("session object = %+v, %v", obj, err)
		}
	}
	checkObject(draft.Meta)
	checkModel := func(want string) {
		t.Helper()
		opts, err := c.Options(ctx, acp.SessionOptionsRequest{Cwd: "/", SessionID: &id})
		if err != nil {
			t.Fatal(err)
		}
		got, meta, hasMeta, ok := protocol.ConfigOptionOf(opts.ConfigOptions, acp.SessionConfigOptionCategoryModel)
		if !ok || !hasMeta || got != want || meta.Default != "" || meta.Override != (want != "") {
			t.Fatalf("model = %q, %+v, want %q", got, meta, want)
		}
	}
	checkModel("")
	for key, value := range map[acp.SessionConfigID]acp.SessionConfigValueID{"model": "small", "effort": "high"} {
		if _, err := c.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{SessionID: id, ConfigID: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	checkModel("small")
	out, err := c.Prompt(ctx, desktopPrompt(id, "start", "first"))
	if err != nil {
		t.Fatal(err)
	}
	res, ok, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	if !ok || err != nil || res.Task == nil {
		t.Fatalf("prompt result = %+v, %v", res, err)
	}
	j := *res.Task
	checkTask := func(j protocol.Task) {
		t.Helper()
		if j.TargetKind != protocol.TargetDirect || j.Bot != "" || j.BotID != "" || j.Runtime != "claude" ||
			j.MachineID != p.MachineID || j.Machine != "mac" || j.ProjectID != p.ID || j.TargetLabel() != "claude" {
			t.Fatalf("task = %+v", j)
		}
	}
	checkTask(j)
	waitFor(t, "first reply", func() bool {
		got, err := r.client.Task(ctx, j.ID)
		return err == nil && got.State == protocol.TaskDone && got.Result == "reply: start"
	})
	if list, err := r.client.Tasks(ctx, 10); err != nil || len(list) != 1 {
		t.Fatalf("tasks = %+v, %v", list, err)
	} else {
		checkTask(list[0])
	}
	if roots, err := c.List(ctx, acp.ListSessionsRequest{}); err != nil || len(roots.Sessions) != 1 {
		t.Fatalf("roots = %+v, %v", roots, err)
	} else {
		checkObject(roots.Sessions[0].Meta)
	}
	status, err := c.Status(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	checkObject(status.Meta)
	peer := desktopClient(t, r, client.ACPHandlers{})
	resumed, err := peer.Resume(ctx, acp.ResumeSessionRequest{Cwd: "/", SessionID: id})
	if err != nil {
		t.Fatal(err)
	}
	checkObject(resumed.Meta)
	r.mu.Lock()
	starts := slices.Clone(r.starts)
	r.mu.Unlock()
	if len(starts) != 1 {
		t.Fatalf("runtime starts = %d", len(starts))
	}
	start := starts[0]
	if start.TargetKind != protocol.TargetDirect || start.Bot != "" || start.BotID != "" || start.SlotKey != "direct:claude" ||
		start.Runtime != "claude" || start.SessionID != j.SessionID || start.Role != protocol.RoleInteractive ||
		start.Model != "small" || start.Effort != "high" || start.Instructions != "" || len(start.Options) != 0 {
		t.Fatalf("invalid start for %s: kind %q, slot %q, runtime %q, model %q, effort %q", j.ID, start.TargetKind, start.SlotKey, start.Runtime, start.Model, start.Effort)
	}
	claims, err := auth.Verify(ctx, start.AgentToken)
	if err != nil || !claims.Delegate || claims.Subject != "direct:"+p.MachineID+":claude" {
		t.Fatalf("claims = %+v, %v", claims, err)
	}
	if parent, err := service.DelegationParent(ctx, model.Read, claims.Actor()); err != nil || parent != string(id) {
		t.Fatalf("delegation parent = %q, %v", parent, err)
	}
	bad := claims.Actor()
	bad.ID = "direct:" + p.MachineID + ":pi"
	if _, err := service.DelegationParent(ctx, model.Read, bad); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("other runtime subject: %v", err)
	}
	checkModel("small")
	if _, err := c.SetConfigOption(ctx, acp.SetSessionConfigOptionRequestID{SessionID: id, ConfigID: "model", Value: "large"}); err != nil {
		t.Fatal(err)
	}
	checkModel("large")
	if _, err := c.Prompt(ctx, desktopPrompt(id, "continue", "second")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "follow-up reply", func() bool {
		got, err := r.client.Task(ctx, j.ID)
		return err == nil && got.State == protocol.TaskDone && got.Result == "reply: continue"
	})
	if len(r.fake.Starts()) != 1 {
		t.Fatal("the follow-up started another runtime")
	}
	delegate, err := client.New(r.url, start.AgentToken).DialACP(ctx, client.ACPHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer delegate.Close()
	child, err := delegate.CreateSession(ctx, protocol.ACPSetup{Kind: "task", Runtime: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	checkObject(child.Meta)
	if err := delegate.CloseSession(ctx, child.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prompt(ctx, desktopPrompt(id, "hold", "third")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running direct task", func() bool {
		got, err := r.client.Task(ctx, j.ID)
		return err == nil && got.State == protocol.TaskRunning
	})
	if err := c.Cancel(id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "direct interrupt", func() bool { return r.fake.Interrupts() > 0 })
	if err := c.CloseSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := r.client.Task(ctx, j.ID); err != nil || got.State != protocol.TaskCancelled {
		t.Fatalf("closed task = %+v, %v", got, err)
	}
	if _, err := service.DelegationParent(ctx, model.Read, claims.Actor()); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("closed session delegate: %v", err)
	}
}

func TestDirectProjectSessionWithInitialModelAndEffort(t *testing.T) {
	ctx := t.Context()
	r := newRig(t, func(_ *rig, spec agent.SessionSpec, text string) string {
		return spec.Model + ":" + spec.EffortValue() + ":" + text
	})
	p, err := r.client.CreateProject(ctx, protocol.CreateProjectRequest{Name: "app", Machine: "mac", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := r.wire.CreateSession(ctx, protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindClaude, Project: p.ID,
		Model: "claude-opus-5-5", Effort: "xhigh",
	})
	if err != nil {
		t.Fatal(err)
	}
	if mv, mMeta, _, ok := protocol.ConfigOptionOf(draft.ConfigOptions, acp.SessionConfigOptionCategoryModel); !ok || mv != "claude-opus-5-5" || !mMeta.Override {
		t.Fatalf("draft model = %q meta=%+v ok=%v", mv, mMeta, ok)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(draft.ConfigOptions, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "xhigh" || !eMeta.Override {
		t.Fatalf("draft effort = %q meta=%+v ok=%v", ev, eMeta, ok)
	}
	out, err := r.wire.Prompt(ctx, desktopPrompt(draft.SessionID, "hello", "first"))
	if err != nil {
		t.Fatal(err)
	}
	res, ok, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
	if !ok || err != nil || res.Task == nil {
		t.Fatalf("prompt result = %+v, %v", res, err)
	}
	waitFor(t, "reply with initial model and effort", func() bool {
		got, err := r.client.Task(ctx, res.Task.ID)
		return err == nil && got.State == protocol.TaskDone && got.Result == "claude-opus-5-5:xhigh:hello"
	})
	starts := r.fake.Starts()
	if len(starts) != 1 || starts[0].Model != "claude-opus-5-5" || starts[0].EffortValue() != "xhigh" {
		t.Fatalf("starts = %+v, want model=claude-opus-5-5 effort=xhigh", starts)
	}
}
