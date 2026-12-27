package widget

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func MentionItemsFromWorkspace(entries []protocol.WorkspaceFileEntry) []MentionItem {
	if len(entries) == 0 {
		return nil
	}
	out := make([]MentionItem, len(entries))
	for i, e := range entries {
		out[i] = MentionItem{Path: e.Path, IsDirectory: e.IsDirectory}
	}
	return out
}

type Composer struct {
	Key             string
	Placeholder     string
	PlaceholderFunc func() string
	SendLabel       string
	Draft           *ui.Signal[string]
	Commands        func() []command.Command
	Mentions        *MentionSource
	MentionsEnabled func() bool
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
	Images          *ImageStore
	ImageKey        func() string
	OnRemoveImage   func(id string)
	OnPickImages    func()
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

type mentionDismissKey struct {
	active bool
	start  int
	prefix string
}

func mentionPrefix(draft string, atRune int) string {
	runes := []rune(draft)
	if atRune < 0 || atRune > len(runes) {
		return ""
	}
	return string(runes[:atRune])
}

func (d mentionDismissKey) matches(draft string, m ActiveMention) bool {
	return d.active && d.start == m.Start && d.prefix == mentionPrefix(draft, m.Start)
}

type mentionState struct {
	active ActiveMention
	ok     bool
}

type mentionFetchResult struct {
	ok      bool
	query   string
	items   []MentionItem
	loading bool
	errText string
}

func (cm Composer) View() {
	ctx := ui.Current()
	alive := true
	ui.OnCleanup(func() { alive = false })

	isDisabled := func() bool { return cm.Disabled != nil && cm.Disabled() }
	isBusy := func() bool { return cm.Busy != nil && cm.Busy() }
	isReadOnly := func() bool { return cm.ReadOnly != nil && cm.ReadOnly() }
	mentionsOn := func() bool {
		return cm.Mentions != nil && cm.Mentions.Items != nil && (cm.MentionsEnabled == nil || cm.MentionsEnabled())
	}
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
	imageKey := func() string {
		if cm.ImageKey != nil {
			return cm.ImageKey()
		}
		return cm.Key
	}
	pendingImages := func() []PendingImage {
		if cm.Images == nil {
			return nil
		}
		_ = cm.Images.Rev()
		return cm.Images.List(imageKey())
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
	hasImages := ui.NewMemo(func() bool { return len(pendingImages()) > 0 })
	ready := ui.NewMemo(func() bool {
		if cm.Ready != nil && !cm.Ready() {
			return false
		}
		return !isDisabled() && !isBusy() && (trimmed.Get() != "" || hasQuotes.Get() || hasImages.Get()) && unsupName.Get() == ""
	})
	showStop := ui.NewMemo(func() bool {
		return canStop() && !isBusy()
	})
	showSend := ui.NewMemo(func() bool {
		return !showStop.Get() || trimmed.Get() != "" || hasQuotes.Get() || hasImages.Get()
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
	caretTick := ui.NewSignal(uint64(0))
	mentionIndex := ui.NewSignal(-1)
	mentionDismissed := ui.NewSignal(mentionDismissKey{})
	mentionRevealSeq := ui.NewSignal(0)
	imgErr := ui.NewSignal("")
	dataDragOver := ui.NewSignal(false)
	fileDragOver := ui.NewSignal(false)
	isDragOver := ui.NewMemo(func() bool { return dataDragOver.Get() || fileDragOver.Get() })

	var box ui.Element
	var in *ui.TextAreaElement
	var mentionData *ui.Memo[mentionFetchResult]
	details := ui.NewSignal(false)

	bumpCaret := func() {
		ctx.Post(func() {
			if alive {
				caretTick.Update(func(n uint64) uint64 { return n + 1 })
			}
		})
	}

	ui.Watch(cm.Draft.Get, func(next, prev string) {
		if next != prev && imgErr.Peek() != "" {
			imgErr.Set("")
		}
	})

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
		if (text == "" && !ui.Untrack(hasQuotes.Get) && !ui.Untrack(hasImages.Get)) || isDisabled() || isBusy() || (cm.Ready != nil && !ui.Untrack(cm.Ready)) {
			return
		}
		if _, bad := command.Unsupported(getCommands(), text); bad {
			return
		}
		if cm.Send != nil {
			details.Set(false)
			imgErr.Set("")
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

	pickMention := func(m ActiveMention, item MentionItem) {
		if cm.Mentions == nil {
			return
		}
		repl, keepOpen := cm.Mentions.FormatItem(item)
		caretPos := m.Start + utf8.RuneCountInString(repl)
		if keepOpen && strings.HasSuffix(repl, `"`) && caretPos > m.Start+2 {
			caretPos--
		}
		mentionDismissed.Set(mentionDismissKey{})
		if in != nil {
			in.ReplaceText(m.Start, m.End, repl)
			in.SetTextSelection(caretPos, caretPos)
		} else {
			runes := []rune(cm.Draft.Peek())
			s0 := max(0, min(m.Start, len(runes)))
			e0 := max(s0, min(m.End, len(runes)))
			cm.Draft.Set(string(runes[:s0]) + repl + string(runes[e0:]))
		}
		if keepOpen {
			mentionIndex.Set(0)
			mentionRevealSeq.Update(func(n int) int { return n + 1 })
		} else {
			mentionIndex.Set(-1)
		}
		bumpCaret()
	}

	removeImage := func(id string) {
		imgErr.Set("")
		if cm.OnRemoveImage != nil {
			cm.OnRemoveImage(id)
			return
		}
		cm.Images.Remove(ui.Untrack(imageKey), id)
	}

	pickImages := func() {
		if cm.Images == nil || isDisabled() || isBusy() || isReadOnly() {
			return
		}
		if cm.OnPickImages != nil {
			cm.OnPickImages()
			return
		}
		key := ui.Untrack(imageKey)
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title:    locales.AttachImage(),
				Multiple: true,
				Filters: []mygo.FileFilter{{
					Name:       locales.AttachImageFilter(),
					Extensions: []string{"png", "jpg", "jpeg", "gif", "webp"},
					MIMETypes:  []string{"image/png", "image/jpeg", "image/gif", "image/webp"},
				}},
			})
			if err != nil {
				ctx.Post(func() {
					if alive {
						imgErr.Set(err.Error())
					}
				})
				return
			}
			if len(paths) == 0 {
				return
			}
			ctx.Post(func() {
				if !alive {
					return
				}
				if _, addErr := AddImageFiles(cm.Images, key, paths); addErr != nil {
					imgErr.Set(addErr.Error())
				} else {
					imgErr.Set("")
				}
			})
		}()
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
				if isDragOver.Get() {
					drag := []s.BoxShadow{{Spread: 1.5, Color: pal.Accent, Inset: true}}
					base = drag
					focused = drag
				}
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
		if cm.Images != nil {
			box.OnDataDragOver(func(offer transfer.Offer, over bool) {
				if !over || isDisabled() || isBusy() || isReadOnly() {
					dataDragOver.Set(false)
					return
				}
				dataDragOver.Set(offerHasImage(offer))
			})
			box.OnDataDrop(transfer.DropOptions{Formats: ImageDropFormats()}, func(drop transfer.Drop) {
				dataDragOver.Set(false)
				if isDisabled() || isBusy() || isReadOnly() {
					return
				}
				handled, err := HandleImageDrop(cm.Images, ui.Untrack(imageKey), drop)
				if handled {
					if err != nil {
						imgErr.Set(err.Error())
					} else {
						imgErr.Set("")
					}
				}
			})
			box.OnFileDragOver(func(over bool) {
				if !over || isDisabled() || isBusy() || isReadOnly() {
					fileDragOver.Set(false)
					return
				}
				fileDragOver.Set(true)
			})
			box.OnFileDrop(func(files []string) {
				fileDragOver.Set(false)
				if isDisabled() || isBusy() || isReadOnly() {
					return
				}
				added, err := AddImageFiles(cm.Images, ui.Untrack(imageKey), files)
				if err != nil {
					imgErr.Set(err.Error())
				} else if added > 0 {
					imgErr.Set("")
				}
			})
		}
		size := box.Size()
		bar := cm.toolbar(size, details, unsupName, func() float32 {
			var w float32
			count := 0
			add := func(bw float32) {
				if count > 0 {
					w += toolbarGap
				}
				w += bw
				count++
			}
			if cm.Images != nil {
				add(actionWidth)
			}
			if showStop.Get() {
				add(actionWidth)
			}
			if showSend.Get() {
				add(actionWidth)
			}
			return w
		})
		box.Children(func() {
			CodeQuoteStrip(cm.Quotes, cm.OnOpenQuote, cm.OnRemoveQuote)
			if cm.Images != nil {
				ImageStrip(pendingImages, removeImage)
				ui.Show(func() bool { return imgErr.Get() != "" }, func() {
					ui.Row().Key("image-error").Style(
						s.Padding(6, 14, 0, 14), s.Gap(6), s.Align(s.Center),
					).Children(func() {
						ui.Text(imgErr.Get).Style(
							theme.FontSize(12), s.TextColor(theme.Danger),
							s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
						)
						ui.ButtonBase().Key("image-error-dismiss").Label(locales.Dismiss()).Tooltip(locales.Dismiss()).Style(
							s.Width(18), s.Height(18), s.Radius(4),
							s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
							s.Background(s.Transparent), s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								pal := theme.For()
								return s.Of(
									s.TextColor(pal.TextFaint),
									s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
								)
							}),
						).OnClick(func() { imgErr.Set("") }).Children(func() {
							ui.Icon(icon.Close).Style(s.Width(9), s.Height(9))
						})
					})
				})
			}
			ph := cm.placeholder()
			in = ui.TextAreaBase(cm.Draft).Lines(1, 9).Placeholder(ph).
				OnTextKey(func(k ui.TextKey) bool {
					if ui.Untrack(mentionsOn) && !isDisabled() && !isBusy() && !isReadOnly() && in != nil && !in.Composing() {
						text := k.Text()
						if _, hasSlash := command.Prefix(text); !hasSlash || len(getCommands()) == 0 {
							selStart, selEnd := in.TextSelection()
							if selStart == selEnd {
								if m, ok := ParseActiveMention(text, selEnd); ok {
									if !mentionDismissed.Peek().matches(text, m) {
										var live []MentionItem
										if mentionData != nil {
											cur := ui.Untrack(mentionData.Get)
											if cur.ok && cur.query == m.Query {
												live = cur.items
											} else {
												raw := ui.Untrack(func() []MentionItem {
													items, _, _ := cm.Mentions.Items(m.Query)
													return items
												})
												live = SuggestMentions(raw, m.Query, defaultMentionLimit)
											}
										}
										if handleMentionKey(k, live, mentionIndex, mentionRevealSeq, func() {
											mentionDismissed.Set(mentionDismissKey{active: true, start: m.Start, prefix: mentionPrefix(text, m.Start)})
										}, func(item MentionItem) {
											pickMention(m, item)
										}) {
											return true
										}
									}
								}
							}
						}
					}
					if handleSlashKey(k, index, dismissed, revealSeq, pickCommand, getCommands(), isDisabled() || isBusy(), cm.AllowCmdEnter, submit) {
						return true
					}
					if cm.Mentions != nil && isCaretNavKey(k) {
						bumpCaret()
					}
					return false
				})
			if cm.Mentions != nil {
				in.TextRanges(func() []ui.TextRange {
					return MentionRanges(cm.Draft.Get())
				})
				in.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress || ev.Kind == ui.PointerRelease {
						bumpCaret()
					}
				})
			}
			if cm.Images != nil {
				in.OnPaste(func(pasted string) bool {
					if isDisabled() || isBusy() || isReadOnly() {
						return false
					}
					handled, err := HandleImagePaste(cm.Images, ui.Untrack(imageKey), pasted, ctx.Clipboard())
					if handled {
						if err != nil {
							imgErr.Set(err.Error())
						} else {
							imgErr.Set("")
						}
					}
					return handled
				})
			}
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
				if cm.Images != nil {
					attachImageButton(func() bool { return isDisabled() || isBusy() || isReadOnly() }, pickImages)
				}
				ui.Show(showStop, func() {
					stopButton(cm.Stopping, cm.Stop)
				})
				ui.Show(showSend, func() {
					sendButton(cm.SendLabel, ready.Get, isBusy, func() { submit(cm.Draft.Peek()) })
				})
			})
		})
		bar.drawer(box)

		if cm.Mentions != nil && cm.Mentions.Items != nil {
			rawMention := ui.NewMemo(func() mentionState {
				_ = caretTick.Get()
				if !mentionsOn() || isDisabled() || isBusy() || isReadOnly() {
					return mentionState{}
				}
				draft := cm.Draft.Get()
				if in == nil || !in.Focused() || in.Composing() {
					return mentionState{}
				}
				if _, hasSlash := command.Prefix(draft); hasSlash && len(getCommands()) > 0 {
					return mentionState{}
				}
				start, end := in.TextSelection()
				if start != end {
					return mentionState{}
				}
				m, ok := ParseActiveMention(draft, end)
				if !ok {
					return mentionState{}
				}
				return mentionState{active: m, ok: true}
			})
			ui.Watch(rawMention.Get, func(st, _ mentionState) {
				d := mentionDismissed.Peek()
				if !d.active {
					return
				}
				if !st.ok || !d.matches(cm.Draft.Peek(), st.active) {
					mentionDismissed.Set(mentionDismissKey{})
				}
			})
			activeMention := ui.NewMemo(func() mentionState {
				st := rawMention.Get()
				if !st.ok {
					return mentionState{}
				}
				if mentionDismissed.Get().matches(cm.Draft.Get(), st.active) {
					return mentionState{}
				}
				return st
			})
			mentionData = ui.NewMemoFunc(func() mentionFetchResult {
				st := activeMention.Get()
				if !st.ok {
					return mentionFetchResult{}
				}
				raw, loading, errText := cm.Mentions.Items(st.active.Query)
				suggested := SuggestMentions(raw, st.active.Query, defaultMentionLimit)
				return mentionFetchResult{
					ok:      true,
					query:   st.active.Query,
					items:   suggested,
					loading: loading,
					errText: errText,
				}
			}, func(a, b mentionFetchResult) bool {
				return a.ok == b.ok && a.query == b.query && a.loading == b.loading && a.errText == b.errText && slices.Equal(a.items, b.items)
			})
			type mentionNav struct {
				ok    bool
				query string
				count int
			}
			ui.Watch(func() mentionNav {
				r := mentionData.Get()
				return mentionNav{ok: r.ok, query: r.query, count: len(r.items)}
			}, func(cur, prev mentionNav) {
				if !cur.ok || !prev.ok || cur.query != prev.query {
					if cur.count > 0 {
						mentionIndex.Set(0)
					} else {
						mentionIndex.Set(-1)
					}
					mentionRevealSeq.Update(func(n int) int { return n + 1 })
					return
				}
				clamped := clampMentionIndex(mentionIndex.Peek(), cur.count)
				if clamped != mentionIndex.Peek() {
					mentionIndex.Set(clamped)
				}
			})
			ui.Show(func() bool { return activeMention.Get().ok }, func() {
				mentionMenu(box, mentionMenuSpec{
					Items:     func() []MentionItem { return mentionData.Get().items },
					Loading:   func() bool { return mentionData.Get().loading },
					Error:     func() string { return mentionData.Get().errText },
					Index:     mentionIndex,
					RevealSeq: mentionRevealSeq,
					OnPick: func(item MentionItem) {
						st := activeMention.Peek()
						if st.ok {
							pickMention(st.active, item)
						}
					},
				})
			})
		}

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

func isCaretNavKey(k ui.TextKey) bool {
	switch k.Key {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
		return true
	}
	if k.Mods&ui.Ctrl != 0 {
		switch k.Key {
		case ui.KeyA, ui.KeyE, ui.KeyB, ui.KeyF, ui.KeyN, ui.KeyP:
			return true
		}
	}
	if k.Mods&ui.Cmd != 0 && k.Key == ui.KeyA {
		return true
	}
	return false
}

func offerHasImage(offer transfer.Offer) bool {
	if len(offer.Files) > 0 {
		return slices.ContainsFunc(offer.Files, IsImageFilePath)
	}
	for _, f := range offer.Formats {
		if f == transfer.FileList || slices.Contains(imageClipboardFormats, f) {
			return true
		}
	}
	return false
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
