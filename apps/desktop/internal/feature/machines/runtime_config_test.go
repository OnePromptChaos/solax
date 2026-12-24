package machines

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func openConnected(t *testing.T, snap remote.Snapshot, loc string, handler http.HandlerFunc) (*harness, func()) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	var (
		mu   sync.Mutex
		pend []func()
	)
	post := func(fn func()) {
		mu.Lock()
		pend = append(pend, fn)
		mu.Unlock()
	}
	drain := func(h *harness) {
		for range 40 {
			time.Sleep(10 * time.Millisecond)
			mu.Lock()
			fns := pend
			pend = nil
			mu.Unlock()
			if len(fns) == 0 {
				continue
			}
			for _, fn := range fns {
				fn()
			}
			h.tt.Frame()
			h.tt.Frame()
		}
	}

	h := &harness{}
	rem := remote.New(post)
	snap.Client = client.New(srv.URL, "sxc_test")
	rem.Seed(snap)
	t.Cleanup(rem.Disconnect)

	confirm := &widget.Confirm{}
	h.rt = ui.NewRouter(loc)
	h.rt.Transition = ui.PageNone
	h.p = New(rem, confirm, func(loc string) { h.rt.Push(loc) })
	widget.SetChrome(widget.Chrome{Main: h.rt})
	t.Cleanup(func() { widget.SetChrome(widget.Chrome{}) })
	h.tt = ui.NewTester(func() {
		h.rt.View(func(r *ui.Route) {
			if r.Match(route.Machines) {
				h.p.View(r)
				return
			}
			ui.Text("page " + r.Path())
		})
		confirm.View()
	}, 1240, 1400)
	return h, func() { drain(h) }
}

func TestRuntimeConfigExpandEditAndSave(t *testing.T) {
	var (
		mu      sync.Mutex
		saved   protocol.UpdateRuntimeConfigRequest
		putHits int
	)
	h, drain := openConnected(t, sample(), route.Machine("mac_1"), func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/machines/mac_1/runtimes":
			_ = json.NewEncoder(w).Encode(protocol.MachineRuntimeConfigs{
				Runtimes: map[protocol.Kind]protocol.RuntimeConfig{
					protocol.KindClaude: {
						Binary: "/opt/bin/claude",
						Env:    map[string]string{"HTTPS_PROXY": "http://127.0.0.1:7890"},
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/machines/mac_1/runtimes/claude":
			var req protocol.UpdateRuntimeConfigRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			saved = req
			putHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(protocol.UpdateRuntimeConfigResponse{
				Runtime: protocol.KindClaude,
				Config:  protocol.RuntimeConfig{Binary: req.Binary, Env: req.Env},
				Runtimes: []protocol.RuntimeProbe{
					{Kind: protocol.KindClaude, Version: "2.2.0-reloaded", OK: true},
					{Kind: protocol.KindCodex, Problem: "not found in PATH"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	drain()
	if !h.tt.HasText(locales.RuntimeEnvCount(1)) || !h.tt.HasText(locales.RuntimeBinaryBadge()) {
		t.Fatalf("expected runtime config summary chips: %q", h.tt.Texts())
	}

	h.click(t, "claude")
	if !h.tt.HasText(locales.RuntimeEnvVars()) || !h.tt.HasText(locales.RuntimeBinary()) {
		t.Fatalf("expanded editor missing labels: %q", h.tt.Texts())
	}
	if a, ok := h.tt.AccessNamed(locales.RuntimeSave()); !ok || !a.Disabled {
		t.Fatalf("Save should be disabled when clean: %+v", a)
	}

	h.click(t, locales.RuntimeEnvAdd())
	d := h.p.rtCfg.draftFor(protocol.KindClaude)
	if len(d.rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(d.rows))
	}
	d.rows[1].key.Set("BAD KEY")
	d.rows[1].value.Set("v")
	h.tt.Frame()
	if !h.tt.HasText(locales.RuntimeEnvErrKeyInvalid("BAD KEY")) {
		t.Fatalf("expected invalid key validation error: %q", h.tt.Texts())
	}
	if a, _ := h.tt.AccessNamed(locales.RuntimeSave()); !a.Disabled {
		t.Fatal("Save should stay disabled with invalid key")
	}

	d.rows[1].key.Set("CUSTOM_FLAG")
	d.rows[1].value.Set("on")
	h.tt.Frame()
	if a, _ := h.tt.AccessNamed(locales.RuntimeSave()); a.Disabled {
		t.Fatal("Save should be enabled after valid edit")
	}

	h.click(t, "codex")
	if !h.tt.HasText(locales.RuntimeUnsavedBadge()) {
		t.Fatalf("expected unsaved badge when switching rows: %q", h.tt.Texts())
	}
	h.click(t, "claude")

	h.click(t, locales.RuntimeSave())
	drain()

	mu.Lock()
	gotHits := putHits
	gotSaved := saved
	mu.Unlock()
	if gotHits != 1 {
		t.Fatalf("putHits = %d, want 1", gotHits)
	}
	if gotSaved.Binary != "/opt/bin/claude" || gotSaved.Env["HTTPS_PROXY"] != "http://127.0.0.1:7890" || gotSaved.Env["CUSTOM_FLAG"] != "on" {
		t.Fatalf("saved payload = %+v", gotSaved)
	}
	if !h.tt.HasText("2.2.0-reloaded") || !h.tt.HasText(locales.RuntimeSaved()) || !h.tt.HasText(locales.RuntimeEnvCount(2)) {
		t.Fatalf("UI did not reflect saved state: %q", h.tt.Texts())
	}

	d.binary.Set("/tmp/changed")
	h.tt.Frame()
	h.click(t, locales.Cancel())
	if d.binary.Peek() != "/opt/bin/claude" {
		t.Fatalf("Cancel did not revert binary: %q", d.binary.Peek())
	}
}

func TestRuntimeConfigOfflineAndUnsupported(t *testing.T) {
	snap := sample()
	snap.Machines[0].Online = false
	h := open(t, snap, route.Machine("mac_1"))
	h.click(t, "claude")
	if !h.tt.HasText(locales.RuntimeConfigOffline()) {
		t.Fatalf("offline machine missing offline notice: %q", h.tt.Texts())
	}

	h2, drain := openConnected(t, sample(), route.Machine("mac_1"), func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/machines/mac_1/runtimes" {
			http.Error(w, `{"error":"unsupported"}`, http.StatusNotImplemented)
			return
		}
		http.NotFound(w, r)
	})
	drain()
	h2.click(t, "claude")
	if !h2.tt.HasText(locales.RuntimeConfigUnsupported()) {
		t.Fatalf("unsupported daemon missing notice: %q", h2.tt.Texts())
	}
}
