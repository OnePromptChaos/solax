package shell

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const lookSection = "look"

const (
	defaultSidebar = 280
	minSidebar     = 220
	maxSidebar     = 440

	defaultPanel = 460
	minPanel     = 300
	minMain      = 320
	panelShare   = 0.45
)

type look struct {
	Theme         string  `json:"theme,omitempty"`
	Appearance    string  `json:"appearance,omitempty"`
	FontSize      int     `json:"font_size,omitempty"`
	SidebarWidth  float32 `json:"sidebarWidth,omitempty"`
	SidebarHidden bool    `json:"sidebarHidden,omitempty"`
	PanelWidth    float32 `json:"panelWidth,omitempty"`
	EditorRatio   float32 `json:"editorRatio,omitempty"`
	ActiveView    string  `json:"activeView,omitempty"`
}

func loadLook(store *local.Store) look {
	var l look
	store.Read(lookSection, &l)
	l.FontSize = theme.NormalizeFontSize(l.FontSize)
	if l.SidebarWidth == 0 {
		l.SidebarWidth = defaultSidebar
	}
	l.SidebarWidth = min(max(l.SidebarWidth, minSidebar), maxSidebar)
	if l.PanelWidth == 0 {
		l.PanelWidth = defaultPanel
	}
	l.PanelWidth = max(l.PanelWidth, minPanel)
	l.EditorRatio = clampEditorRatio(l.EditorRatio)
	if !theme.Valid(l.Theme) {
		l.Theme = theme.Default
	}
	if l.ActiveView == "activity" {
		l.ActiveView = "projects"
	}
	return l
}

func (sh *Shell) syncLookSignals() {
	sh.themeSig.Set(sh.look.Theme)
	sh.appearanceSig.Set(sh.look.Appearance)
	sh.fontSizeSig.Set(sh.look.FontSize)
	sh.sidebarWidth.Set(sh.look.SidebarWidth)
	sh.sidebarHidden.Set(sh.look.SidebarHidden)
	sh.panelWidthSig.Set(sh.look.PanelWidth)
	sh.editorRatio.Set(clampEditorRatio(sh.look.EditorRatio))
	if sh.look.ActiveView != "" {
		sh.activeView.Set(sh.look.ActiveView)
	}
	theme.Set(sh.look.Theme)
	theme.SetFontSize(sh.look.FontSize)
}

func (sh *Shell) saveLook() {
	sh.syncLookSignals()
	sh.store.Write(lookSection, sh.look)
}

func (sh *Shell) toggleSidebar() {
	sh.look.SidebarHidden = !sh.look.SidebarHidden
	sh.saveLook()
}

func (sh *Shell) toggleDark() {
	sh.look.Appearance = "dark"
	if mygo.Theme.IsDark() {
		sh.look.Appearance = "light"
	}
	theme.SetAppearance(sh.look.Appearance)
	sh.saveLook()
}

func (sh *Shell) LookView() {
	widget.Row("theme", locales.Theme(), locales.ThemeHelp(), func() {
		ui.Row().Style(s.Width(180)).Children(func() {
			widget.Choose(sh.themeSig, theme.Names, theme.Label, func(v string) {
				sh.look.Theme = v
				sh.saveLook()
			})
		})
	})
	widget.Row("appearance", locales.Appearance(), locales.AppearanceHelp(), func() {
		ui.Row().Style(s.Width(180)).Children(func() {
			widget.Choose(sh.appearanceSig, theme.Appearances, theme.AppearanceLabel, func(a string) {
				sh.look.Appearance = a
				theme.SetAppearance(a)
				sh.saveLook()
			})
		})
	})
	widget.Row("font-size", locales.FontSize(), locales.FontSizeHelp(theme.DefaultFontSize), func() {
		setSize := func(size int) {
			sh.look.FontSize = size
			sh.saveLook()
		}
		ui.Row().Style(s.Width(180), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			widget.Stepper(sh.fontSizeSig, theme.MinFontSize, theme.MaxFontSize, nil, setSize)
			widget.Button(locales.ResetFontSize(), widget.PlainButton, func() bool {
				return sh.fontSizeSig.Get() == theme.DefaultFontSize
			}, func() { setSize(theme.DefaultFontSize) })
		})
	})
	widget.Row("language", locales.Language(), locales.LanguageHelp(), func() {
		ui.Row().Style(s.Width(180)).Children(func() {
			widget.Choose(sh.langSig, languages(), languageLabel, sh.setLanguage)
		})
	})
}

const langSystem = ""

func languages() []string { return []string{langSystem, "en", "zh-Hans"} }

func languageLabel(tag string) string {
	if tag == langSystem {
		return locales.LanguageSystem()
	}
	return i18n.Autonym(tag)
}

func (sh *Shell) setLanguage(tag string) {
	sh.lang = tag
	sh.langSig.Set(tag)
	if sh.win != nil {
		mygo.App.SetLocale(tag)
	}
}
