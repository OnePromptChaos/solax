package widget

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/command"
)

type Composer struct {
	Key             string
	Placeholder     string
	PlaceholderFunc func() string
	SendLabel       string
	Draft           *ui.Signal[string]
	Commands        func() []command.Command
	Disabled        func() bool
	ReadOnly        func() bool
	Ready           func() bool
	Busy            func() bool
	CanStop         func() bool
	Stopping        func() bool
	Focus           bool
	AllowCmdEnter   bool
	Leading         func(size ui.Reader[ui.Size])
	Context         func() ComposerContext
	Config          SessionConfigSpec
	Quotes          func() []CodeQuote
	OnOpenQuote     func(CodeQuote)
	OnRemoveQuote   func(id string)
	Send            func(text string)
	Stop            func()
}

func (cm Composer) placeholder() func() string {
	if cm.PlaceholderFunc != nil {
		return cm.PlaceholderFunc
	}
	return func() string { return cm.Placeholder }
}

type slashQuery struct {
	q   string
	has bool
	sup int
}

func (cm Composer) View() {
	isDisabled := func() bool { return cm.Disabled != nil && cm.Disabled() }
	isBusy := func() bool { return cm.Busy != nil && cm.Busy() }
	canStop := func() bool {
		if cm.Stop == nil {
			return false
		}
		if cm.CanStop != nil {
			return cm.CanStop()
		}
		return true
	}
	getCommands := func() []command.Command {
		if cm.Commands == nil {
			return nil
		}
		return cm.Commands()
	}

	unsupName := ui.NewMemo(func() string {
		u, ok := command.Unsupported(getCommands(), cm.Draft.Get())
		if !ok {
			return ""
		}
		return u.Name
	})
	trimmed := ui.NewMemo(func() string { return strings.TrimSpace(cm.Draft.Get()) })
	hasQuotes := ui.NewMemo(func() bool { return cm.Quotes != nil && len(cm.Quotes()) > 0 })
	ready := ui.NewMemo(func() bool {
		if cm.Ready != nil && !cm.Ready() {
			return false
		}
		return !isDisabled() && !isBusy() && (trimmed.Get() != "" || hasQuotes.Get()) && unsupName.Get() == ""
	})
	showStop := ui.NewMemo(func() bool {
		return canStop() && !isBusy()
	})
	showSend := ui.NewMemo(func() bool {
		return !showStop.Get() || trimmed.Get() != "" || hasQuotes.Get()
	})
	matches := ui.NewMemoFunc(func() []command.Command {
		draft := cm.Draft.Get()
		if isDisabled() || isBusy() {
			return nil
		}
		_, hasPrefix := command.Prefix(draft)
		cmds := getCommands()
		if !hasPrefix || len(cmds) == 0 {
			return nil
		}
		return command.Suggest(cmds, command.ScopeSuper, draft)
	}, func(a, b []command.Command) bool {
		return slices.EqualFunc(a, b, func(x, y command.Command) bool {
			return x.Name == y.Name && x.ArgsHint == y.ArgsHint && x.Description == y.Description && x.Unsupported == y.Unsupported
		})
	})

	index := ui.NewSignal(-1)
	dismissed := ui.NewSignal("")
	revealSeq := ui.NewSignal(0)
	var box ui.Element
	var in *ui.TextAreaElement
	details := ui.NewSignal(false)

	ui.Watch(func() slashQuery {
		q, has := command.Prefix(cm.Draft.Get())
		return slashQuery{q: q, has: has, sup: countSupported(matches.Get())}
	}, func(sq, prev slashQuery) {
		if !sq.has || !prev.has || sq.q != prev.q {
			if sq.sup > 0 {
				index.Set(0)
			} else {
				index.Set(-1)
			}
			revealSeq.Update(func(n int) int { return n + 1 })
			return
		}
		clamped := clampSlashIndex(index.Peek(), sq.sup)
		if clamped != index.Peek() {
			index.Set(clamped)
		}
	})

	submit := func(text string) {
		text = strings.TrimSpace(text)
		if (text == "" && !ui.Untrack(hasQuotes.Get)) || isDisabled() || isBusy() || (cm.Ready != nil && !ui.Untrack(cm.Ready)) {
			return
		}
		if _, bad := command.Unsupported(getCommands(), text); bad {
			return
		}
		if cm.Send != nil {
			details.Set(false)
			cm.Send(text)
		}
	}

	pickCommand := func(name string) {
		picked := "/" + name + " "
		oldLen := utf8.RuneCountInString(cm.Draft.Peek())
		newLen := utf8.RuneCountInString(picked)
		if in != nil {
			in.ReplaceText(0, oldLen, picked)
			in.SetTextSelection(newLen, newLen)
		} else {
			cm.Draft.Set(picked)
		}
	}

	outer := ui.Row().Key(cm.Key).Style(
		s.Justify(s.Center), s.Padding(0, Gutter, 16, Gutter), s.NoShrink(true),
	)
	outer.Children(func() {
		box = ui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.MaxWidth(ReadW), s.Radius(20), s.Cursor(s.CursorText),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Shadow: true}),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				base := []s.BoxShadow{{Spread: 1, Color: pal.Text.Alpha(0.1), Inset: true}}
				focused := []s.BoxShadow{{Spread: 1, Color: pal.Text.Alpha(0.18), Inset: true}}
				if !pal.Dark {
					outer := []s.BoxShadow{
						{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.05)},
						{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.03)},
					}
					base = append(base, outer...)
					focused = append(focused, outer...)
				}
				return s.Of(
					s.Background(pal.Composer),
					s.Shadow(base),
					s.FocusWithin(s.Shadow(focused)),
				)
			}),
		)
		box.OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 || !details.Peek() {
				return false
			}
			details.Set(false)
			return true
		})
		size := box.Size()
		bar := cm.toolbar(size, details, unsupName, func() float32 {
			if showStop.Get() && showSend.Get() {
				return actionWidth*2 + toolbarGap
			}
			return actionWidth
		})
		box.Children(func() {
			CodeQuoteStrip(cm.Quotes, cm.OnOpenQuote, cm.OnRemoveQuote)
			ph := cm.placeholder()
			in = ui.TextAreaBase(cm.Draft).Lines(1, 9).Placeholder(ph).
				OnTextKey(func(k ui.TextKey) bool {
					return handleSlashKey(k, index, dismissed, revealSeq, pickCommand, getCommands(), isDisabled() || isBusy(), cm.AllowCmdEnter, submit)
				})
			if cm.ReadOnly != nil {
				in.ReadOnly(cm.ReadOnly)
			}
			in.Key("in").Label(ph).Style(
				s.Padding(14, 16, 6, 16), theme.FontSize(13), s.LineHeight(1.5),
			)
			if cm.Focus {
				in.AutoFocus()
			}
			ui.Row().Style(s.Gap(toolbarGap), s.Align(s.Center), s.Padding(2, toolbarRight, 8, toolbarLeft)).Children(func() {
				if cm.Leading != nil {
					cm.Leading(size)
				} else {
					ui.Show(func() bool { return unsupName.Get() != "" }, func() {
						ui.Text(func() string {
							return locales.CommandUnsupportedHint(unsupName.Get())
						}).Style(
							theme.FontSize(12.5), s.TextColor(theme.Attention),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					}, func() { bar.context(in) })
				}
				ui.Spacer()
				bar.model()
				ui.Show(showStop, func() {
					stopButton(cm.Stopping, cm.Stop)
				})
				ui.Show(showSend, func() {
					sendButton(cm.SendLabel, ready.Get, isBusy, func() { submit(cm.Draft.Peek()) })
				})
			})
		})
		bar.drawer(box)

		showPopup := ui.NewMemo(func() bool {
			return in.Focused() && len(matches.Get()) > 0 && cm.Draft.Get() != dismissed.Get()
		})
		ui.Show(showPopup, func() {
			ui.AttachTo(box, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 8, MatchWidth: true}, func(panel ui.Element) {
				panel.Key("slash-menu").KeepFocus().Label(locales.SlashCommands()).Style(
					s.MaxWidth(ReadW), s.MaxHeight(260), s.Radius(14),
					s.Background(theme.Popover), s.Overflow(s.Clip),
					theme.Floating(),
				)
				ui.ScrollView().Key("list").Style(s.MaxHeight(248), s.Padding(6)).Children(func() {
					ui.Dynamic(func() {
						cmds := matches.Get()
						for i, cmd := range cmds {
							idx, c := i, cmd
							ok := c.Supported()
							attrs := []s.Attr{
								s.MinHeight(34), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Radius(8),
							}
							if ok {
								attrs = append(attrs,
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										pal := theme.For()
										if index.Get() == idx {
											return s.Background(pal.RowSelected)
										}
										return s.Hover(s.Background(pal.RowHover))
									}),
								)
							} else {
								attrs = append(attrs, s.Opacity(0.55))
							}
							row := ui.Row().Key(c.Name).Label("/" + c.Name).Style(attrs...)
							if ok {
								row.OnClick(func() { pickCommand(c.Name) })
								ui.Effect(func() {
									_ = revealSeq.Get()
									if index.Get() == idx {
										row.ScrollIntoView(ui.ScrollIntoViewOptions{})
									}
								})
							}
							row.Children(func() {
								col := theme.Text
								if !ok {
									col = theme.TextMuted
								}
								ui.Text("/"+c.Name).Style(theme.FontSize(13), s.FontWeight(550), s.TextColor(col), s.SingleLine(true), s.NoShrink(true))
								if c.ArgsHint != "" && ok {
									ui.Text(c.ArgsHint).Style(theme.FontSize(12), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(160))
								}
								if c.Description != "" {
									ui.Text(c.Description).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
								} else {
									ui.Spacer()
								}
								if !ok {
									Chip(locales.CommandTerminalOnly(), MarkQuiet)
								}
							})
						}
					})
				})
			})
		})
	})
}

func handleSlashKey(
	k ui.TextKey,
	index *ui.Signal[int],
	dismissed *ui.Signal[string],
	revealSeq *ui.Signal[int],
	pick func(name string),
	cmds []command.Command,
	blocked bool,
	allowCmdEnter bool,
	submit func(string),
) bool {
	enter := k.Key == ui.KeyEnter && (k.Mods == 0 || (allowCmdEnter && k.Mods == ui.Cmd))
	if blocked {
		return enter
	}
	text := k.Text()
	var live []command.Command
	if _, ok := command.Prefix(text); ok && len(cmds) > 0 && text != dismissed.Peek() {
		live = command.Suggest(cmds, command.ScopeSuper, text)
	}
	sup := countSupported(live)

	if len(live) > 0 && k.Mods == 0 && k.Key == ui.KeyEscape {
		dismissed.Set(text)
		return true
	}
	if len(live) > 0 && ((k.Mods == 0 && k.Key == ui.KeyDown) || (k.Mods == ui.Ctrl && k.Key == ui.KeyN)) {
		if sup > 0 {
			index.Set((clampSlashIndex(index.Peek(), sup) + 1) % sup)
			revealSeq.Update(func(n int) int { return n + 1 })
		}
		return true
	}
	if len(live) > 0 && ((k.Mods == 0 && k.Key == ui.KeyUp) || (k.Mods == ui.Ctrl && k.Key == ui.KeyP)) {
		if sup > 0 {
			index.Set((clampSlashIndex(index.Peek(), sup) - 1 + sup) % sup)
			revealSeq.Update(func(n int) int { return n + 1 })
		}
		return true
	}
	if len(live) > 0 && k.Mods == 0 && k.Key == ui.KeyTab {
		if sup > 0 {
			chosen := live[clampSlashIndex(index.Peek(), sup)]
			pick(chosen.Name)
		}
		return true
	}
	if !enter {
		return false
	}
	if _, bad := command.Unsupported(cmds, text); bad {
		return true
	}
	if sup > 0 {
		chosen := live[clampSlashIndex(index.Peek(), sup)]
		if !exactCommandToken(chosen, text) {
			pick(chosen.Name)
			return true
		}
	}
	submit(text)
	return true
}

func exactCommandToken(cmd command.Command, draft string) bool {
	q, ok := command.Prefix(draft)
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

func countSupported(cmds []command.Command) int {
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

func sendButton(label string, ready, busy func() bool, send func()) {
	if label == "" {
		label = locales.Send()
	}
	b := ui.ButtonBase().Key("send").Label(label).Tooltip(locales.SendTip()).
		Disabled(func() bool { return !ready() }).Style(
		s.Width(actionWidth), s.Height(actionWidth), s.Radius(actionWidth/2), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if ready() {
				return s.Of(
					s.Background(pal.Primary), s.TextColor(pal.OnPrimary),
					s.Hover(s.Background(pal.Primary.Mix(pal.Card, 0.15))),
				)
			}
			return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextFaint))
		}),
	).Children(func() {
		ui.Show(busy, func() {
			StatusIcon("running", false, 13)
		}, func() {
			ui.Icon(icon.Send).Style(s.Width(13), s.Height(13))
		})
	})
	b.OnClick(func() {
		if ready() {
			send()
		}
	})
}

func stopButton(stopping func() bool, stop func()) {
	isStopping := func() bool { return stopping != nil && stopping() }
	ui.ButtonBase().Key("stop").Group().Label(locales.Stop()).Tooltip(locales.StopTip()).
		Disabled(isStopping).Style(
		s.Width(actionWidth), s.Height(actionWidth), s.Radius(actionWidth/2), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.BorderWidth(1),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if isStopping() {
				return s.Of(s.Background(pal.DangerBg), s.BorderColor(pal.Danger.Alpha(0.35)))
			}
			return s.Of(
				s.Background(pal.DangerBg), s.BorderColor(pal.Danger.Alpha(0.55)),
				s.Hover(s.Background(pal.Danger), s.BorderColor(pal.Danger)),
			)
		}),
	).Children(func() {
		ui.Show(isStopping, func() {
			StatusIcon("running", false, 12)
		}, func() {
			ui.Box().Style(
				s.Width(9), s.Height(9), s.Radius(2),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.Background(pal.Danger), s.GroupHover(s.Background(pal.OnSolid)))
				}),
			)
		})
	}).OnClick(func() {
		if !isStopping() && stop != nil {
			stop()
		}
	})
}
