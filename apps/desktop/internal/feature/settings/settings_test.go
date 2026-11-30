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
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const (
	nameField  = "local"
	urlField   = "http://127.0.0.1:8740"
	tokenField = "sxc_…"
)

type mem map[string]string

func (m mem) Get(p string) (string, error) { return m[p], nil }
func (m mem) Set(p, t string) error        { m[p] = t; return nil }
func (m mem) Delete(p string) error        { delete(m, p); return nil }

func store(t *testing.T, ps ...profile.Profile) *profile.Store {
	t.Helper()
	st, err := profile.Open(filepath.Join(t.TempDir(), "profiles.json"), mem{})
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

func open(t *testing.T, st *profile.Store) (*Page, *calls, *ui.Tester) {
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
	rt := ui.NewRouter(route.Settings())
	tt := ui.NewTester(func(c *ui.Context) {
		rt.View(c, func(r *ui.Route) { p.View(c, r) })
	}, 1240, 1400)
	return p, k, tt
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
}

func value(t *testing.T, tt *ui.Tester, field string) string {
	t.Helper()
	a, ok := tt.Access(field)
	if !ok {
		t.Fatalf("no field %q: %q", field, tt.Texts())
	}
	return a.Value
}

func TestSections(t *testing.T) {
	p, _, tt := open(t, store(t))
	title := "First"
	p.AddSection("one", func() string { return title }, func(c *ui.Context) { ui.Text(c, "row one") })
	p.AddSection("two", func() string { return "Second" }, func(c *ui.Context) { ui.Text(c, "row two") })
	tt.Frame()
	texts := tt.Texts()
	at := func(s string) int { return slices.Index(texts, s) }
	order := []int{at("First"), at("row one"), at("Second"), at("row two"), at(locales.ThisMac()), at(locales.SettingsServer())}
	if slices.Contains(order, -1) || !slices.IsSorted(order) {
		t.Fatalf("sections out of order %v: %q", order, texts)
	}
	title = "Premier"
	tt.Frame()
	if !tt.HasText("Premier") || tt.HasText("First") {
		t.Fatalf("the title was not read again: %q", tt.Texts())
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
	if len(k.edits) != 1 || p.token != "" {
		t.Fatalf("Save: %d changes, token %q", len(k.edits), p.token)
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
	if !slices.Equal(got, []string{"/healthz Bearer sxc_1", "/v1/agents Bearer sxc_1"}) {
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
	p.name, p.server = profile.LocalName, urlField
	tt.Frame()
	if a, ok := tt.Access(locales.InUse()); !ok || !a.Disabled {
		t.Fatalf("In use: %+v %v", a, ok)
	}
}

func TestReset(t *testing.T) {
	st := store(t, profile.Profile{Name: "home", Server: "http://home"}, profile.Profile{Name: "work", Server: "http://work"})
	p, _, tt := open(t, st)
	if value(t, tt, nameField) != "home" || value(t, tt, urlField) != "http://home" {
		t.Fatalf("form = %q %q, want the active profile", value(t, tt, nameField), value(t, tt, urlField))
	}
	p.name, p.token = "edited", "sxc_typed"
	if err := st.Use("work"); err != nil {
		t.Fatal(err)
	}
	p.Reset()
	tt.Frame()
	if p.token != "" || value(t, tt, nameField) != "work" || value(t, tt, urlField) != "http://work" {
		t.Fatalf("after Reset: form %q %q token %q", value(t, tt, nameField), value(t, tt, urlField), p.token)
	}
}
