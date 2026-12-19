package chat

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote/remotetest"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client/clienttest"
	"github.com/austiecodes/solax/pkg/protocol"
)

var testLocale atomic.Pointer[string]

func TestMain(m *testing.M) {
	setTestLocale("en")
	i18n.SetLocaleFunc(func() string { return *testLocale.Load() })
	os.Exit(m.Run())
}

func setTestLocale(tag string) { testLocale.Store(&tag) }

func sample() remote.Snapshot {
	now := time.Now()
	ses := remote.Session{Events: []protocol.Event{remotetest.Event(1, now, protocol.UserMessage("m1", "hello"))}}
	remotetest.AddReport(&ses, "task", "tsk_3", "coder", "done", "")
	remotetest.AddReport(&ses, "workflow", "wfl_1", "fix-until-pass", "waiting", "Ship it?")
	return remote.Snapshot{
		Agents: []protocol.Agent{{ID: "a2", Name: "solax", Role: "super", Runtime: "pi", Online: true, Machine: "mbp"}},
		Tasks:  []protocol.Task{{ID: "tsk_3", Agent: "coder", State: "done", Title: "You are doing a README pass", CreatedAt: now}},
		Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{
			{ID: "wfl_1", Name: "fix-until-pass", Title: "fix-until-pass", State: "waiting", CreatedAt: now},
		}},
		Chats:    []protocol.Chat{{ID: "cht_main", SessionID: "ses_sup"}},
		Sessions: map[string]remote.Session{"ses_sup": ses},
	}
}

func open(t *testing.T, snap remote.Snapshot) (*Page, *remote.State, *[]string, *ui.Tester) {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	opened := &[]string{}
	p := New(rem, func(loc string) { *opened = append(*opened, loc) })
	rt := ui.NewRouter(route.Chat)
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Chat) {
				p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
	}, 1000, 900)
	tt.Advance(time.Second)
	return p, rem, opened, tt
}

func TestEventCardsOpen(t *testing.T) {
	_, _, opened, tt := open(t, sample())
	if !tt.HasText(locales.WorkflowAnswer()) || !tt.HasText("You are doing a README pass") || !tt.HasText("Ship it?") {
		t.Fatalf("the cards lack their lines: %q", tt.Texts())
	}
	if err := tt.Click(locales.WorkflowAnswer()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("You are doing a README pass"); err != nil {
		t.Fatal(err)
	}
	if want := []string{route.Workflow("wfl_1"), route.Task("tsk_3")}; !slices.Equal(*opened, want) {
		t.Fatalf("the cards opened %q, want %q", *opened, want)
	}
	if !tt.HasText("hello") {
		t.Fatalf("a card click left the chat: %q", tt.Texts())
	}
}

func TestDraft(t *testing.T) {
	snap := sample()
	snap.Sessions = nil
	p, rem, _, tt := open(t, snap)
	var errs []error
	rem.OnError = func(err error) { errs = append(errs, err) }
	const draft = "Review the current changes"
	if err := tt.Click(locales.ChatPlaceholder()); err != nil {
		t.Fatal(err)
	}
	tt.Type(draft)
	tt.Frame()
	if a, ok := tt.AccessNamed(locales.ChatPlaceholder()); !ok || a.Value != draft {
		t.Fatalf("the composer did not keep the typed draft: %+v", a)
	}
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.state("").sending.Peek() || len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.state("").draft.Peek() != draft {
		t.Fatalf("a failed send: sending %v errors %v draft %q", p.state("").sending.Peek(), errs, p.state("").draft.Peek())
	}
	p.Reset()
	tt.Frame()
	if a, _ := tt.AccessNamed(locales.ChatPlaceholder()); a.Value != "" {
		t.Fatalf("Reset kept the draft %q", a.Value)
	}
}

func TestStop(t *testing.T) {
	snap := sample()
	snap.Chats = []protocol.Chat{{ID: "cht_s", Busy: true}}
	p, rem, _, tt := open(t, snap)
	var errs []error
	rem.OnError = func(err error) { errs = append(errs, err) }
	tt.Frame()
	for range 2 {
		if err := tt.Click(locales.Stop()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if p.state("").stopping || len(errs) != 2 {
		t.Fatalf("stopping %v after failed stops: errors %v", p.state("").stopping, errs)
	}
}

func TestStatus(t *testing.T) {
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(sample())
	p := New(rem, nil)
	tt := ui.NewTester(func() {
		ui.Row().Children(func() { p.Status() })
	}, 200, 100)
	if len(tt.Texts()) != 0 {
		t.Fatalf("an idle Solax shows %q", tt.Texts())
	}
}

func TestEmptyChatInChinese(t *testing.T) {
	setTestLocale("zh-Hans")
	t.Cleanup(func() { setTestLocale("en") })
	snap := sample()
	snap.Sessions = nil
	_, _, _, tt := open(t, snap)
	if !tt.HasText("要让你的 Agent 做什么？") || !tt.HasText(locales.ChatEmptyDetail()) {
		t.Fatalf("missing welcome text: %v", tt.Texts())
	}
	if input, ok := tt.AccessNamed(locales.ChatPlaceholder()); !ok || input.Value != "" {
		t.Fatalf("expected an empty composer: %+v", input)
	}
}

func TestChatStagingTrayHidesPendingFromTranscript(t *testing.T) {
	snap := sample()
	snap.Agents[0].SessionID = "ses_sup"
	ses := snap.Sessions["ses_sup"]
	ses.Events = append(ses.Events, remotetest.Event(6, time.Now(), protocol.UserMessage("m_staged", "focus BiuBot")))
	ses.Inputs = []protocol.PendingInput{
		{ID: "in_s1", SessionID: "ses_sup", State: protocol.InputSteering, MessageID: "m_staged", Text: "focus BiuBot"},
	}
	snap.Sessions["ses_sup"] = ses
	_, _, _, tt := open(t, snap)
	if !tt.HasText(locales.StagedSteering()) || !tt.HasText("focus BiuBot") {
		t.Fatalf("chat staging tray missing staged steer: %q", tt.Texts())
	}
	count := 0
	for _, s := range tt.Texts() {
		if s == "focus BiuBot" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("staged message rendered %d times, want 1 (tray only): %q", count, tt.Texts())
	}
	info, ok := tt.AccessNamed(locales.StagedSteering())
	if !ok || info.Bounds.H <= 0 || info.Bounds.W <= 0 {
		t.Fatalf("staging tray chip not visibly laid out: ok=%v bounds=%+v", ok, info.Bounds)
	}
}

func TestChatStagingTrayAppearsDynamicallyWithVisibleBounds(t *testing.T) {
	snap := sample()
	snap.Agents[0].SessionID = "ses_sup"
	snap.Sessions = map[string]remote.Session{"ses_sup": {}}
	_, rem, _, tt := open(t, snap)
	if tt.HasText(locales.StagedSteering()) {
		t.Fatalf("tray shown while empty: %q", tt.Texts())
	}

	snap.Sessions["ses_sup"] = remote.Session{
		Events: []protocol.Event{remotetest.Event(1, time.Now(), protocol.UserMessage("m_live_steer", "steer live now"))},
		Inputs: []protocol.PendingInput{
			{ID: "in_live", SessionID: "ses_sup", State: protocol.InputSteering, MessageID: "m_live_steer", Text: "steer live now"},
		},
	}
	rem.Seed(snap)
	tt.Frame()
	if !tt.HasText(locales.StagedSteering()) || !tt.HasText("steer live now") {
		t.Fatalf("dynamic staging tray missing text: %q", tt.Texts())
	}
	info, ok := tt.AccessNamed(locales.StagedSteering())
	if !ok || info.Bounds.H <= 0 || info.Bounds.W <= 0 {
		t.Fatalf("dynamic staging tray chip has zero bounds: ok=%v bounds=%+v", ok, info.Bounds)
	}
	row, ok := tt.AccessNamed("steer live now")
	if !ok || row.Bounds.H <= 0 || row.Bounds.W <= 0 {
		t.Fatalf("dynamic staging tray row has zero bounds: ok=%v bounds=%+v", ok, row.Bounds)
	}
}

func TestChatRoutePinsTargetAndKeepsDrafts(t *testing.T) {
	snap := sample()
	now := time.Now()
	a := protocol.Chat{ID: "cht_a", Title: "Chat A", UpdatedAt: now}
	b := protocol.Chat{ID: "cht_b", Title: "Chat B", UpdatedAt: now.Add(-time.Minute)}
	snap.Chats = []protocol.Chat{a, b}
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	p := New(rem, nil)
	rt := ui.NewRouter(route.Chat)
	rt.Transition = ui.PageNone
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Chat) || r.Match("/chat/{id}") {
				p.View(r)
			}
		})
	}, 1000, 900)
	tt.Advance(time.Second)
	if rt.Location() != route.ChatPath(a.ID) || !tt.HasText(a.Title) {
		t.Fatalf("home selected %s, text %q", rt.Location(), tt.Texts())
	}
	p.state(a.ID).draft.Set("draft for A")
	b.UpdatedAt = now.Add(time.Minute)
	rem.UpsertChat(b)
	tt.Frame()
	if rt.Location() != route.ChatPath(a.ID) || !tt.HasText(a.Title) {
		t.Fatal("B update switched the route")
	}
	rt.Push(route.ChatPath(b.ID))
	tt.Advance(time.Second)
	if item, _ := tt.AccessNamed(locales.ChatPlaceholder()); item.Value != "" {
		t.Fatalf("B got A's draft: %q", item.Value)
	}
	p.state(b.ID).draft.Set("draft for B")
	rt.Back()
	tt.Advance(time.Second)
	if item, _ := tt.AccessNamed(locales.ChatPlaceholder()); item.Value != "draft for A" {
		t.Fatalf("A lost its draft: %q", item.Value)
	}
	rt.Push(route.ChatPath("missing"))
	tt.Advance(time.Second)
	if !tt.HasText(locales.ChatNotFound()) || tt.HasText(a.Title) || tt.HasText(b.Title) {
		t.Fatalf("missing chat fell back to another target: %q", tt.Texts())
	}
	if _, ok := p.resolveChat("missing"); ok {
		t.Fatal("missing chat accepts a send")
	}
}

func TestChatShowsQueuedAndOpensRename(t *testing.T) {
	snap := sample()
	snap.Chats = []protocol.Chat{{ID: "cht_a", Title: "Old title", Queued: true}}
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	p := New(rem, nil)
	rt := ui.NewRouter(route.ChatPath("cht_a"))
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match("/chat/{id}") {
				p.View(r)
			}
		})
	}, 1000, 900)
	tt.Advance(time.Second)
	if !tt.HasText(locales.ChatQueued()) || tt.HasText(locales.ChatWorking()) {
		t.Fatalf("queued state: %q", tt.Texts())
	}
	var errs []error
	rem.OnError = func(err error) { errs = append(errs, err) }
	if err := tt.Click(locales.Stop()); err != nil {
		t.Fatalf("a queued chat cannot stop: %v", err)
	}
	tt.Frame()
	if len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) {
		t.Fatalf("stop on a queued chat: errors %v", errs)
	}
	if err := tt.Click(locales.ChatRename()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if item, _ := tt.AccessNamed(locales.ChatTitle()); item.Value != "Old title" {
		t.Fatalf("rename field value = %q, text = %q", item.Value, tt.Texts())
	}
	if err := tt.Click(locales.Cancel()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if _, ok := tt.AccessNamed(locales.ChatTitle()); ok {
		t.Fatal("rename dialog did not close")
	}
}

func TestChatSendAndRenameUseShownID(t *testing.T) {
	now := time.Now()
	a := protocol.Chat{ID: "cht_a", Title: "First topic", UpdatedAt: now}
	b := protocol.Chat{ID: "cht_b", Title: "Second topic", UpdatedAt: now.Add(-time.Minute)}
	sent := make(chan acp.PromptRequest, 1)
	release := make(chan struct{}, 1)
	renamed := make(chan acp.SetSessionTitleRequest, 1)
	mux := http.NewServeMux()
	mux.Handle("GET /v1/acp", clienttest.Agent{Call: func(ctx context.Context, conn *clienttest.Connection, method string, raw jsontext.Value) (any, error) {
		switch method {
		case acp.AgentMethodsInitialize:
			return acp.InitializeResponse{ProtocolVersion: 2}, nil
		case acp.AgentMethodsSessionList:
			var page acp.ListSessionsResponse
			for _, ch := range []protocol.Chat{a, b} {
				at := ch.UpdatedAt.Format(time.RFC3339Nano)
				id := protocol.PublicSessionID("chat", ch.ID)
				info := acp.SessionInfo{SessionID: acp.SessionID(id), Cwd: "/", Title: &ch.Title, UpdatedAt: &at}
				_ = info.Meta.Set(protocol.ACPObjectKey, protocol.ACPObject{ID: ch.ID, Kind: "chat", RootID: id, Default: ch.ID == a.ID})
				page.Sessions = append(page.Sessions, info)
			}
			return page, nil
		case acp.AgentMethodsSessionResume:
			var req acp.ResumeSessionRequest
			if err := jsonv2.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			e := protocol.NewEvent("", acp.SessionUpdateReplayComplete{})
			e.SessionID = req.SessionID
			return acp.ResumeSessionResponse{}, conn.Notify(acp.ClientMethodsSessionUpdate, e)
		case acp.AgentMethodsSessionPrompt:
			var req acp.PromptRequest
			if err := jsonv2.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			sent <- req
			select {
			case <-release:
				return acp.PromptResponse{MessageID: "msg_a"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case acp.AgentMethodsSessionSetTitle:
			var req acp.SetSessionTitleRequest
			if err := jsonv2.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			renamed <- req
			return acp.SetSessionTitleResponse{Title: req.Title}, nil
		}
		return nil, errors.New("unexpected method")
	}})
	write := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("GET /v1/agents", func(w http.ResponseWriter, _ *http.Request) { write(w, sample().Agents) })
	mux.HandleFunc("GET /v1/workflows", func(w http.ResponseWriter, _ *http.Request) { write(w, protocol.WorkflowList{}) })
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) { write(w, []any{}) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	posts := make(chan func(), 32)
	rem := remote.New(func(fn func()) { posts <- fn })
	rem.Connect(srv.URL, "")
	defer rem.Disconnect()
	p := New(rem, nil)
	rt := ui.NewRouter(route.Chat)
	rt.Transition = ui.PageNone
	widget.SetChrome(widget.Chrome{Main: rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Chat) || r.Match("/chat/{id}") {
				p.View(r)
			}
		})
	}, 1000, 900)
	pump := func(ready func() bool) {
		t.Helper()
		end := time.After(3 * time.Second)
		for !ready() {
			select {
			case f := <-posts:
				f()
				tt.Advance(time.Millisecond)
			case <-end:
				t.Fatalf("timed out on %s, screen %q", rt.Location(), tt.Texts())
			}
		}
	}
	pump(func() bool { return rt.Location() == route.ChatPath(a.ID) })
	p.state(a.ID).draft.Set("for A")
	recent := b
	recent.UpdatedAt = now.Add(time.Minute)
	rem.UpsertChat(recent)
	tt.Advance(time.Second)
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	var req acp.PromptRequest
	limit := time.After(3 * time.Second)
waitSend:
	for {
		select {
		case req = <-sent:
			break waitSend
		case f := <-posts:
			f()
			tt.Advance(time.Millisecond)
		case <-limit:
			t.Fatal("no send")
		}
	}
	if req.SessionID != "chat/cht_a" || protocol.Text(req.Prompt) != "for A" {
		t.Fatalf("send = %+v", req)
	}
	rt.Push(route.ChatPath(b.ID))
	tt.Advance(time.Second)
	p.state(b.ID).draft.Set("for B")
	release <- struct{}{}
	pump(func() bool { return !p.state(a.ID).sending.Peek() })
	if p.state(a.ID).draft.Peek() != "" || p.state(b.ID).draft.Peek() != "for B" {
		t.Fatal("send from A cleared the wrong draft")
	}
	if err := tt.Click(locales.ChatRename()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click(locales.ChatTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Renamed topic")
	tt.Advance(time.Millisecond)
	if err := tt.Click(locales.Save()); err != nil {
		t.Fatal(err)
	}
	pump(func() bool { return tt.HasText("Renamed topic") })
	select {
	case req := <-renamed:
		if req.SessionID != "chat/cht_b" || req.Title != "Renamed topic" {
			t.Fatalf("rename = %+v", req)
		}
	default:
		t.Fatal("no rename")
	}
}

func TestChatComposerUnifiedFooter(t *testing.T) {
	_, _, _, tt := open(t, sample())
	if !tt.HasText(locales.NavChat()) || !tt.HasText("mbp") {
		t.Fatalf("composer footer missing Solax or machine name: %q", tt.Texts())
	}
	if tt.HasText(locales.ChatAgentOn("solax", "mbp")) {
		t.Fatalf("composer footer still uses old 'agent on machine' string: %q", tt.Texts())
	}
	if tt.HasText(locales.ChatNew()) {
		t.Fatalf("duplicate New chat button still shown in chat header: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed(locales.ChatClose()); ok {
		t.Fatalf("duplicate Close session button still shown in chat header: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed(locales.ChatRename()); !ok {
		t.Fatalf("Rename button missing from chat header: %q", tt.Texts())
	}
}

func TestSidebar(t *testing.T) {
	now := time.Now()
	rem := remote.New(func(fn func()) { fn() })
	snap := sample()
	snap.Chats = []protocol.Chat{
		{ID: "cht_1", Title: "Desktop layout", Busy: true, UpdatedAt: now},
		{ID: "cht_2", Title: "Auth review", UpdatedAt: now.Add(-time.Hour)},
	}
	rem.Seed(snap)
	var opened []string
	p := New(rem, func(loc string) { opened = append(opened, loc) })
	if !p.SidebarBusy() || p.SidebarSubtitle() != locales.SideChatsSub(2) {
		t.Fatalf("busy=%v sub=%q", p.SidebarBusy(), p.SidebarSubtitle())
	}
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(280), s.Height(600)).Children(func() {
			p.Sidebar(func(loc string) bool { return loc == route.ChatPath("cht_1") })
		})
	}, 280, 600)
	if !tt.HasText(locales.SideSuperChat()) || !tt.HasText("Desktop layout") || !tt.HasText("Auth review") || !tt.HasText("solax · mbp") {
		t.Fatalf("sidebar missing chats: %q", tt.Texts())
	}
	if err := tt.Click(locales.SideSuperChat()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Desktop layout") {
		t.Fatalf("collapsing Super Chat did not hide rows: %q", tt.Texts())
	}
	if err := tt.Click(locales.SideSuperChat()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Auth review"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != route.ChatPath("cht_2") {
		t.Fatalf("opened = %q", opened)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
