package chat

import (
	"errors"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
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
	sys := func(id string, seq int64, text string) protocol.Message {
		return protocol.Message{ID: id, Seq: seq, Author: protocol.Author{Kind: "system"}, Text: text, CreatedAt: now}
	}
	return remote.Snapshot{
		Agents: []protocol.Agent{{ID: "a2", Name: "solax", Role: "super", Runtime: "pi", Online: true, Machine: "mbp"}},
		Tasks:  []protocol.Task{{ID: "tsk_3", Agent: "coder", State: "done", Title: "You are doing a README pass", CreatedAt: now}},
		Workflows: protocol.WorkflowList{Runs: []protocol.Workflow{
			{ID: "wfl_1", Name: "fix-until-pass", Title: "fix-until-pass", State: "waiting", CreatedAt: now},
		}},
		Messages: []protocol.Message{
			{ID: "m1", Seq: 1, Author: protocol.Author{Kind: "human"}, Text: "hello", CreatedAt: now},
			sys("e1", 2, "[task tsk_3] agent coder: done"),
			sys("e2", 3, "[workflow wfl_1] fix-until-pass: asks: Ship it?"),
		},
	}
}

func open(t *testing.T, snap remote.Snapshot) (*Page, *remote.State, *[]string, *ui.Tester) {
	t.Helper()
	rem := remote.New(func(fn func()) { fn() })
	rem.Seed(snap)
	opened := &[]string{}
	p := New(rem, func(loc string) { *opened = append(*opened, loc) })
	rt := ui.NewRouter(route.Chat())
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) {
			if r.Match(route.Chat()) {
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
	snap.Messages = nil
	p, rem, _, tt := open(t, snap)
	var errs []error
	rem.OnError = func(err error) { errs = append(errs, err) }
	idea := locales.ChatSuggestionReadme()
	if err := tt.Click(idea); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a, ok := tt.AccessNamed(locales.ChatPlaceholder()); !ok || a.Value != idea {
		t.Fatalf("the suggestion did not fill the draft: %+v", a)
	}
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.sending.Peek() || rem.Super().Waiting || len(errs) != 1 || !errors.Is(errs[0], remote.ErrNoClient) || p.draft.Peek() != idea {
		t.Fatalf("a failed send: sending %v waiting %v errors %v draft %q", p.sending.Peek(), rem.Super().Waiting, errs, p.draft.Peek())
	}
	p.Reset()
	tt.Frame()
	if a, _ := tt.AccessNamed(locales.ChatPlaceholder()); a.Value != "" {
		t.Fatalf("Reset kept the draft %q", a.Value)
	}
}

func TestStop(t *testing.T) {
	p, rem, _, tt := open(t, sample())
	var errs []error
	rem.OnError = func(err error) { errs = append(errs, err) }
	rem.SetSuperWaiting(true)
	tt.Frame()
	for range 2 {
		if err := tt.Click(locales.Stop()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if p.stopping || len(errs) != 2 {
		t.Fatalf("stopping %v after failed stops: errors %v", p.stopping, errs)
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

func TestSuggestionsFollowLocale(t *testing.T) {
	setTestLocale("zh-Hans")
	t.Cleanup(func() { setTestLocale("en") })
	if got := suggestions[0].text(); got != "让 coder 给仓库加一个 README" {
		t.Fatalf("suggestion = %q", got)
	}
}

func TestChatStagingTrayHidesPendingFromTranscript(t *testing.T) {
	snap := sample()
	snap.Agents[0].SessionID = "ses_sup"
	snap.Messages = append(snap.Messages, protocol.Message{
		ID: "m_staged", Seq: 4, Author: protocol.Author{Kind: "human"}, Text: "focus BiuBot", CreatedAt: time.Now(),
	})
	snap.Sessions = map[string]remote.Session{
		"ses_sup": {
			Inputs: []protocol.PendingInput{
				{ID: "in_s1", SessionID: "ses_sup", State: protocol.InputSteering, MessageID: "m_staged", Text: "focus BiuBot"},
			},
		},
	}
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

	// Simulate live session.inputs + super.message push while Super is busy.
	rem.AddMessage(protocol.Message{
		ID: "m_live_steer", Seq: 4, Author: protocol.Author{Kind: "human"}, Text: "steer live now", CreatedAt: time.Now(),
	})
	rem.Seed(func() remote.Snapshot {
		s := snap
		s.Messages = append(slices.Clone(snap.Messages), protocol.Message{
			ID: "m_live_steer", Seq: 4, Author: protocol.Author{Kind: "human"}, Text: "steer live now", CreatedAt: time.Now(),
		})
		s.Sessions = map[string]remote.Session{
			"ses_sup": {
				Inputs: []protocol.PendingInput{
					{ID: "in_live", SessionID: "ses_sup", State: protocol.InputSteering, MessageID: "m_live_steer", Text: "steer live now"},
				},
			},
		}
		return s
	}())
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
