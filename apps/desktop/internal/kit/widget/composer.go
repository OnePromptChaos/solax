package widget

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/ir"
)

type Composer struct {
	Key, Placeholder string
	Draft            *string
	Commands         []ir.Command
	Disabled         bool
	Busy             bool
	Focus            bool
	Info             func()
	Send             func(text string)
	Stop             func()
}

type slashState struct {
	box       ui.Handle
	index     int
	lastQuery string
	dismissed string
	reveal    bool
	caretEnd  bool
}

func (cm Composer) View(c *ui.Context) {
	pal := theme.For(c)
	unsup, isUnsup := ir.UnsupportedCommand(cm.Commands, *cm.Draft)
	trimmed := strings.TrimSpace(*cm.Draft)
	ready := !cm.Disabled && !cm.Busy && trimmed != "" && !isUnsup
	submit := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || cm.Disabled || cm.Busy {
			return
		}
		if _, bad := ir.UnsupportedCommand(cm.Commands, text); bad {
			return
		}
		cm.Send(text)
	}

	outer := ui.Row(c.Key(cm.Key)).Justify(ui.Center).Padding(0, Gutter, 16, Gutter).Shrink(0)
	st := ui.Local(outer, "slash", func() slashState { return slashState{index: -1} })

	query, hasPrefix := ir.SlashPrefix(*cm.Draft)
	var matches []ir.Command
	if !cm.Disabled && !cm.Busy && hasPrefix && len(cm.Commands) > 0 {
		matches = ir.SuggestCommands(cm.Commands, ir.CommandScopeSuper, *cm.Draft)
	}
	supported := countSupported(matches)
	if !hasPrefix || query != st.lastQuery {
		st.lastQuery = query
		if supported > 0 {
			st.index = 0
		} else {
			st.index = -1
		}
		st.reveal = true
	}
	st.index = clampSlashIndex(st.index, supported)

	var box, in ui.Element
	var picked string
	cmds := cm.Commands

	outer.Children(func() {
		box = ui.Column(c).Bind(&st.box).Grow(1).MinWidth(0).MaxWidth(ReadW).Radius(20).Cursor(ui.CursorText)
		box.Children(func() {
			in = ui.TextAreaBase(c.Key("in"), cm.Draft).Lines(1, 9).Padding(14, 16, 6, 16).
				FontSize(14).LineHeight(1.5).Placeholder(cm.Placeholder).Label(cm.Placeholder).
				OnTextKey(func(k ui.TextKey) bool {
					return handleSlashKey(k, st, cmds, cm.Disabled || cm.Busy, submit)
				})
			if cm.Focus {
				in.AutoFocus()
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 8, 8, 12).Children(func() {
				if isUnsup {
					ui.Text(c, locales.CommandUnsupportedHint(unsup.Name)).FontSize(12.5).TextColor(pal.Attention).SingleLine().Ellipsis("…").MinWidth(0)
				} else if cm.Info != nil {
					cm.Info()
				}
				ui.Spacer(c)
				if cm.Stop != nil && !cm.Busy && trimmed == "" {
					stopButton(c, pal, cm.Stop)
				} else {
					sendButton(c, pal, ready, cm.Busy, func() { submit(*cm.Draft) })
				}
			})
		})
		focused := in.Focused()
		focus := box.Animate("focus", b2f(focused), 120*time.Millisecond)
		box.Background(pal.Composer).InsetShadow(0, 0, 0, 1, pal.Text.Alpha(0.1+0.08*focus))
		if !pal.Dark {
			box.Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, 0.05)).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.03))
		}

		if focused && len(matches) > 0 && *cm.Draft != st.dismissed {
			picked = slashPopup(c, pal, box, st, matches)
		}
		if picked != "" {
			oldLen := utf8.RuneCountInString(*cm.Draft)
			newLen := utf8.RuneCountInString(picked)
			*cm.Draft = picked
			in.ReplaceText(0, oldLen, picked)
			in.SetTextSelection(newLen, newLen)
		} else if st.caretEnd {
			st.caretEnd = false
			n := utf8.RuneCountInString(*cm.Draft)
			in.SetTextSelection(n, n)
		}
	})
}

func handleSlashKey(k ui.TextKey, st *slashState, cmds []ir.Command, blocked bool, submit func(string)) bool {
	enter := k.Key == ui.KeyEnter && k.Mods == 0
	if blocked {
		return enter
	}
	text := k.Text()
	var live []ir.Command
	if _, ok := ir.SlashPrefix(text); ok && len(cmds) > 0 && text != st.dismissed {
		live = ir.SuggestCommands(cmds, ir.CommandScopeSuper, text)
	}
	sup := countSupported(live)

	if len(live) > 0 && k.Mods == 0 && k.Key == ui.KeyEscape {
		st.dismissed = text
		k.SetText(text)
		return true
	}
	if len(live) > 0 && ((k.Mods == 0 && k.Key == ui.KeyDown) || (k.Mods == ui.Ctrl && k.Key == ui.KeyN)) {
		if sup > 0 {
			st.index = (clampSlashIndex(st.index, sup) + 1) % sup
			st.reveal = true
			k.SetText(text)
		}
		return true
	}
	if len(live) > 0 && ((k.Mods == 0 && k.Key == ui.KeyUp) || (k.Mods == ui.Ctrl && k.Key == ui.KeyP)) {
		if sup > 0 {
			st.index = (clampSlashIndex(st.index, sup) - 1 + sup) % sup
			st.reveal = true
			k.SetText(text)
		}
		return true
	}
	if len(live) > 0 && k.Mods == 0 && k.Key == ui.KeyTab {
		if sup > 0 {
			chosen := live[clampSlashIndex(st.index, sup)]
			k.SetText("/" + chosen.Name + " ")
			st.caretEnd = true
		}
		return true
	}
	if !enter {
		return false
	}
	if _, bad := ir.UnsupportedCommand(cmds, text); bad {
		return true
	}
	if sup > 0 {
		chosen := live[clampSlashIndex(st.index, sup)]
		if !exactCommandToken(chosen, text) {
			k.SetText("/" + chosen.Name + " ")
			st.caretEnd = true
			return true
		}
	}
	submit(text)
	return true
}

func exactCommandToken(cmd ir.Command, draft string) bool {
	q, ok := ir.SlashPrefix(draft)
	if !ok || q == "" {
		return false
	}
	if strings.EqualFold(cmd.Name, q) {
		return true
	}
	for _, a := range cmd.Aliases {
		if strings.EqualFold(a, q) {
			return true
		}
	}
	return false
}

func countSupported(cmds []ir.Command) int {
	n := 0
	for _, c := range cmds {
		if c.Supported() {
			n++
		}
	}
	return n
}

func clampSlashIndex(idx, supported int) int {
	if supported <= 0 {
		return -1
	}
	if idx < 0 || idx >= supported {
		return 0
	}
	return idx
}

func slashPopup(c *ui.Context, pal *theme.Palette, anchor ui.Element, st *slashState, cmds []ir.Command) string {
	var picked string
	reveal := st.reveal
	st.reveal = false
	w := st.box.Bounds(c).W
	if w <= 0 {
		w = 480
	}
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("slash-menu")).Width(min(w, ReadW)).MaxHeight(260).
			AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(8, 0, 8, 0).
			Radius(14).Background(pal.Popover).Clip().KeepFocus().Label(locales.SlashCommands())
		theme.Floating(panel, pal)
		panel.Children(func() {
			ui.Scroll(c.Key("list")).MaxHeight(248).Padding(6).Children(func() {
				for i, cmd := range cmds {
					ok := cmd.Supported()
					row := ui.Row(c.Key(cmd.Name)).MinHeight(34).Padding(6, 10).Gap(8).AlignItems(ui.Center).Radius(8).Label("/" + cmd.Name)
					if ok {
						row.Cursor(ui.CursorPointer)
						if i == st.index {
							row.Background(pal.RowSelected)
							if reveal {
								row.ScrollIntoView()
							}
						} else if row.Hovered() {
							row.Background(pal.RowHover)
						}
						if row.Clicked() {
							picked = "/" + cmd.Name + " "
						}
					} else {
						row.Opacity(0.55)
					}
					row.Children(func() {
						nameCol := pal.Text
						if !ok {
							nameCol = pal.TextMuted
						}
						ui.Text(c, "/"+cmd.Name).FontSize(13).FontWeight(550).TextColor(nameCol).SingleLine().Shrink(0)
						if cmd.ArgsHint != "" && ok {
							ui.Text(c, cmd.ArgsHint).FontSize(12).TextColor(pal.TextFaint).SingleLine().Ellipsis("…").MaxWidth(160)
						}
						if cmd.Description != "" {
							ui.Text(c, cmd.Description).FontSize(12.5).TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						} else {
							ui.Spacer(c)
						}
						if !ok {
							Chip(c, locales.CommandTerminalOnly(), MarkQuiet)
						}
					})
				}
			})
		})
	})
	return picked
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
