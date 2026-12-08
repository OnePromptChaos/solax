package shell

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const lookSection = "look"

const (
	defaultSidebar = 268
	minSidebar     = 200
	maxSidebar     = 440

	defaultPanel = 460
	minPanel     = 340
	maxPanel     = 960
	minMain      = 380
	panelShare   = 0.45
)

type look struct {
	Theme         string  `json:"theme,omitempty"`
	Appearance    string  `json:"appearance,omitempty"`
	SidebarWidth  float32 `json:"sidebarWidth,omitempty"`
	SidebarHidden bool    `json:"sidebarHidden,omitempty"`
	PanelWidth    float32 `json:"panelWidth,omitempty"`
}

func loadLook(store *local.Store) look {
	var l look
	store.Read(lookSection, &l)
	if l.SidebarWidth == 0 {
		l.SidebarWidth = defaultSidebar
	}
	l.SidebarWidth = min(max(l.SidebarWidth, minSidebar), maxSidebar)
	if l.PanelWidth == 0 {
		l.PanelWidth = defaultPanel
	}
	l.PanelWidth = min(max(l.PanelWidth, minPanel), maxPanel)
	if !theme.Valid(l.Theme) {
		l.Theme = theme.Default
	}
	return l
}

func (s *Shell) saveLook() { s.store.Write(lookSection, s.look) }

func (s *Shell) toggleSidebar() {
	s.look.SidebarHidden = !s.look.SidebarHidden
	s.saveLook()
}

func (s *Shell) toggleDark() {
	s.look.Appearance = "dark"
	if mygo.Theme.IsDark() {
		s.look.Appearance = "light"
	}
	theme.SetAppearance(s.look.Appearance)
	s.saveLook()
}

func (s *Shell) LookView(c *ui.Context) {
	widget.Row(c, "theme", locales.Theme(), locales.ThemeHelp(), func() {
		ui.Row(c).Width(180).Children(func() {
			if widget.Select(c, "theme", &s.look.Theme, theme.Names).Changed() {
				s.saveLook()
			}
		})
	})
	widget.Row(c, "appearance", locales.Appearance(), locales.AppearanceHelp(), func() {
		ui.Row(c).Width(180).Children(func() {
			if a, ok := widget.Choose(c, "appearance", s.look.Appearance, theme.Appearances, theme.AppearanceLabel); ok {
				s.look.Appearance = a
				theme.SetAppearance(a)
				s.saveLook()
			}
		})
	})
	widget.Row(c, "language", locales.Language(), locales.LanguageHelp(), func() {
		ui.Row(c).Width(180).Children(func() {
			if tag, ok := widget.Choose(c, "language", s.lang, languages(), languageLabel); ok {
				s.setLanguage(tag)
			}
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

func (s *Shell) setLanguage(tag string) {
	s.lang = tag
	if s.win != nil {
		mygo.App.SetLocale(tag)
	}
}
