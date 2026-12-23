package settings

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	nameField  = "local"
	urlField   = "http://127.0.0.1:8740"
	tokenField = "sxc_…"
)

func store(t *testing.T, ps ...profile.Profile) *profile.Store {
	t.Helper()
	st, err := profile.Open(filepath.Join(t.TempDir(), "profiles.json"), profile.Keychain{Binary: "../../../testdata/security", Service: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if err := st.Save(p, ""); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

type calls struct {
	edits             []func() error
	useLocal, checked int
}

func open(t *testing.T, st *profile.Store, loc ...string) (*Page, *calls, *ui.Tester) {
	t.Helper()
	k := &calls{}
	errText := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	p := New(remote.New(func(fn func()) { fn() }), st, errText, Actions{
		ChangeProfile: func(edit func() error) { k.edits = append(k.edits, edit) },
		UseLocal:      func() { k.useLocal++ },
		CheckLocal:    func() { k.checked++ },
	})
	startLoc := route.SettingsSection(route.SettingsServer)
	if len(loc) > 0 && loc[0] != "" {
		startLoc = loc[0]
	}
	rt := ui.NewRouter(startLoc)
	rt.Transition = ui.PageNone
	tt := ui.NewTester(func() {
		rt.View(func(r *ui.Route) { p.View(r) })
	}, 1240, 1400)
	return p, k, tt
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

func value(t *testing.T, tt *ui.Tester, field string) string {
	t.Helper()
	a, ok := tt.AccessNamed(field)
	if !ok {
		t.Fatalf("no field %q: %q", field, tt.Texts())
	}
	return a.Value
}

func TestSectionsAndPanels(t *testing.T) {
	p, _, tt := open(t, store(t), route.Settings)
	title := ui.NewSignal("First")
	p.AddSection("one", title.Get, func() { ui.Text("row one") })
	p.AddSection("two", func() string { return "Second" }, func() { ui.Text("row two") })
	p.AddPanel(Panel{
		ID:       route.SettingsBots,
		Group:    GroupWorkspace,
		Icon:     icon.Bot,
		Title:    locales.NavBots,
		Keywords: func() string { return "persona custom instructions" },
		View:     func() { ui.Text("bots embedded panel") },
	})
	tt.Frame()
	texts := tt.Texts()
	at := func(s string) int { return slices.Index(texts, s) }
	order := []int{at("First"), at("row one"), at("Second"), at("row two")}
	if slices.Contains(order, -1) || !slices.IsSorted(order) {
		t.Fatalf("sections out of order %v: %q", order, texts)
	}
	title.Set("Premier")
	tt.Frame()
	if !tt.HasText("Premier") || tt.HasText("First") {
		t.Fatalf("the title was not read again: %q", tt.Texts())
	}

	// Switch to embedded Bots panel via TOC.
	click(t, tt, locales.NavBots())
	if !tt.HasText("bots embedded panel") {
		t.Fatalf("TOC did not open bots panel: %q", tt.Texts())
	}

	// Search filters TOC and jumps to matching panel.
	click(t, tt, locales.SettingsSearchPlaceholder())
	tt.Type("persona")
	tt.Frame()
	if !tt.HasText("bots embedded panel") || tt.HasText(locales.SettingsServerProfiles()) {
		t.Fatalf("search did not filter panels: %q", tt.Texts())
	}
}

func TestSave(t *testing.T) {
	hits := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.URL.Path + " " + r.Header.Get("Authorization")
	}))
	defer srv.Close()
	st := store(t)
	p, k, tt := open(t, st)
	click(t, tt, nameField)
	tt.Type("home")
	click(t, tt, urlField)
	tt.Type(srv.URL + "/")
	click(t, tt, tokenField)
	tt.Type("sxc_1")
	tt.Frame()
	click(t, tt, locales.SaveConnect())
	if len(k.edits) != 1 || p.token.Peek() != "" {
		t.Fatalf("Save: %d changes, token %q", len(k.edits), p.token.Peek())
	}
	if err := k.edits[0](); err != nil {
		t.Fatal(err)
	}
	if a, ok := st.Active(); !ok || a.Name != "home" || a.Server != srv.URL {
		t.Fatalf("active profile = %+v %v", a, ok)
	}
	close(hits)
	var got []string
	for h := range hits {
		got = append(got, h)
	}
	if !slices.Equal(got, []string{"/healthz Bearer sxc_1", "/v1/bots Bearer sxc_1"}) {
		t.Fatalf("server saw %q", got)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer bad.Close()
	if err := saveServer(st, profile.Profile{Name: "work", Server: bad.URL}, "sxc_2"); err == nil {
		t.Fatal("a server that refuses the token saved without an error")
	}
}

func TestUse(t *testing.T) {
	st := store(t, profile.Profile{Name: "work", Server: "http://work"}, profile.Profile{Name: "home", Server: "http://home"})
	if err := st.Use("home"); err != nil {
		t.Fatal(err)
	}
	_, k, tt := open(t, st)
	if !tt.HasText(locales.SavedProfiles()) || !tt.HasText("http://work") {
		t.Fatalf("no profiles: %q", tt.Texts())
	}
	click(t, tt, locales.Use())
	if len(k.edits) != 1 {
		t.Fatalf("Use gave %d changes", len(k.edits))
	}
	if err := k.edits[0](); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.Active(); a.Name != "work" {
		t.Fatalf("active profile = %+v", a)
	}
}

func TestLocal(t *testing.T) {
	p, k, tt := open(t, store(t))
	if !tt.HasText(locales.LocalNotSetUp()) {
		t.Fatalf("no local hint: %q", tt.Texts())
	}
	click(t, tt, locales.CheckAgain())
	if k.checked != 1 {
		t.Fatalf("checked %d times", k.checked)
	}

	p.SetLocal(profile.Local{}, errors.New("bad config.toml"))
	tt.Frame()
	if !tt.HasText("bad config.toml") {
		t.Fatalf("the read error is not shown: %q", tt.Texts())
	}
	p.SetLocal(profile.Local{Server: "http://10.0.0.2:8740"}, nil)
	tt.Frame()
	if !tt.HasText(locales.AnotherHost()) {
		t.Fatalf("a remote server is not shown: %q", tt.Texts())
	}
	p.SetLocal(profile.Local{Server: urlField}, nil)
	tt.Frame()
	click(t, tt, locales.UseThisServer())
	if k.useLocal != 1 {
		t.Fatalf("useLocal ran %d times", k.useLocal)
	}
	p.name.Set(profile.LocalName)
	p.server.Set(urlField)
	tt.Frame()
	if a, ok := tt.AccessNamed(locales.InUse()); !ok || !a.Disabled {
		t.Fatalf("In use: %+v %v", a, ok)
	}
}

func TestReset(t *testing.T) {
	st := store(t, profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"})
	p, _, tt := open(t, st)
	if value(t, tt, nameField) != "home" || value(t, tt, urlField) != "http://home" {
		t.Fatalf("form = %q %q, want the active profile", value(t, tt, nameField), value(t, tt, urlField))
	}
	p.name.Set("edited")
	p.token.Set("sxc_typed")
	if err := st.Use("work"); err != nil {
		t.Fatal(err)
	}
	p.Reset()
	tt.Frame()
	if p.token.Peek() != "" || value(t, tt, nameField) != "work" || value(t, tt, urlField) != "http://work" {
		t.Fatalf("after Reset: form %q %q token %q", value(t, tt, nameField), value(t, tt, urlField), p.token.Peek())
	}
}

func TestModalViewOpenExpandSearchAndClose(t *testing.T) {
	st := store(t, profile.Profile{Name: "home", Server: "http://home"})
	p := New(remote.New(func(fn func()) { fn() }), st, func(err error) string { return "" }, Actions{})
	selectedBots := 0
	p.AddPanel(Panel{
		ID:       route.SettingsBots,
		Group:    GroupWorkspace,
		Icon:     icon.Bot,
		Title:    locales.NavBots,
		Keywords: func() string { return "persona instructions" },
		OnSelect: func() { selectedBots++ },
		View:     func() { ui.Text("bots modal panel") },
	})

	tt := ui.NewTester(func() {
		ui.Text("background workbench")
		p.ModalView()
	}, 1280, 860)
	defer tt.Close()

	if p.PeekOpen() || tt.HasText(locales.SettingsSearchPlaceholder()) {
		t.Fatalf("modal should start closed: open=%v texts=%q", p.PeekOpen(), tt.Texts())
	}

	p.Open(route.SettingsBots)
	tt.Frame()
	if !p.PeekOpen() || selectedBots != 1 || !tt.HasText("bots modal panel") {
		t.Fatalf("Open(bots) failed: open=%v selected=%d texts=%q", p.PeekOpen(), selectedBots, tt.Texts())
	}

	// Expand fills workbench between modalTopInset and modalBottomInset.
	click(t, tt, locales.SettingsExpand())
	if !p.Expanded() {
		t.Fatal("expected modal expanded after click")
	}
	wExp, hExp := modalDimensions(ui.Size{Width: 1280, Height: 860}, true)
	if wExp != 1280-2*modalSideInset || hExp != 860-modalTopInset-modalBottomInset {
		t.Fatalf("expanded dimensions = (%v, %v), want (%v, %v)", wExp, hExp, 1280-2*modalSideInset, 860-modalTopInset-modalBottomInset)
	}
	// Narrow window clamps safely without overflowing.
	wSmall, hSmall := modalDimensions(ui.Size{Width: 500, Height: 400}, false)
	if wSmall > 500-32 || hSmall > 400-32 {
		t.Fatalf("narrow window dimensions overflowed: (%v, %v)", wSmall, hSmall)
	}

	// Restore returns to floating mode.
	click(t, tt, locales.SettingsRestore())
	if p.Expanded() {
		t.Fatal("expected modal restored after click")
	}

	// Query clears on Close via Escape.
	click(t, tt, locales.SettingsSearchPlaceholder())
	tt.Type("persona")
	tt.Frame()
	if p.query.Peek() != "persona" {
		t.Fatalf("query = %q, want persona", p.query.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if p.PeekOpen() || p.query.Peek() != "" {
		t.Fatalf("Escape did not close and clear query: open=%v query=%q", p.PeekOpen(), p.query.Peek())
	}

	// Toggle opens and closes cleanly.
	p.Toggle()
	tt.Frame()
	if !p.PeekOpen() {
		t.Fatal("Toggle did not open modal")
	}
	p.Toggle()
	tt.Frame()
	if p.PeekOpen() {
		t.Fatal("Toggle did not close modal")
	}

	if u, se, ow := tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites(); len(u)+len(se)+len(ow) > 0 {
		t.Fatalf("modal reactive issues: untracked=%v static=%v owned=%v", u, se, ow)
	}
}
