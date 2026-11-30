package widget

import (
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
	q    Question
	open bool
}

func (cf *Confirm) Ask(q Question) {
	cf.q, cf.open = q, true
}

func (cf *Confirm) Reset() { *cf = Confirm{} }

func (cf *Confirm) View(c *ui.Context) {
	if !cf.open {
		return
	}
	pal := theme.For(c)
	q := cf.q
	run := false
	ui.DialogBase(c.Key("confirm"), &cf.open, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.Overlay)
		theme.Floating(panel.Width(400).Padding(20).Gap(6).Radius(16).Background(pal.Popover), pal).Label(q.Title)
		ui.Text(c, q.Title).FontSize(14).FontWeight(600).TextColor(pal.Text)
		ui.Text(c, q.Detail).FontSize(13).TextColor(pal.TextMuted).LineHeight(1.45)
		ui.Row(c).Gap(8).Justify(ui.End).Margin(16, 0, 0, 0).Children(func() {
			keep := q.Keep
			if keep == "" {
				keep = locales.Cancel()
			}
			if Button(c, "cancel", keep, PlainButton, false) {
				cf.open = false
			}
			kind := PrimaryButton
			if q.Destroy {
				kind = DangerButton
			}
			if buttonBase(c, "ok", q.Action, kind, false).AutoFocus().Clicked() || c.Shortcut(0, ui.KeyEnter) {
				run = true
			}
		})
	})
	if run || !cf.open {
		cf.Reset()
	}
	if run {
		q.Run()
	}
}
