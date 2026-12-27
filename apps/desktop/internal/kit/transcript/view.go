package transcript

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	stepsW                = 640
	stepsH                = 240
	fadeH                 = 24
	eventW                = 600
	transcriptThumbSide   = 360
	transcriptPreviewSide = 1600
	maxThumbCacheEntries  = 64
)

var fadeEnds = ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
	{Color: s.Transparent, At: 0}, {Color: s.RGB(0, 0, 0), At: 0.025},
	{Color: s.RGB(0, 0, 0), At: 0.95}, {Color: s.Transparent, At: 1},
}}

type fold struct {
	open *ui.Signal[bool]
	set  bool
}

type Viewer struct {
	Task       func(id string) (protocol.Task, bool)
	Run        func(id string) (protocol.Workflow, bool)
	Open       func(loc string)
	RevealFile func(path string)
	ReadOnly   bool

	folds  map[string]*fold
	thumbs *imageThumbCache
}

func (v *Viewer) Reset() {
	v.folds = nil
	v.thumbs = nil
}

func (v *Viewer) thumbCache() *imageThumbCache {
	if v.thumbs == nil {
		v.thumbs = newImageThumbCache(maxThumbCacheEntries)
	}
	return v.thumbs
}

func (v *Viewer) open(loc string) {
	if v.Open != nil {
		v.Open(loc)
	}
}

func (v *Viewer) foldFor(key string, auto bool) *fold {
	f := v.folds[key]
	if f == nil {
		if v.folds == nil {
			v.folds = map[string]*fold{}
		}
		f = &fold{open: ui.NewSignal(auto)}
		v.folds[key] = f
	}
	return f
}

func (v *Viewer) View(blocks func() []Block, empty func()) {
	all := ui.NewMemoFunc(blocks, blocksEqual)
	byKey := ui.NewMemoFunc(func() map[string]Block {
		bs := all.Get()
		m := make(map[string]Block, len(bs))
		for _, b := range bs {
			m[b.key] = b
		}
		return m
	}, nil)
	keys := ui.NewMemoFunc(func() []string {
		bs := all.Get()
		out := make([]string, len(bs))
		for i, b := range bs {
			out[i] = b.key
		}
		return out
	}, slices.Equal)

	previewOpen := ui.NewSignal(false)
	previewImg := ui.NewSignalFunc(acp.ContentBlockImage{}, imageBlockEqual)
	onPreview := func(img acp.ContentBlockImage) {
		previewImg.Set(img)
		previewOpen.Set(true)
	}

	ui.Column().Key("transcript").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return len(keys.Get()) == 0 && empty != nil }, func() {
			empty()
		}, func() {
			list := ui.List(keys, func(k string) string { return k }, func(k string, _ ui.ListRow) {
				blk := ui.NewMemoFunc(func() Block { return byKey.Get()[k] }, blockEqual)
				ui.Row().Style(s.Justify(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(widget.ReadW)).Children(func() {
						v.blockView(k, blk, onPreview)
					})
				})
			}).FollowEnd().FollowAnimation(ui.Smooth).Style(
				s.Grow(1), s.Padding(12, widget.Gutter, 28, widget.Gutter), s.Gap(18),
			)
			list.Mask(ui.Mask{Image: fadeEnds})

			ui.Show(func() bool { return len(keys.Get()) > 0 && !list.AtEnd() }, func() {
				ui.Row().Key("to-end").Style(
					s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(10), s.Justify(s.Center),
				).Children(func() {
					ui.ButtonBase().Key("end").Label(locales.ScrollToEnd()).Style(
						s.Width(32), s.Height(32), s.Radius(16), s.Align(s.Center), s.Justify(s.Center),
						s.Background(theme.Popover),
						theme.Floating(),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.TextColor(pal.Text)))
						}),
					).Children(func() {
						ui.Icon(icon.ArrowDown).Style(s.Width(14), s.Height(14))
					}).OnClick(func() { list.ScrollToEnd() })
				})
			})
		})
		imagePreviewDialog(previewOpen, previewImg)
	})
}

func (v *Viewer) blockView(key string, blk *ui.Memo[Block], onPreview func(acp.ContentBlockImage)) {
	switch blk.Peek().kind {
	case blockUser:
		v.userBlockView(blk, onPreview)
	case blockReply:
		ui.Column().Selectable().Children(func() {
			ui.DynamicOn(theme.BaseFontSize, func(size int) {
				opts := markdown.Options{Theme: &markdown.Theme{FontSize: float32(size)}, LinkMenu: v.localFileMenu}
				body := func() string { return blk.Get().text }
				if blk.Peek().live {
					markdown.Stream(body, func() bool { return !blk.Get().live }, &opts)
					return
				}
				markdown.View(body, &opts)
			})
		})
	case blockSteps:
		v.stepsView(key, blk)
	case blockNote:
		noteView(blk)
	case blockEvent:
		v.eventView(blk)
	case blockWorking:
		workingView()
	}
}

func noteView(blk *ui.Memo[Block]) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Show(func() bool { return blk.Get().warn }, func() {
			widget.StatusIcon("failed", true, 14)
		})
		ui.Text(func() string { return blk.Get().text }).Selectable().Style(
			theme.FontSize(12.5), s.MinWidth(0),
			s.TextColor(func() s.Color {
				pal := theme.For()
				if blk.Get().warn {
					return pal.Danger
				}
				return pal.TextMuted
			}),
		)
	})
}

type eventInfo struct {
	svg      *ui.SVG
	code     string
	name     string
	title    string
	state    string
	detail   string
	action   string
	target   string
	question bool
}

func (v *Viewer) eventView(blk *ui.Memo[Block]) {
	info := ui.NewMemo(func() eventInfo {
		ev := blk.Get().ev
		out := eventInfo{
			svg:    icon.Bot,
			code:   ev.code,
			name:   ev.name,
			state:  ev.state,
			detail: ev.detail,
			action: locales.OpenTask(),
			target: route.Task(ev.id),
		}
		switch ev.kind {
		case protocol.ChildTask:
			if v.Task != nil {
				if j, ok := v.Task(ev.id); ok {
					if j.Runtime != "" {
						out.svg = icon.Runtime(j.Runtime)
					}
					if label := j.TargetLabel(); label != "" {
						out.name = label
					}
					if j.Number > 0 {
						out.code = j.Code()
					}
					if j.Title != "" && j.Title != out.name {
						out.title = j.Title
					}
					if ev.subagent && j.State != "" {
						out.state = string(j.State)
					}
					if out.detail == "" && ev.subagent {
						out.detail = cmp.Or(j.Error, j.Result)
					}
				}
			}
			if out.title == "" && ev.name != "" && ev.name != out.name && ev.name != out.code {
				out.title = ev.name
			}
			if out.detail == out.title {
				out.detail = ""
			}
		case protocol.ChildWorkflow:
			out.svg, out.action, out.target = icon.Workflow, locales.OpenWorkflow(), route.Workflow(ev.id)
			var w protocol.Workflow
			var known bool
			if v.Run != nil {
				w, known = v.Run(ev.id)
			}
			switch {
			case ev.state == "pending":
				out.detail = ""
				if !v.ReadOnly && (!known || w.State == protocol.WorkflowPending) {
					out.action = locales.WorkflowReview()
				}
			case ev.question != "":
				out.svg, out.detail, out.question = icon.Question, ev.question, true
				if !v.ReadOnly && (!known || w.State == protocol.WorkflowWaiting) {
					out.action = locales.WorkflowAnswer()
				} else {
					out.state = ""
				}
			case ev.detail != "":
				out.detail = ev.detail
			case ev.state == "failed" && w.Error != "":
				out.detail = w.Error
			}
		}
		return out
	})

	card := ui.ButtonBase().Key("event").Group().Label(func() string {
		in := info.Get()
		parts := []string{}
		if in.code != "" {
			parts = append(parts, in.code)
		}
		if in.name != "" {
			parts = append(parts, in.name)
		}
		if in.title != "" {
			parts = append(parts, in.title)
		}
		if st := text.StateWord(in.state); st != "" {
			parts = append(parts, st)
		}
		if in.action != "" {
			parts = append(parts, in.action)
		}
		return strings.Join(parts, " ")
	}).Style(
		s.AlignSelf(s.Stretch), s.MaxWidth(eventW),
		s.Padding(10, 14, 10, 12), s.Radius(12), s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			in := info.Get()
			if widget.PanelShows(in.target) {
				return s.Of(s.Background(pal.RowSelected), s.BorderColor(pal.Accent.Alpha(0.45)))
			}
			bg := pal.Panel
			if !pal.Dark {
				bg = pal.Card
			}
			border := pal.Divider
			if in.state == "running" || in.state == "queued" {
				border = pal.Accent.Alpha(0.45)
			} else if in.state == "failed" {
				border = pal.Danger.Alpha(0.45)
			}
			return s.Of(s.Background(bg), s.BorderColor(border), s.Hover(s.Background(pal.RowHover)))
		}),
	)
	card.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				widget.AvatarDynamic(
					func() *ui.SVG { return info.Get().svg },
					func() widget.Mark { return runMark(info.Get().state) },
				)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
						ui.Show(func() bool { return info.Get().code != "" }, func() {
							ui.Text(func() string { return info.Get().code }).Style(
								s.Font("monospace"), theme.FontSize(11), s.FontWeight(600),
								s.SingleLine(true), s.NoShrink(true), s.Padding(1, 5), s.Radius(5),
								s.Dynamic(func() s.Attr {
									pal := theme.For()
									st := info.Get().state
									if st == "running" || st == "queued" {
										return s.Of(s.Background(pal.Accent.Alpha(0.16)), s.TextColor(pal.Accent))
									}
									return s.Of(s.Background(pal.Chip), s.TextColor(pal.TextMuted))
								}),
							)
						})
						ui.Text(func() string { return info.Get().name }).Style(
							theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
						ui.Show(func() bool { return info.Get().state != "" }, func() {
							widget.ChipDynamic(
								func() string { return text.StateWord(info.Get().state) },
								func() widget.Mark { return runMark(info.Get().state) },
							)
						})
					})
					ui.Show(func() bool { return info.Get().title != "" }, func() {
						ui.Text(func() string { return info.Get().title }).Style(
							theme.FontSize(12.5), s.LineHeight(1.35), s.TextColor(theme.TextMuted),
							s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						)
					})
				})
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true), s.Margin(0, 0, 0, 12)).Children(func() {
					ui.Text(func() string { return info.Get().action }).Style(
						theme.FontSize(12), s.FontWeight(500), s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							return s.Of(s.TextColor(pal.TextMuted), s.GroupHover(s.TextColor(pal.Text)))
						}),
					)
					ui.Icon(icon.Chevron).Style(s.Width(8), s.Height(8), s.TextColor(theme.TextFaint))
				})
			})
			ui.Show(func() bool { return info.Get().detail != "" }, func() {
				ui.Box().Style(
					s.Padding(7, 10), s.Radius(8), s.BorderWidth(0, 0, 0, 2), s.MinWidth(0),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						bg := pal.Panel
						if pal.Dark {
							bg = pal.Chrome.Alpha(0.7)
						}
						bar := pal.Divider
						switch info.Get().state {
						case "running", "queued":
							bar = pal.Accent.Alpha(0.6)
						case "done":
							bar = pal.Success.Alpha(0.55)
						case "failed":
							bar = pal.Danger.Alpha(0.65)
						case "waiting":
							bar = pal.Attention.Alpha(0.65)
						}
						return s.Of(s.Background(bg), s.BorderColor(bar))
					}),
				).Children(func() {
					ui.Text(func() string { return info.Get().detail }).Style(
						theme.FontSize(12.5), s.LineHeight(1.45), s.TextColor(theme.Text),
						s.Ellipsis("…"), s.MinWidth(0),
						s.MaxLines(func() int {
							if info.Get().question {
								return 3
							}
							return 6
						}),
					)
				})
			})
		})
	})
	card.OnClick(func() { v.open(info.Peek().target) })
}

func runMark(state string) widget.Mark {
	switch state {
	case "done":
		return widget.MarkGood
	case "failed":
		return widget.MarkBad
	case "waiting":
		return widget.MarkWarn
	case "running", "queued":
		return widget.MarkAccent
	}
	return widget.MarkQuiet
}

func (v *Viewer) stepsView(key string, blk *ui.Memo[Block]) {
	f := v.foldFor(key, blk.Peek().live)
	ui.Watch(func() bool { return blk.Get().live }, func(live, _ bool) {
		if !f.set {
			f.open.Set(live)
		}
	})

	p := ui.CollapsibleBase(f.open)
	tr := p.Trigger.Key(key).Group().Label(func() string { return stepsTitle(blk.Get()) }).Style(
		s.Gap(8), s.Align(s.Center), s.Padding(2, 0), s.AlignSelf(s.Start), s.Cursor(s.CursorPointer),
	)
	tr.OnChange(func() { f.set = true })
	tr.Children(func() {
		stepIcons(blk)
		ui.Text(func() string { return stepsTitle(blk.Get()) }).Style(
			theme.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.TextColor(pal.TextMuted), s.GroupHover(s.TextColor(pal.Text)))
			}),
		)
		ui.Icon(icon.Chevron).Style(
			s.Width(8), s.Height(8), s.TextColor(theme.TextFaint), s.NoShrink(true),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
			s.Dynamic(func() s.Attr {
				if f.open.Get() {
					return s.Rotate(90)
				}
				return s.Rotate(0)
			}),
		)
	})
	p.Panel(func(panel ui.Element) {
		stepByID := ui.NewMemoFunc(func() map[string]step {
			ss := blk.Get().steps
			m := make(map[string]step, len(ss))
			for _, st := range ss {
				m[st.id] = st
			}
			return m
		}, nil)
		stepIDs := ui.NewMemoFunc(func() []string {
			ss := blk.Get().steps
			out := make([]string, len(ss))
			for i, st := range ss {
				out[i] = st.id
			}
			return out
		}, slices.Equal)
		ui.Column().Style(
			s.Margin(8, 0, 2, 5), s.MaxWidth(stepsW),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(theme.Divider),
		).Children(func() {
			l := ui.List(stepIDs, func(id string) string { return id }, func(id string, _ ui.ListRow) {
				st := ui.NewMemoFunc(func() step { return stepByID.Get()[id] }, stepEqual)
				ui.Column().Style(s.Padding(5, 12, 5, 14)).Children(func() { v.stepView(id, st) })
			}).Style(s.MaxHeight(stepsH), s.NoShrink(true))
			if blk.Peek().live {
				l.FollowEnd().FollowAnimation(ui.Smooth)
			}
		})
	})
}

type iconBar struct {
	live  bool
	icons []*ui.SVG
}

func stepIcons(blk *ui.Memo[Block]) {
	bar := ui.NewMemoFunc(func() iconBar {
		b := blk.Get()
		var icons []*ui.SVG
		for _, st := range b.steps {
			ic := stepIcon(st)
			if len(icons) == 0 || icons[len(icons)-1] != ic {
				icons = append(icons, ic)
			}
		}
		if len(icons) > 4 {
			icons = icons[len(icons)-4:]
		}
		return iconBar{live: b.live, icons: icons}
	}, func(a, b iconBar) bool {
		return a.live == b.live && slices.Equal(a.icons, b.icons)
	})

	ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(func() {
		ui.Dynamic(func() {
			ib := bar.Get()
			coin := func(i int) ui.Element {
				attrs := []s.Attr{
					s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Background(theme.Card), s.BorderWidth(1), s.BorderColor(theme.Divider), s.TextColor(theme.TextMuted),
				}
				if i > 0 {
					attrs = append(attrs, s.Margin(0, 0, 0, -10))
				}
				return ui.Box().Style(attrs...)
			}
			if ib.live {
				coin(0).Children(func() { widget.StatusIcon("running", false, 12) })
			}
			for i, svg := range ib.icons {
				n := i
				if ib.live {
					n++
				}
				ic := svg
				coin(n).Children(func() { ui.Icon(ic).Style(s.Width(12), s.Height(12)) })
			}
		})
	})
}

func stepIcon(st step) *ui.SVG {
	if st.kind == stepThought {
		return icon.Thought
	}
	switch st.meta.Class {
	case protocol.ToolSubagent:
		return icon.Sparkles
	case protocol.ToolScript:
		return icon.Bot
	}
	switch st.call.Kind.Or(acp.ToolKindOther) {
	case acp.ToolKindExecute:
		return icon.Bot
	case acp.ToolKindRead:
		return icon.Doc
	case acp.ToolKindSearch:
		return icon.Search
	case acp.ToolKindEdit, acp.ToolKindDelete, acp.ToolKindMove:
		return icon.Pencil
	case acp.ToolKindFetch:
		return icon.Globe
	}
	return icon.Tool
}

func workingView() {
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(2, 0)).Children(func() {
		widget.StatusIcon("running", false, 12)
		ui.Text(locales.ChatWorking()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true))
	})
}

func (v *Viewer) stepView(id string, st *ui.Memo[step]) {
	if st.Peek().kind == stepThought {
		ui.Column().Style(s.Gap(3)).Children(func() {
			ui.Text(func() string {
				cur := st.Get()
				if cur.running() {
					return locales.ThinkingNow()
				}
				return thoughtFor(cur.took)
			}).Style(theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text))
			ui.Show(func() bool { return st.Get().text != "" }, func() {
				ui.Text(func() string { return st.Get().text }).Selectable().Style(
					theme.FontSize(13), s.LineHeight(1.5), s.TextColor(theme.TextMuted),
				)
			})
		})
		return
	}

	hasMore := ui.NewMemo(func() bool {
		call := st.Get().call
		return toolOutput(call) != "" || len(fileChanges(call)) > 0
	})

	head := func(open *ui.Signal[bool]) {
		ui.Text(func() string { return toolVerb(st.Get()) }).Style(
			theme.FontSize(13), s.FontWeight(500), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true),
		)
		ui.Text(func() string { return toolArg(st.Get()) }).Style(
			theme.FontSize(13), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
		)
		ui.Show(func() bool { return st.Get().running() }, func() {
			widget.StatusIcon("running", false, 11)
		}, func() {
			ui.Show(func() bool { return failed(st.Get()) }, func() {
				ui.Text(func() string { return failure(st.Get()) }).Style(
					theme.FontSize(11.5), s.TextColor(theme.Danger), s.SingleLine(true), s.NoShrink(true),
				)
			})
		})
		ui.Show(func() bool {
			cur := st.Get()
			return cur.took >= time.Second && !cur.running()
		}, func() {
			ui.Text(func() string { return seconds(st.Get().took) }).Style(
				theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			)
		})
		if open != nil {
			ui.Icon(icon.Chevron).Style(
				s.Width(8), s.Height(8), s.TextColor(theme.TextFaint), s.NoShrink(true),
				ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
				s.Dynamic(func() s.Attr {
					if open.Get() {
						return s.Rotate(90)
					}
					return s.Rotate(0)
				}),
			)
		}
	}

	ui.Show(hasMore, func() {
		f := v.foldFor("step-"+id, false)
		p := ui.CollapsibleBase(f.open)
		tr := p.Trigger.Key("step-"+id).Label(func() string {
			cur := st.Get()
			return toolVerb(cur) + " " + toolArg(cur)
		}).Style(s.Gap(6), s.Align(s.Center), s.MinHeight(20), s.Cursor(s.CursorPointer))
		tr.OnChange(func() { f.set = true })
		tr.Children(func() { head(f.open) })
		p.Panel(func(panel ui.Element) {
			ui.Column().Style(
				s.Gap(4), s.Margin(6, 0, 0, 0), s.Padding(8, 10), s.Radius(8), s.Background(theme.Chip),
			).Children(func() {
				ui.Dynamic(func() {
					call := st.Get().call
					for _, c := range fileChanges(call) {
						ui.Text(changeLine(c)).Selectable().Style(
							s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextMuted),
						)
					}
					if out := toolOutput(call); out != "" {
						ui.Text(out).Selectable().Style(
							s.Font("monospace"), theme.FontSize(11.5), s.LineHeight(1.4), s.TextColor(theme.Text), s.MaxLines(24),
						)
					}
				})
			})
		})
	}, func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinHeight(20)).Children(func() { head(nil) })
	})
}

func blocksEqual(a, b []Block) bool {
	return slices.EqualFunc(a, b, blockEqual)
}

func blockEqual(a, b Block) bool {
	if a.kind != b.kind || a.key != b.key || a.text != b.text || a.live != b.live || a.warn != b.warn || a.ev != b.ev {
		return false
	}
	if !slices.EqualFunc(a.images, b.images, imageBlockEqual) {
		return false
	}
	return slices.EqualFunc(a.steps, b.steps, stepEqual)
}

func imageBlockEqual(a, b acp.ContentBlockImage) bool {
	if a.MIMEType != b.MIMEType || a.Data != b.Data {
		return false
	}
	if (a.URI == nil) != (b.URI == nil) {
		return false
	}
	return a.URI == nil || *a.URI == *b.URI
}

type cachedThumb struct {
	thumb     *ui.Bitmap
	sizeBytes int
}

type imageThumbCache struct {
	mu      sync.Mutex
	maxSize int
	entries map[[32]byte]cachedThumb
	order   [][32]byte
}

func newImageThumbCache(maxSize int) *imageThumbCache {
	if maxSize <= 0 {
		maxSize = maxThumbCacheEntries
	}
	return &imageThumbCache{
		maxSize: maxSize,
		entries: make(map[[32]byte]cachedThumb, maxSize),
	}
}

func imageCacheKey(img acp.ContentBlockImage) [32]byte {
	h := sha256.New()
	h.Write([]byte(img.MIMEType))
	h.Write([]byte{0})
	h.Write([]byte(img.Data))
	var out [32]byte
	h.Sum(out[:0])
	return out
}

func (c *imageThumbCache) get(img acp.ContentBlockImage) cachedThumb {
	key := imageCacheKey(img)
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok {
		c.touchLocked(key)
		c.mu.Unlock()
		return entry
	}
	c.mu.Unlock()

	var decoded cachedThumb
	if raw, err := base64.StdEncoding.DecodeString(img.Data); err == nil && len(raw) > 0 {
		decoded.sizeBytes = len(raw)
		if bmp, derr := ui.DecodeBitmapScaled(raw, transcriptThumbSide); derr == nil {
			decoded.thumb = bmp
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.entries[key]; ok {
		c.touchLocked(key)
		return existing
	}
	if len(c.order) >= c.maxSize {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
	c.entries[key] = decoded
	c.order = append(c.order, key)
	return decoded
}

func (c *imageThumbCache) touchLocked(key [32]byte) {
	if n := len(c.order); n > 0 && c.order[n-1] == key {
		return
	}
	if idx := slices.Index(c.order, key); idx >= 0 {
		c.order = append(slices.Delete(c.order, idx, idx+1), key)
	}
}

func (v *Viewer) userBlockView(blk *ui.Memo[Block], onPreview func(acp.ContentBlockImage)) {
	hasImages := ui.NewMemo(func() bool { return len(blk.Get().images) > 0 })
	hasText := ui.NewMemo(func() bool { return blk.Get().text != "" })

	ui.Row().Style(s.Justify(s.End), s.Padding(0, 0, 0, 96)).Children(func() {
		ui.Column().Style(s.Align(s.End), s.Gap(8), s.MinWidth(0)).Children(func() {
			ui.Show(hasImages.Get, func() {
				ui.Row().Key("user-images").Style(
					s.Gap(8), s.Wrap(true), s.Justify(s.End), s.Align(s.Center),
				).Children(func() {
					ui.Dynamic(func() {
						imgs := blk.Get().images
						single := len(imgs) == 1
						for i, img := range imgs {
							item := img
							idx := i
							cached := v.thumbCache().get(item)
							userImageTile(idx, item, cached, single, onPreview)
						}
					})
				})
			})
			ui.Show(hasText.Get, func() {
				ui.Text(func() string { return blk.Get().text }).Selectable().Style(
					theme.FontSize(13), s.LineHeight(1.5), s.TextColor(theme.Text),
					s.Padding(8, 14), s.Radius(16), s.Background(theme.Chip), s.MinWidth(0),
				)
			})
		})
	})
}

func userImageTile(idx int, img acp.ContentBlockImage, cached cachedThumb, single bool, onPreview func(acp.ContentBlockImage)) {
	label := imageTileLabel(idx, img)
	tip := imageMetaLabel(img, cached.thumb, cached.sizeBytes)
	if cached.thumb != nil {
		w, h := userThumbBoxSize(cached.thumb, single)
		fit := ui.Cover
		if single {
			fit = ui.Contain
		}
		btn := ui.ButtonBase().Key("user-image-"+strconv.Itoa(idx)).Label(label).Tooltip(tip).Style(
			s.Width(w), s.Height(h), s.Radius(12), s.BorderWidth(1),
			s.BorderColor(theme.Divider), s.Background(theme.Chip),
			s.Overflow(s.Clip), s.Cursor(s.CursorPointer), s.NoShrink(true),
		)
		if onPreview != nil {
			btn.OnClick(func() { onPreview(img) })
		}
		btn.Children(func() {
			ui.Image(cached.thumb).Fit(fit).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
		return
	}

	badge := imageBadgeLabel(img.MIMEType)
	if cached.sizeBytes > 0 {
		badge += " · " + formatImageSize(cached.sizeBytes)
	}
	ui.Row().Key("user-image-fallback-"+strconv.Itoa(idx)).Label(label).Tooltip(tip).Style(
		s.Padding(8, 12), s.Gap(6), s.Align(s.Center), s.Radius(12), s.BorderWidth(1),
		s.BorderColor(theme.Divider), s.Background(theme.Chip), s.NoShrink(true),
	).Children(func() {
		ui.Icon(icon.Doc).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted), s.NoShrink(true))
		ui.Text(badge).Style(theme.FontSize(12), s.FontWeight(550), s.TextColor(theme.TextMuted), s.SingleLine(true))
	})
}

type previewImageState struct {
	img    acp.ContentBlockImage
	bmp    *ui.Bitmap
	rawLen int
}

func previewImageBoxBounds(vp ui.Size) (maxW, maxH float32) {
	maxW, maxH = 860, 600
	if vp.Width > 0 {
		maxW = min(max(vp.Width-80, 120), 860)
	}
	if vp.Height > 0 {
		maxH = min(max(vp.Height-128, 120), 600)
	}
	return maxW, maxH
}

func imagePreviewDialog(open *ui.Signal[bool], current *ui.Signal[acp.ContentBlockImage]) {
	ui.Watch(open.Get, func(isOpen, _ bool) {
		if !isOpen {
			cur := current.Peek()
			if cur.Data != "" || cur.MIMEType != "" || cur.URI != nil {
				current.Set(acp.ContentBlockImage{})
			}
		}
	})
	decoded := ui.NewMemoFunc(func() previewImageState {
		img := current.Get()
		if img.Data == "" {
			return previewImageState{}
		}
		bmp, rawLen := decodePreviewImage(img)
		return previewImageState{img: img, bmp: bmp, rawLen: rawLen}
	}, func(a, b previewImageState) bool {
		return imageBlockEqual(a.img, b.img) && a.bmp == b.bmp && a.rawLen == b.rawLen
	})

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.Overlay), s.Padding(24), s.Align(s.Center), s.Justify(s.Center))
		vp := backdrop.Size()
		panel.Key("image-preview-dialog").Label(locales.FilesPreview()).Style(
			s.MaxWidth(s.Percent(100)), s.MaxHeight(s.Percent(100)), s.Padding(14), s.Gap(10),
			s.Radius(16), s.Background(theme.Popover), theme.Floating(),
			s.Dynamic(func() s.Attr {
				sz := vp.Get()
				pw, ph := float32(920), float32(700)
				if sz.Width > 0 {
					pw = min(max(sz.Width-48, 160), 920)
				}
				if sz.Height > 0 {
					ph = min(max(sz.Height-48, 160), 700)
				}
				return s.Of(s.MaxWidth(pw), s.MaxHeight(ph))
			}),
		)
		ui.Dynamic(func() {
			st := decoded.Get()
			if st.img.Data == "" {
				return
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(imageMetaLabel(st.img, st.bmp, st.rawLen)).Style(
					theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				widget.IconButton(icon.Close, locales.Close(), func() { open.Set(false) })
			})
			if st.bmp != nil {
				bmp := st.bmp
				ui.Image(bmp).Fit(ui.Contain).Style(
					s.Radius(10),
					s.Dynamic(func() s.Attr {
						maxW, maxH := previewImageBoxBounds(vp.Get())
						w, h := fitImageBox(bmp, maxW, maxH)
						return s.Of(s.Width(w), s.Height(h))
					}),
				)
			} else {
				ui.Row().Style(
					s.Padding(24, 32), s.Gap(8), s.Align(s.Center), s.Justify(s.Center),
					s.Radius(10), s.Background(theme.Chip),
				).Children(func() {
					ui.Icon(icon.Doc).Style(s.Width(18), s.Height(18), s.TextColor(theme.TextMuted))
					ui.Text(imageBadgeLabel(st.img.MIMEType)).Style(theme.FontSize(13), s.FontWeight(550), s.TextColor(theme.Text))
				})
			}
		})
	})
}

func decodePreviewImage(img acp.ContentBlockImage) (*ui.Bitmap, int) {
	raw, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil || len(raw) == 0 {
		return nil, 0
	}
	bmp, err := ui.DecodeBitmapScaled(raw, transcriptPreviewSide)
	if err != nil {
		return nil, len(raw)
	}
	return bmp, len(raw)
}

func userThumbBoxSize(bmp *ui.Bitmap, single bool) (float32, float32) {
	if !single {
		return 120, 96
	}
	w, h := fitImageBox(bmp, 240, 180)
	return max(w, 64), max(h, 64)
}

func fitImageBox(bmp *ui.Bitmap, maxW, maxH float32) (float32, float32) {
	iw, ih := bmp.Size()
	if iw <= 0 || ih <= 0 {
		return min(maxW, 180), min(maxH, 120)
	}
	w, h := float32(iw), float32(ih)
	scale := min(maxW/w, maxH/h)
	if scale < 1 {
		w *= scale
		h *= scale
	}
	return max(w, 1), max(h, 1)
}

func imageTileLabel(idx int, img acp.ContentBlockImage) string {
	return fmt.Sprintf("%s %d (%s)", locales.FilesPreview(), idx+1, imageBadgeLabel(img.MIMEType))
}

func imageBadgeLabel(mime acp.MediaType) string {
	switch strings.ToLower(strings.TrimSpace(string(mime))) {
	case "image/png":
		return "PNG"
	case "image/jpeg":
		return "JPEG"
	case "image/gif":
		return "GIF"
	case "image/webp":
		return "WEBP"
	default:
		return "IMAGE"
	}
}

func imageMetaLabel(img acp.ContentBlockImage, bmp *ui.Bitmap, rawLen int) string {
	parts := []string{imageBadgeLabel(img.MIMEType)}
	if bmp != nil {
		if w, h := bmp.Size(); w > 0 && h > 0 {
			parts = append(parts, fmt.Sprintf("%d×%d", w, h))
		}
	}
	if rawLen > 0 {
		parts = append(parts, formatImageSize(rawLen))
	}
	return strings.Join(parts, " · ")
}

func formatImageSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", (n+512)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func stepEqual(a, b step) bool {
	if a.id != b.id || a.kind != b.kind || a.text != b.text || a.status != b.status ||
		a.took != b.took || a.placeholder != b.placeholder || !toolMetaEqual(a.meta, b.meta) {
		return false
	}
	return toolCallEqual(a.call, b.call)
}

func toolMetaEqual(a, b protocol.ToolMeta) bool {
	if a.Class != b.Class || a.Declined != b.Declined || a.Parent != b.Parent {
		return false
	}
	if (a.ExitCode == nil) != (b.ExitCode == nil) {
		return false
	}
	return a.ExitCode == nil || *a.ExitCode == *b.ExitCode
}

func toolCallEqual(a, b acp.SessionUpdateToolCallUpdate) bool {
	if a.ToolCallID != b.ToolCallID || a.Name != b.Name || a.Title != b.Title || a.Kind != b.Kind || a.Status != b.Status {
		return false
	}
	if !bytes.Equal(a.RawInput, b.RawInput) || !bytes.Equal(a.RawOutput, b.RawOutput) {
		return false
	}
	if toolOutput(a) != toolOutput(b) {
		return false
	}
	return slices.EqualFunc(fileChanges(a), fileChanges(b), diffChangeEqual)
}

func diffChangeEqual(a, b acp.DiffChange) bool {
	if a.Tag() != b.Tag() || changedPath(a) != changedPath(b) {
		return false
	}
	am, aOK := a.(acp.DiffChangeMove)
	bm, bOK := b.(acp.DiffChangeMove)
	return !aOK || !bOK || am.OldPath == bm.OldPath
}

func failed(st step) bool {
	return st.status == acp.ToolCallStatusFailed || st.meta.Declined || (st.meta.ExitCode != nil && *st.meta.ExitCode != 0)
}

func failure(st step) string {
	switch {
	case st.meta.Declined:
		return locales.StepDeclined()
	case st.meta.ExitCode != nil && *st.meta.ExitCode != 0:
		return locales.StepExit(*st.meta.ExitCode)
	}
	return locales.StateFailed()
}

func localLinkPath(dest string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(dest))
	if err != nil || u.Host != "" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	if scheme := strings.ToLower(u.Scheme); scheme != "" && scheme != "file" {
		return "", false
	}
	if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsRune(u.Path, 0) {
		return "", false
	}
	return filepath.Clean(u.Path), true
}

func (v *Viewer) localFileMenu(m *ui.Menu, dest string) {
	path, ok := localLinkPath(dest)
	if !ok {
		return
	}
	c := ui.Current()
	m.EditItems()
	m.Item(locales.CopyLocalPath()).OnClick(func() { c.WriteClipboard(path) })
	if v.RevealFile != nil {
		m.Item(locales.RevealLocalFile()).OnClick(func() { v.RevealFile(path) })
	}
}
