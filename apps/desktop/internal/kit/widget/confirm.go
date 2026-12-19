package widget

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type Question struct {
	Title, Detail string
	Action, Keep  string
	Destroy       bool
	Run           func()
}

type Confirm struct {
	q    *ui.Signal[Question]
	open *ui.Signal[bool]
}

func (cf *Confirm) ensure() {
	if cf.open == nil {
		cf.open = ui.NewSignal(false)
		cf.q = ui.NewSignalFunc(Question{}, nil)
	}
}

func (cf *Confirm) Ask(q Question) {
	cf.ensure()
	cf.q.Set(q)
	cf.open.Set(true)
}

func (cf *Confirm) Reset() {
	cf.ensure()
	cf.open.Set(false)
	cf.q.Set(Question{})
}

func (cf *Confirm) View() {
	cf.ensure()
	ui.DialogBase(cf.open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.Overlay))
		panel.Label(func() string { return cf.q.Get().Title }).Style(
			s.Width(400), s.Padding(20), s.Gap(6), s.Radius(16), s.Background(theme.Popover),
			theme.Floating(),
		)
		ui.Dynamic(func() {
			q := cf.q.Get()
			if q.Title == "" && q.Action == "" {
				return
			}
			accept := func() {
				cf.Reset()
				if q.Run != nil {
					q.Run()
				}
			}
			ui.Shortcut(0, ui.KeyEnter, accept)
			ui.Text(q.Title).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
			ui.Text(q.Detail).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.LineHeight(1.45))
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Margin(16, 0, 0, 0)).Children(func() {
				keep := q.Keep
				if keep == "" {
					keep = locales.Cancel()
				}
				Button(keep, PlainButton, false, cf.Reset)
				kind := PrimaryButton
				if q.Destroy {
					kind = DangerButton
				}
				Button(q.Action, kind, false, accept).AutoFocus()
			})
		})
	})
}
