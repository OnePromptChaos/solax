package theme

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestThemes(t *testing.T) {
	if !slices.Equal(Names, []string{"github", "vscode"}) || len(palettes) != len(Names) {
		t.Fatalf("unexpected themes: %v", Names)
	}
	for _, name := range Names {
		if !Valid(name) || palette(name, false).Dark || !palette(name, true).Dark {
			t.Errorf("missing light or dark palette for %q", name)
		}
		for _, base := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
			p := palette(name, base.Dark)
			th := UI(base, p)
			if th.AccentText == th.Accent || p.OnSolid == p.Danger || p.OnPrimary == p.Primary {
				t.Errorf("filled controls in %q need contrasting text (dark=%t)", name, base.Dark)
			}
		}
	}
	for _, name := range []string{"mist", "monochrome"} {
		if Default != GitHub || Valid(name) || palette(name, true) != palette(GitHub, true) {
			t.Errorf("retired theme %q must fall back to GitHub", name)
		}
	}
}

func TestBaseFontSize(t *testing.T) {
	t.Cleanup(func() { SetFontSize(DefaultFontSize) })
	for _, tc := range []struct{ size, want int }{
		{0, 12}, {MinFontSize - 1, 12}, {MinFontSize, MinFontSize},
		{13, 13}, {15, 15}, {MaxFontSize, MaxFontSize}, {MaxFontSize + 1, 12},
	} {
		SetFontSize(tc.size)
		if got := FontPoints(13); got != float32(tc.want) {
			t.Errorf("body font size for %d = %v, want %d", tc.size, got, tc.want)
		}
		if got := UI(ui.LightTheme(), ForDark(false)).FontSize; got != float32(tc.want) {
			t.Errorf("base font size for %d = %v, want %d", tc.size, got, tc.want)
		}
	}
}

func TestVSCodeDefault(t *testing.T) {
	for _, tc := range []struct {
		dark                     bool
		editor, sidebar, primary string
	}{
		{false, "#ffffff", "#fafafd", "#0069cc"},
		{true, "#121314", "#191a1b", "#297aa0"},
	} {
		p := palette(VSCode, tc.dark)
		if p.Card != s.Hex(tc.editor) || p.Chrome != s.Hex(tc.sidebar) || p.Primary != s.Hex(tc.primary) || p.ActiveTab != p.Card {
			t.Errorf("unexpected VS Code palette (dark=%t): %+v", tc.dark, p)
		}
	}
}

func TestFileExtColorThemeSafe(t *testing.T) {
	dark := ForDark(true)
	light := ForDark(false)
	for _, fp := range []string{"/repo/main.go", "/repo/README.md", "/repo/config.json", "/repo/ci.yaml", "/repo/app.ts", "/repo/index.js"} {
		fn := FileExtColor(fp)
		if fn == nil {
			t.Fatalf("expected icon color for %q", fp)
		}
		if fn(dark).A == 0 || fn(light).A == 0 {
			t.Fatalf("transparent icon color for %q", fp)
		}
	}
	if fn := FileExtColor("/repo/Makefile"); fn != nil {
		t.Fatalf("expected nil tint for plain Makefile")
	}
}
