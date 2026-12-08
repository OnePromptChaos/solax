package text

import (
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"github.com/austiecodes/solax/apps/desktop/internal/actions"
)

func inLocale(t *testing.T, tag string) {
	t.Helper()
	i18n.SetLocaleFunc(func() string { return tag })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
}

func TestActionTitles(t *testing.T) {
	for _, a := range actions.All {
		if _, ok := actionTitles[a.ID]; !ok {
			t.Errorf("action %q has no title", a.ID)
		}
	}
	if got := ActionTitle("panel.toggle"); got != "Toggle Panel" {
		t.Errorf("ActionTitle(panel.toggle) = %q", got)
	}
}

func TestWordsInChinese(t *testing.T) {
	inLocale(t, "zh-Hans")
	if ActionTitle("nav.workflows") != "工作流" || MenuTitle("View") != "显示" || StateWord("running") != "运行中" {
		t.Errorf("titles: %q %q %q", ActionTitle("nav.workflows"), MenuTitle("View"), StateWord("running"))
	}
}

func TestClip(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"short", 10, "short"},
		{"  two\n lines  ", 20, "two lines"},
		{"abcdef", 3, "abc…"},
		{"日本語のテキスト", 3, "日本語…"},
	} {
		if got := Clip(tc.in, tc.n); got != tc.want {
			t.Errorf("Clip(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestTip(t *testing.T) {
	if got, want := Tip("Hide sidebar", "sidebar.toggle"), "Hide sidebar ("+actions.Glyphs("CmdOrCtrl+B")+")"; got != want {
		t.Errorf("Tip = %q, want %q", got, want)
	}
	if got := Tip("Refresh", "no.such.action"); got != "Refresh" {
		t.Errorf("Tip without keys = %q", got)
	}
	if Count(0) != "" || Count(12) != "12" {
		t.Errorf("Count: %q %q", Count(0), Count(12))
	}
}

func TestElapsed(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0:00"},
		{4*time.Minute + 12*time.Second + 900*time.Millisecond, "4:12"},
		{59*time.Minute + 59*time.Second, "59:59"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"},
	} {
		if got := Elapsed(tc.d); got != tc.want {
			t.Errorf("Elapsed(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
