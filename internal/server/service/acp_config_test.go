package service_test

import (
	"context"
	jsonv2 "encoding/json/v2"
	"slices"
	"sync"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func agyTestModels() []protocol.ModelInfo {
	return []protocol.ModelInfo{
		{
			ID:            "gemini-4-neon",
			Name:          "Gemini Neon",
			Efforts:       []string{"low", "medium", "high", "xhigh"},
			DefaultEffort: "high",
			Default:       true,
		},
		{
			ID:      "claude-opus-5-5",
			Name:    "Claude Opus 5.5",
			Efforts: []string{"low", "medium", "high"},
		},
		{
			ID:       "gemini-pro-orchestrator-neon",
			Name:     "Orchestrator (Neon)",
			NoEffort: true,
		},
	}
}

func TestACPSessionConfigReconcilesDraftEffort(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a')
	e.connect(t, m, protocol.MachineInfo{
		Runtimes: []protocol.RuntimeProbe{{
			Kind:   protocol.KindAgy,
			OK:     true,
			Models: agyTestModels(),
		}},
	}, nil)
	p, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)
	botXHigh, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
		Machine: m.ID, Name: "planner", Runtime: protocol.KindAgy,
		Model: "gemini-4-neon", Effort: "xhigh",
	})
	is(t, err, nil)
	botHigh, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
		Machine: m.ID, Name: "reviewer", Runtime: protocol.KindAgy,
		Model: "gemini-4-neon", Effort: "high",
	})
	is(t, err, nil)

	id, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Bot: botXHigh.ID, Project: p.ID,
	})
	is(t, err, nil)

	opts, err := e.svc.SetACPSessionConfig(ctx, e.human, id, "model", "gemini-pro-orchestrator-neon")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override || eMeta.Default != "" {
		t.Fatalf("draft no-effort model: effort=%q meta=%+v ok=%v, want empty non-override", ev, eMeta, ok)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, id, "model", "claude-opus-5-5")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || eMeta.Override || eMeta.Default != "high" {
		t.Fatalf("draft narrower model: effort=%q meta=%+v ok=%v, want inherited high", ev, eMeta, ok)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, id, "model", "")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "xhigh" || eMeta.Override || eMeta.Default != "xhigh" {
		t.Fatalf("draft restored default model: effort=%q meta=%+v ok=%v, want inherited xhigh", ev, eMeta, ok)
	}

	directID, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindAgy, Project: p.ID,
		Model: "gemini-4-neon", Effort: "xhigh",
	})
	is(t, err, nil)

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, directID, "model", "claude-opus-5-5")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || !eMeta.Override {
		t.Fatalf("direct draft clamped effort=%q meta=%+v ok=%v, want override high", ev, eMeta, ok)
	}
	draft, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, directID)
	is(t, err, nil)
	if draft.Effort != "high" {
		t.Fatalf("stored draft.Effort = %q, want high", draft.Effort)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, directID, "model", "gemini-pro-orchestrator-neon")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override {
		t.Fatalf("direct draft no-effort=%q meta=%+v ok=%v, want empty non-override", ev, eMeta, ok)
	}
	draft, err = e.store.Read.GetACPDraft(ctx, e.owner.ID, directID)
	is(t, err, nil)
	if draft.Effort != "" {
		t.Fatalf("stored draft.Effort after no-effort = %q, want empty", draft.Effort)
	}

	botDraftID, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Bot: botHigh.ID, Project: p.ID, Effort: "xhigh",
	})
	is(t, err, nil)
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, botDraftID, "model", "claude-opus-5-5")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || eMeta.Override || eMeta.Default != "high" {
		t.Fatalf("bot draft matching default: effort=%q meta=%+v ok=%v, want non-override high", ev, eMeta, ok)
	}
	draft, err = e.store.Read.GetACPDraft(ctx, e.owner.ID, botDraftID)
	is(t, err, nil)
	if draft.Effort != "" {
		t.Fatalf("stored bot draft.Effort = %q, want empty when reconciled to bot default", draft.Effort)
	}
}

func TestACPSessionConfigReconcilesActiveAndLiveSession(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a')

	type configCall struct {
		key, val string
	}
	var (
		mu       sync.Mutex
		calls    []configCall
		curModel string
		curEff   string
		staleEff string
	)
	e.connect(t, m, protocol.MachineInfo{
		Runtimes: []protocol.RuntimeProbe{{
			Kind:   protocol.KindAgy,
			OK:     true,
			Models: agyTestModels(),
		}},
	}, func(_ context.Context, msg acprpc.Message, _ func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
		switch msg.Method {
		case acp.AgentMethodsSessionClose:
			return acp.CloseSessionResponse{}, nil
		case acp.AgentMethodsSessionSetConfigOption:
			var req acp.SetSessionConfigOptionRequestID
			if err := jsonv2.Unmarshal(msg.Params, &req); err != nil {
				return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
			}
			mu.Lock()
			calls = append(calls, configCall{key: string(req.ConfigID), val: string(req.Value)})
			switch req.ConfigID {
			case protocol.ConfigModel:
				curModel = string(req.Value)
			case protocol.ConfigEffort:
				curEff = string(req.Value)
			}
			eff := curEff
			if staleEff != "" {
				eff = staleEff
			}
			opts := protocol.ConfigOptions(curModel, eff)
			mu.Unlock()
			return acp.SetSessionConfigOptionResponse{ConfigOptions: opts}, nil
		default:
			return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		}
	})

	takeCalls := func() []configCall {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(calls)
		calls = nil
		return out
	}

	p, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)
	bot, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
		Machine: m.ID, Name: "planner", Runtime: protocol.KindAgy,
		Model: "gemini-4-neon", Effort: "xhigh",
	})
	is(t, err, nil)

	root, err := e.dispatchTask(ctx, e.human, bot.ID, p.ID, "start")
	is(t, err, nil)
	pubID := protocol.PublicSessionID("task", root.ID)
	ses, err := e.store.Read.GetSession(ctx, root.SessionID)
	is(t, err, nil)
	ses.Live = true
	is(t, e.store.Write.SaveSession(ctx, model.SaveSessionParams(ses)), nil)

	opts, err := e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "claude-opus-5-5")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{
		{key: "model", val: "claude-opus-5-5"},
		{key: "effort", val: "high"},
	}) {
		t.Fatalf("live narrower switch calls = %+v", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || eMeta.Override || eMeta.Default != "high" {
		t.Fatalf("live narrower switch: effort=%q meta=%+v ok=%v", ev, eMeta, ok)
	}

	mu.Lock()
	staleEff = "xhigh"
	mu.Unlock()
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "gemini-pro-orchestrator-neon")
	is(t, err, nil)
	mu.Lock()
	staleEff = ""
	mu.Unlock()
	if got := takeCalls(); !slices.Equal(got, []configCall{
		{key: "model", val: "gemini-pro-orchestrator-neon"},
		{key: "effort", val: ""},
	}) {
		t.Fatalf("live no-effort switch calls = %+v", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override || eMeta.Default != "" {
		t.Fatalf("live no-effort switch with stale daemon effort: effort=%q meta=%+v ok=%v", ev, eMeta, ok)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, pubID, "model", "")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{
		{key: "model", val: "gemini-4-neon"},
		{key: "effort", val: "xhigh"},
	}) {
		t.Fatalf("live restore default calls = %+v", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "xhigh" || eMeta.Override || eMeta.Default != "xhigh" {
		t.Fatalf("live restore default: effort=%q meta=%+v ok=%v", ev, eMeta, ok)
	}

	directPubID, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindAgy, Project: p.ID,
		Model: "gemini-4-neon", Effort: "xhigh",
	})
	is(t, err, nil)
	_, err = e.svc.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: directPubID, Text: "go"})
	is(t, err, nil)
	pub, err := e.store.Read.GetPublicSession(ctx, e.owner.ID, directPubID)
	is(t, err, nil)
	ev := protocol.NewEvent("", protocol.ConfigOptionUpdate("gemini-4-neon", "xhigh"))
	ev.SessionID, ev.Seq = acp.SessionID(pub.RuntimeID), 2
	is(t, e.svc.SessionEvent(ctx, m.ID, ev), nil)
	ses, err = e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	ses.Live = true
	is(t, e.store.Write.SaveSession(ctx, model.SaveSessionParams(ses)), nil)

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, directPubID, "model", "claude-opus-5-5")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{
		{key: "model", val: "claude-opus-5-5"},
		{key: "effort", val: "high"},
	}) {
		t.Fatalf("direct live narrower calls = %+v", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || !eMeta.Override {
		t.Fatalf("direct live narrower: effort=%q meta=%+v ok=%v", ev, eMeta, ok)
	}
	ses, err = e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	if ses.Effort != "high" {
		t.Fatalf("stored ses.Effort = %q, want high", ses.Effort)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, directPubID, "model", "gemini-pro-orchestrator-neon")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{
		{key: "model", val: "gemini-pro-orchestrator-neon"},
		{key: "effort", val: ""},
	}) {
		t.Fatalf("direct live no-effort calls = %+v", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override {
		t.Fatalf("direct live no-effort: effort=%q meta=%+v ok=%v", ev, eMeta, ok)
	}
	ses, err = e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	if ses.Effort != "" || ses.EffortSeq < 2 {
		t.Fatalf("stored ses after no-effort = (effort=%q seq=%d), want empty with seq>=2", ses.Effort, ses.EffortSeq)
	}
}

func TestDeliveryReconcilesSessionStartAndSyncEffort(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a')
	e.connect(t, m, protocol.MachineInfo{
		Runtimes: []protocol.RuntimeProbe{{
			Kind:   protocol.KindAgy,
			OK:     true,
			Models: agyTestModels(),
		}},
	}, nil)
	p, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)
	bot, err := e.svc.CreateBot(ctx, e.human, service.BotSpec{
		Machine: m.ID, Name: "planner", Runtime: protocol.KindAgy,
		Model: "gemini-4-neon", Effort: "xhigh",
	})
	is(t, err, nil)

	startTask := func(setup protocol.ACPSetup, prompt string) string {
		t.Helper()
		id, err := e.svc.NewACPSession(ctx, e.human, setup)
		is(t, err, nil)
		_, err = e.svc.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: id, Text: prompt})
		is(t, err, nil)
		pub, err := e.store.Read.GetPublicSession(ctx, e.owner.ID, id)
		is(t, err, nil)
		return pub.RuntimeID
	}

	noEffortSID := startTask(protocol.ACPSetup{
		Kind: "task", Bot: bot.ID, Project: p.ID,
		Model: "gemini-pro-orchestrator-neon",
	}, "orchestrate")
	narrowSID := startTask(protocol.ACPSetup{
		Kind: "task", Bot: bot.ID, Project: p.ID,
		Model: "claude-opus-5-5",
	}, "review")
	directNoEffortSID := startTask(protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindAgy, Project: p.ID,
		Model: "gemini-pro-orchestrator-neon", Effort: "xhigh",
	}, "direct")

	ds, err := e.svc.PendingDeliveries(ctx)
	is(t, err, nil)
	bySession := make(map[string]service.Delivery, len(ds))
	for _, d := range ds {
		bySession[d.SessionID] = d
	}

	dNoEffort, ok := bySession[noEffortSID]
	if !ok || dNoEffort.Ensure == nil {
		t.Fatalf("missing delivery for no-effort bot task: %+v", ds)
	}
	if dNoEffort.Ensure.Model != "gemini-pro-orchestrator-neon" || dNoEffort.Ensure.Effort != "" || dNoEffort.Effort != "" || dNoEffort.SyncEffort {
		t.Fatalf("no-effort bot delivery = (model=%q effort=%q sync=%v ensure=%+v)", dNoEffort.Model, dNoEffort.Effort, dNoEffort.SyncEffort, dNoEffort.Ensure)
	}

	dNarrow, ok := bySession[narrowSID]
	if !ok || dNarrow.Ensure == nil {
		t.Fatalf("missing delivery for narrow bot task: %+v", ds)
	}
	if dNarrow.Ensure.Model != "claude-opus-5-5" || dNarrow.Ensure.Effort != "high" || dNarrow.Effort != "high" || !dNarrow.SyncEffort {
		t.Fatalf("narrow bot delivery = (model=%q effort=%q sync=%v ensure=%+v)", dNarrow.Model, dNarrow.Effort, dNarrow.SyncEffort, dNarrow.Ensure)
	}

	dDirect, ok := bySession[directNoEffortSID]
	if !ok || dDirect.Ensure == nil {
		t.Fatalf("missing delivery for direct no-effort task: %+v", ds)
	}
	if dDirect.Ensure.Model != "gemini-pro-orchestrator-neon" || dDirect.Ensure.Effort != "" || dDirect.Effort != "" {
		t.Fatalf("direct no-effort delivery = (model=%q effort=%q ensure=%+v)", dDirect.Model, dDirect.Effort, dDirect.Ensure)
	}
}

func TestACPSessionConfigReconcilesExplicitEffortSet(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	m := e.machine(t, "mac", 'a')

	type configCall struct {
		key, val string
	}
	var (
		mu    sync.Mutex
		calls []configCall
	)
	e.connect(t, m, protocol.MachineInfo{
		Runtimes: []protocol.RuntimeProbe{{
			Kind:   protocol.KindAgy,
			OK:     true,
			Models: agyTestModels(),
		}},
	}, func(_ context.Context, msg acprpc.Message, _ func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
		switch msg.Method {
		case acp.AgentMethodsSessionClose:
			return acp.CloseSessionResponse{}, nil
		case acp.AgentMethodsSessionSetConfigOption:
			var req acp.SetSessionConfigOptionRequestID
			if err := jsonv2.Unmarshal(msg.Params, &req); err != nil {
				return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
			}
			mu.Lock()
			calls = append(calls, configCall{key: string(req.ConfigID), val: string(req.Value)})
			mu.Unlock()
			return acp.SetSessionConfigOptionResponse{}, nil
		default:
			return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		}
	})
	takeCalls := func() []configCall {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(calls)
		calls = nil
		return out
	}

	p, err := e.svc.CreateProject(ctx, e.human, service.ProjectSpec{Name: "app", Machine: m.ID, Path: "/src"})
	is(t, err, nil)

	draftID, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindAgy, Project: p.ID,
		Model: "gemini-pro-orchestrator-neon",
	})
	is(t, err, nil)
	opts, err := e.svc.SetACPSessionConfig(ctx, e.human, draftID, "effort", "xhigh")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override {
		t.Fatalf("draft no-effort explicit set: effort=%q meta=%+v ok=%v, want empty", ev, eMeta, ok)
	}
	draft, err := e.store.Read.GetACPDraft(ctx, e.owner.ID, draftID)
	is(t, err, nil)
	if draft.Effort != "" {
		t.Fatalf("stored draft.Effort on no-effort model = %q, want empty", draft.Effort)
	}
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, draftID, "model", "gemini-4-neon")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override {
		t.Fatalf("draft after switching to thinking model: effort=%q meta=%+v ok=%v, want empty (no resurrected override)", ev, eMeta, ok)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, draftID, "model", "claude-opus-5-5")
	is(t, err, nil)
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, draftID, "effort", "xhigh")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || !eMeta.Override {
		t.Fatalf("draft narrow explicit set: effort=%q meta=%+v ok=%v, want override high", ev, eMeta, ok)
	}
	draft, err = e.store.Read.GetACPDraft(ctx, e.owner.ID, draftID)
	is(t, err, nil)
	if draft.Effort != "high" {
		t.Fatalf("stored draft.Effort on narrow model = %q, want high", draft.Effort)
	}
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, draftID, "model", "gemini-4-neon")
	is(t, err, nil)
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || !eMeta.Override {
		t.Fatalf("draft after switching back from narrow model: effort=%q meta=%+v ok=%v, want high", ev, eMeta, ok)
	}

	liveID, err := e.svc.NewACPSession(ctx, e.human, protocol.ACPSetup{
		Kind: "task", Runtime: protocol.KindAgy, Project: p.ID,
		Model: "gemini-pro-orchestrator-neon",
	})
	is(t, err, nil)
	_, err = e.svc.PromptACP(ctx, e.human, service.ACPPrompt{SessionID: liveID, Text: "go"})
	is(t, err, nil)
	pub, err := e.store.Read.GetPublicSession(ctx, e.owner.ID, liveID)
	is(t, err, nil)
	ses, err := e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	ses.Live = true
	is(t, e.store.Write.SaveSession(ctx, model.SaveSessionParams(ses)), nil)

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, liveID, "effort", "xhigh")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{{key: "effort", val: ""}}) {
		t.Fatalf("live no-effort explicit set calls = %+v, want reconciled empty effort", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override {
		t.Fatalf("live no-effort explicit set: effort=%q meta=%+v ok=%v, want empty", ev, eMeta, ok)
	}
	ses, err = e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	if ses.Effort != "" {
		t.Fatalf("stored ses.Effort on no-effort model = %q, want empty", ses.Effort)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, liveID, "model", "gemini-4-neon")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{{key: "model", val: "gemini-4-neon"}}) {
		t.Fatalf("live switch to thinking model calls = %+v", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "" || eMeta.Override {
		t.Fatalf("live after switch to thinking model: effort=%q meta=%+v ok=%v, want empty (no resurrected override)", ev, eMeta, ok)
	}

	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, liveID, "model", "claude-opus-5-5")
	is(t, err, nil)
	_ = takeCalls()
	opts, err = e.svc.SetACPSessionConfig(ctx, e.human, liveID, "effort", "xhigh")
	is(t, err, nil)
	if got := takeCalls(); !slices.Equal(got, []configCall{{key: "effort", val: "high"}}) {
		t.Fatalf("live narrow explicit set calls = %+v, want clamped high", got)
	}
	if ev, eMeta, _, ok := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel); !ok || ev != "high" || !eMeta.Override {
		t.Fatalf("live narrow explicit set: effort=%q meta=%+v ok=%v, want override high", ev, eMeta, ok)
	}
	ses, err = e.store.Read.GetSession(ctx, pub.RuntimeID)
	is(t, err, nil)
	if ses.Effort != "high" {
		t.Fatalf("stored ses.Effort on narrow model = %q, want high", ses.Effort)
	}
}
