package widget

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type Composer struct {
	Key, Placeholder string
	Draft            *string
	Disabled         bool
	Busy             bool
	Focus            bool
	Info             func()
	Send             func(text string)
	Stop             func()
}

func (cm Composer) View(c *ui.Context) {
	pal := theme.For(c)
	ready := !cm.Disabled && !cm.Busy && strings.TrimSpace(*cm.Draft) != ""
	submit := func(text string) {
		if text = strings.TrimSpace(text); text != "" && !cm.Disabled && !cm.Busy {
			cm.Send(text)
		}
	}
	ui.Row(c.Key(cm.Key)).Justify(ui.Center).Padding(0, Gutter, 16, Gutter).Shrink(0).Children(func() {
		box := ui.Column(c).Grow(1).MinWidth(0).MaxWidth(ReadW).Radius(20).Cursor(ui.CursorText)
		var in ui.Element
		box.Children(func() {
			in = ui.TextAreaBase(c.Key("in"), cm.Draft).Lines(1, 9).Padding(14, 16, 6, 16).
				FontSize(14).LineHeight(1.5).Placeholder(cm.Placeholder).Label(cm.Placeholder).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key != ui.KeyEnter || k.Mods != 0 {
						return false
					}
					submit(k.Text())
					return true
				})
			if cm.Focus {
				in.AutoFocus()
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 8, 8, 12).Children(func() {
				if cm.Info != nil {
					cm.Info()
				}
				ui.Spacer(c)
				if cm.Stop != nil && !cm.Busy && strings.TrimSpace(*cm.Draft) == "" {
					stopButton(c, pal, cm.Stop)
				} else {
					sendButton(c, pal, ready, cm.Busy, func() { submit(*cm.Draft) })
				}
			})
		})
		focus := box.Animate("focus", b2f(in.Focused()), 120*time.Millisecond)
		box.Background(pal.Composer).InsetShadow(0, 0, 0, 1, pal.Text.Alpha(0.1+0.08*focus))
		if !pal.Dark {
			box.Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, 0.05)).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.03))
		}
	})
}

func sendButton(c *ui.Context, pal *theme.Palette, ready, busy bool, send func()) {
	b := ui.ButtonBase(c.Key("send")).Size(28, 28).Radius(14).Center().Label(locales.Send()).Disabled(!ready).
		Tooltip(locales.SendTip())
	bg, fg := pal.Chip, pal.TextFaint
	if ready {
		bg, fg = pal.Text, pal.Card
		if b.Hovered() {
			bg = bg.Mix(pal.Card, 0.15)
		}
	}
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond})).TextColor(fg)
	b.Children(func() {
		if busy {
			StatusIcon(c, "running", false, 13)
		} else {
			ui.Icon(c, icon.Send).Size(13, 13)
		}
	})
	if b.Clicked() && ready {
		send()
	}
}

func stopButton(c *ui.Context, pal *theme.Palette, stop func()) {
	b := ui.ButtonBase(c.Key("stop")).Size(28, 28).Radius(14).Center().Label(locales.Stop()).Tooltip(locales.StopTip())
	bg := pal.Text
	if b.Hovered() {
		bg = bg.Mix(pal.Card, 0.15)
	}
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	b.Children(func() {
		ui.Box(c).Size(10, 10).Radius(2).Background(pal.Card)
	})
	if b.Clicked() {
		stop()
	}
}
