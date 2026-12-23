package files

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/syntax"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type diffTarget struct {
	active  bool
	machine string
	root    string
	file    string
	staged  bool
	online  bool
}

type sideFileTarget struct {
	active  bool
	open    bool
	machine string
	path    string
	online  bool
}

type diffHeaderSnap struct {
	machineID   string
	machineName string
	root        string
	file        string
	staged      bool
	additions   int
	deletions   int
}

type diffNoticeSnap struct {
	truncated bool
	offline   bool
}

type diffBodyKind uint8

const (
	diffBodyEmptyScope diffBodyKind = iota
	diffBodyLoading
	diffBodyError
	diffBodyBinary
	diffBodyEmpty
	diffBodyList
)

type sideFileHeaderSnap struct {
	machineID   string
	filePath    string
	absPath     string
	docKind     string
	hasContent  bool
	mdPreviewOn bool
}

type flatDiffRow struct {
	key       string
	machineID string
	root      string
	isHeader  bool
	filePath  string
	oldPath   string
	additions int
	deletions int
	binary    bool
	deleted   bool
	unified   *diffLine
	unifiedHL *diffCellHighlight
	split     *splitDiffRow
	leftHL    *diffCellHighlight
	rightHL   *diffCellHighlight
}

func flatDiffRowsEqual(a, b []flatDiffRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key || a[i].machineID != b[i].machineID || a[i].root != b[i].root ||
			a[i].isHeader != b[i].isHeader ||
			a[i].filePath != b[i].filePath || a[i].oldPath != b[i].oldPath ||
			a[i].additions != b[i].additions || a[i].deletions != b[i].deletions ||
			a[i].binary != b[i].binary || a[i].deleted != b[i].deleted {
			return false
		}
		if (a[i].unified == nil) != (b[i].unified == nil) || (a[i].split == nil) != (b[i].split == nil) {
			return false
		}
		if a[i].unified != nil && *a[i].unified != *b[i].unified {
			return false
		}
		if a[i].split != nil && *a[i].split != *b[i].split {
			return false
		}
		if !diffCellHighlightEqual(a[i].unifiedHL, b[i].unifiedHL) ||
			!diffCellHighlightEqual(a[i].leftHL, b[i].leftHL) ||
			!diffCellHighlightEqual(a[i].rightHL, b[i].rightHL) {
			return false
		}
	}
	return true
}

func diffFilesEqual(a, b []diffFile) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].path != b[i].path || a[i].oldPath != b[i].oldPath ||
			a[i].binary != b[i].binary || a[i].deleted != b[i].deleted ||
			a[i].additions != b[i].additions || a[i].deletions != b[i].deletions ||
			!slices.Equal(a[i].lines, b[i].lines) {
			return false
		}
	}
	return true
}

func (p *Page) DiffView(r *ui.Route) {
	r.KeepAlive(false)
	remRev := widget.Track(p.rem)
	c := ui.Current()
	copied, copyText := newCopyHelper(c)
	sidePaneKey := p.allocPaneKey("diff-side")
	ui.OnCleanup(func() { p.releasePane(sidePaneKey) })

	r.Title(func() string {
		if file := r.Query("file"); file != "" {
			return baseRemoteName(file) + " · Diff"
		}
		return locales.GitAllChanges()
	})

	machineSnap := p.machineSnapMemo(remRev, func() string { return r.Query("machine") })

	ui.Watch(func() diffTarget {
		return diffTarget{
			active:  r.Active(),
			machine: r.Query("machine"),
			root:    cleanRemotePath(r.Query("root")),
			file:    r.Query("file"),
			staged:  r.Query("staged") == "1",
			online:  machineSnap.Get().online,
		}
	}, func(t, _ diffTarget) {
		if t.active && t.machine != "" && t.root != "" {
			c.Post(func() { p.ensureDiffLoaded(t.machine, t.root, t.file, t.staged, false) })
		}
	})

	parsedFiles := ui.NewMemoFunc(func() []diffFile {
		_ = p.rev.Get()
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		file := r.Query("file")
		staged := r.Query("staged") == "1"
		doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
		if !doc.loaded || doc.result.Diff == "" {
			return nil
		}
		return parseUnifiedDiff(doc.result.Diff, file)
	}, diffFilesEqual)

	tokenizedFiles := ui.NewMemoFunc(func() []diffFileTokens {
		files := parsedFiles.Get()
		if len(files) == 0 {
			return nil
		}
		out := make([]diffFileTokens, len(files))
		for i, f := range files {
			out[i] = tokenizeDiffFile(f)
		}
		return out
	}, diffFileTokensSliceEqual)

	flatRows := ui.NewMemoFunc(func() []flatDiffRow {
		files := parsedFiles.Get()
		if len(files) == 0 {
			return nil
		}
		tokFiles := tokenizedFiles.Get()
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		file := r.Query("file")
		splitMode := p.diffMode.Get() == "split"
		var out []flatDiffRow
		for fi, f := range files {
			var ft diffFileTokens
			if fi < len(tokFiles) {
				ft = tokFiles[fi]
			}
			if len(files) > 1 || file == "" {
				out = append(out, flatDiffRow{
					key:       fmt.Sprintf("hdr-%s-%s-%d-%s", machineID, root, fi, f.path),
					machineID: machineID,
					root:      root,
					isHeader:  true,
					filePath:  f.path,
					oldPath:   f.oldPath,
					additions: f.additions,
					deletions: f.deletions,
					binary:    f.binary,
					deleted:   f.deleted,
				})
			}
			if splitMode {
				out = appendSplitFlatRows(out, fi, f.lines, ft)
			} else {
				out = appendUnifiedFlatRows(out, fi, f.lines, ft)
			}
		}
		return out
	}, flatDiffRowsEqual)

	sideFileRel := ui.NewMemo(func() string {
		if file := r.Query("file"); file != "" {
			return file
		}
		files := parsedFiles.Get()
		if pick := p.diffSidePick.Get(); pick != "" {
			for _, f := range files {
				if f.path == pick && !f.deleted {
					return pick
				}
			}
		}
		return firstNonDeletedDiffFile(files)
	})

	ui.Watch(func() sideFileTarget {
		if !p.diffSideOpen.Get() {
			return sideFileTarget{}
		}
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		rel := sideFileRel.Get()
		if machineID == "" || root == "" || rel == "" {
			return sideFileTarget{}
		}
		return sideFileTarget{
			active:  r.Active(),
			open:    true,
			machine: machineID,
			path:    joinRemotePath(root, rel),
			online:  machineSnap.Get().online,
		}
	}, func(t, _ sideFileTarget) {
		if t.active && t.open && t.machine != "" && t.path != "" {
			c.Post(func() { p.ensureFileLoaded(t.machine, t.path, false) })
		}
	})

	headerSnap := ui.NewMemo(func() diffHeaderSnap {
		_ = p.rev.Get()
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		if machineID == "" || root == "" {
			return diffHeaderSnap{}
		}
		file := r.Query("file")
		staged := r.Query("staged") == "1"
		doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
		ms := machineSnap.Get()
		return diffHeaderSnap{
			machineID:   machineID,
			machineName: ms.name,
			root:        root,
			file:        file,
			staged:      staged,
			additions:   doc.result.Additions,
			deletions:   doc.result.Deletions,
		}
	})

	notices := ui.NewMemo(func() diffNoticeSnap {
		_ = p.rev.Get()
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		if machineID == "" || root == "" {
			return diffNoticeSnap{}
		}
		file := r.Query("file")
		staged := r.Query("staged") == "1"
		doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
		return diffNoticeSnap{
			truncated: doc.result.Truncated,
			offline:   doc.status == statusOffline && doc.loaded,
		}
	})

	bodyKind := ui.NewMemo(func() diffBodyKind {
		_ = p.rev.Get()
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		if machineID == "" || root == "" {
			return diffBodyEmptyScope
		}
		file := r.Query("file")
		staged := r.Query("staged") == "1"
		doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
		if doc.loading && !doc.loaded {
			return diffBodyLoading
		}
		if !doc.loaded && doc.status != statusReady && doc.status != statusLoading {
			return diffBodyError
		}
		if doc.result.Binary {
			return diffBodyBinary
		}
		if len(flatRows.Get()) == 0 {
			return diffBodyEmpty
		}
		return diffBodyList
	})

	ui.Column().Key("git-diff-tab").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			snap := headerSnap.Get()
			if snap.machineID == "" || snap.root == "" {
				return
			}
			p.diffHeaderBar(snap, sideFileRel)
		})

		var splitSize ui.Reader[ui.Size]
		splitSize = ui.Row().Key("diff-split-body").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.Column().Key("diff-left-pane").Style(
				s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					if p.diffSideOpen.Get() {
						return s.Of(s.Grow(p.diffSideRatio.Get()), s.Basis(0))
					}
					return s.Grow(1)
				}),
			).Children(func() {
				ui.Dynamic(func() {
					n := notices.Get()
					if n.truncated {
						p.noticeStrip(locales.GitDiffTruncated())
					}
					if n.offline {
						p.noticeStrip(locales.ProjectFilesOfflineCache())
					}
				})

				ui.DynamicOn(bodyKind.Get, func(kind diffBodyKind) {
					switch kind {
					case diffBodyEmptyScope:
						return
					case diffBodyLoading:
						ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
							widget.StatusIcon("running", false, 16)
							ui.Text(locales.GitDiffLoading()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted))
						})
					case diffBodyError:
						ui.Dynamic(func() {
							_ = p.rev.Get()
							machineID := r.Query("machine")
							root := cleanRemotePath(r.Query("root"))
							file := r.Query("file")
							staged := r.Query("staged") == "1"
							doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
							fileStatusCard(doc.status, func() { p.loadDiff(machineID, root, file, staged) })
						})
					case diffBodyBinary:
						ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
							ui.Icon(icon.Doc).Style(s.Width(24), s.Height(24), s.TextColor(theme.TextFaint))
							ui.Text(locales.GitDiffBinary()).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text))
						})
					case diffBodyEmpty:
						ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
							ui.Icon(icon.GitBranch).Style(s.Width(24), s.Height(24), s.TextColor(theme.TextFaint))
							ui.Text(locales.GitDiffEmpty()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted))
						})
					case diffBodyList:
						ui.List(flatRows, func(row flatDiffRow) string { return row.key }, func(row flatDiffRow, _ ui.ListRow) {
							switch {
							case row.isHeader:
								p.diffFileHeaderRow(row.machineID, row.root, row, sideFileRel)
							case row.unified != nil:
								unifiedDiffRow(*row.unified, row.unifiedHL)
							case row.split != nil:
								splitDiffRowView(*row.split, row.leftHL, row.rightHL)
							}
						}).Style(s.Grow(1), s.MinHeight(0), s.Padding(4, 0, 16, 0))
					}
				})
			})

			ui.Show(p.diffSideOpen.Get, func() {
				p.diffSplitDivider(func() float32 {
					if splitSize == nil {
						return 0
					}
					return splitSize.Peek().Width
				})
				p.diffSideFilePane(r, sidePaneKey, sideFileRel, copied, copyText)
			})
		}).Size()
	})
}

func (p *Page) diffHeaderBar(snap diffHeaderSnap, sideFileRel *ui.Memo[string]) {
	machineID, root, file, staged := snap.machineID, snap.root, snap.file, snap.staged
	ui.Row().Key("diff-header").Style(
		s.MinHeight(40), s.Padding(6, 12), s.Gap(8), s.Wrap(true),
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
		s.Background(theme.Chrome),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(160), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.GitBranch).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted), s.NoShrink(true))
			title := locales.GitAllChanges()
			if file != "" {
				title = file
			}
			ui.Text(title).Tooltip(joinRemotePath(root, file)).Style(
				s.Font("monospace"), theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			machineName := snap.machineName
			if machineName == "" {
				machineName = machineID
			}
			widget.Chip(machineName, widget.MarkQuiet)
			if snap.additions > 0 {
				ui.Text(fmt.Sprintf("+%d", snap.additions)).Style(
					s.Font("monospace"), theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.Success), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			}
			if snap.deletions > 0 {
				ui.Text(fmt.Sprintf("-%d", snap.deletions)).Style(
					s.Font("monospace"), theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.Danger), s.FontFeatures("tnum"), s.NoShrink(true),
				)
			}
		})

		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true), s.MinWidth(0)).Children(func() {
			// Staged vs Working Tree toggle.
			inlineModeSwitch("diff-stage",
				locales.GitWorkingTree(), func() bool { return !staged }, func() {
					if staged && p.openTab != nil {
						p.openTab(route.DiffTab(machineID, root, file, false))
					}
				},
				locales.GitStaged(), func() bool { return staged }, func() {
					if !staged && p.openTab != nil {
						p.openTab(route.DiffTab(machineID, root, file, true))
					}
				},
			)

			// Unified vs Split view toggle.
			inlineModeSwitch("diff-layout",
				locales.GitDiffUnified(), func() bool { return p.diffMode.Get() != "split" }, func() { p.diffMode.Set("unified") },
				locales.GitDiffSplit(), func() bool { return p.diffMode.Get() == "split" }, func() { p.diffMode.Set("split") },
			)

			// Side-by-side File toggle.
			sideToggle := ui.ButtonBase().Key("diff-side-toggle").
				Label(locales.FilesSideBySide()).
				Tooltip(locales.FilesSideBySide()).
				Style(
					s.Height(26), s.Padding(0, 8), s.Gap(5), s.Radius(7), s.Align(s.Center), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						if p.diffSideOpen.Get() {
							return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
						}
						return s.Of(
							s.Background(pal.Chip), s.TextColor(pal.TextMuted),
							s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
						)
					}),
				).Children(func() {
				ui.Icon(icon.Panel).Style(s.Width(13), s.Height(13), s.NoShrink(true))
				ui.Text(locales.FilesSideBySide()).Style(
					theme.FontSize(11.5), s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						if p.diffSideOpen.Get() {
							return s.FontWeight(500)
						}
						return s.FontWeight(400)
					}),
				)
			})
			sideToggle.OnClick(func() {
				p.diffSideOpen.Set(!p.diffSideOpen.Peek())
			})

			if file != "" {
				abs := joinRemotePath(root, file)
				widget.IconButton(icon.Doc, locales.FilesOpenFile(), func() { p.openFile(machineID, abs) })
			}
			widget.IconButton(icon.Reload, locales.Refresh(), func() {
				p.loadDiff(machineID, root, file, staged)
				if p.diffSideOpen.Peek() {
					if rel := sideFileRel.Peek(); rel != "" {
						p.loadFile(machineID, joinRemotePath(root, rel), false)
					}
				}
			})
		})
	})
	ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
}

func (p *Page) diffSplitDivider(containerWidth func() float32) {
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	var startX, startRatio float32
	ui.Box().Key("diff-split-divider").Style(
		s.Width(1), s.Height(s.Fill), s.NoShrink(true),
		s.Background(theme.Divider),
	).Children(func() {
		ui.Row().Key("diff-split-handle").KeepFocus().Style(
			s.Position(s.Absolute), s.Left(-3), s.Top(0), s.Bottom(0), s.Width(7),
			s.Justify(s.Center), s.Align(s.Stretch), s.ZIndex(10), s.Cursor(s.CursorResizeColumn),
		).OnHover(func(in bool) {
			hovered.Set(in)
		}).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				if ev.Clicks == 2 {
					dragging.Set(false)
					p.diffSideRatio.Set(0.5)
					return
				}
				dragging.Set(true)
				startX = ev.Window.X
				startRatio = p.diffSideRatio.Peek()
			case ui.PointerMove:
				if !dragging.Peek() {
					return
				}
				w := containerWidth()
				if w <= 0 {
					return
				}
				next := min(max(startRatio+(ev.Window.X-startX)/w, 0.25), 0.75)
				p.diffSideRatio.Set(next)
			case ui.PointerRelease, ui.PointerCancel:
				if dragging.Peek() {
					dragging.Set(false)
				}
			}
		}).Children(func() {
			ui.Box().PassThrough(true).Style(
				s.Width(2), s.Height(s.Fill),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					switch {
					case dragging.Get():
						return s.Background(pal.Accent)
					case hovered.Get():
						return s.Background(pal.Accent.Alpha(0.5))
					default:
						return s.Background(s.Transparent)
					}
				}),
			)
		})
	})
}

func (p *Page) diffSideFilePane(
	r *ui.Route,
	sidePaneKey string,
	sideFileRel *ui.Memo[string],
	copied *ui.Signal[string],
	copyText func(kind, val string),
) {
	sideTarget := func() filePaneState {
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		rel := sideFileRel.Get()
		filePath := ""
		if root != "" && rel != "" {
			filePath = joinRemotePath(root, rel)
		}
		return filePaneState{machineID: machineID, filePath: filePath}
	}

	sideHeader := ui.NewMemo(func() sideFileHeaderSnap {
		_ = p.rev.Get()
		mdPreviewOn := p.mdPreview.Get()
		t := sideTarget()
		doc := fileDocState{}
		if t.machineID != "" && t.filePath != "" {
			doc = p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
		}
		return sideFileHeaderSnap{
			machineID:   t.machineID,
			filePath:    t.filePath,
			absPath:     doc.result.AbsolutePath,
			docKind:     doc.result.Kind,
			hasContent:  doc.content != "",
			mdPreviewOn: mdPreviewOn,
		}
	})

	ui.Column().Key("diff-side-file").Style(
		s.Basis(0), s.MinWidth(0), s.MinHeight(0), s.Align(s.Stretch),
		s.Dynamic(func() s.Attr {
			return s.Grow(1 - p.diffSideRatio.Get())
		}),
	).Children(func() {
		ui.Dynamic(func() {
			snap := sideHeader.Get()
			isCode := snap.docKind == "text" && (!isMarkdownPath(snap.filePath) || !snap.mdPreviewOn)

			ui.Row().Key("diff-side-file-header").Style(
				s.MinHeight(34), s.Padding(4, 10), s.Gap(6), s.Wrap(true),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
				s.Background(theme.Chrome),
			).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(80), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(icon.Doc).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
					name := locales.PanelFiles()
					tip := ""
					if snap.filePath != "" {
						name = baseRemoteName(snap.filePath)
						tip = snap.filePath
					}
					ui.Text(name).Tooltip(tip).Style(
						s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
				})

				ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					if snap.filePath != "" {
						if isCode {
							fileIconButton("side-find", icon.Search, locales.FilesFind(), false, func() {
								if st := p.editors.State(sidePaneKey); st != nil {
									st.Run(editor.Find)
								}
							})
						}
						p.fileFormatToolbar("side-", snap.filePath, snap.docKind, snap.mdPreviewOn)
						p.fileCopyToolbar(snap.machineID, snap.filePath, snap.absPath, snap.docKind, snap.hasContent, copied, copyText, true)
						fileIconButton("side-promote", icon.Promote, locales.PromoteToTab(), false, func() {
							p.openFile(snap.machineID, snap.filePath)
						})
					}
					fileIconButton("side-close", icon.Close, locales.Close(), false, func() {
						p.diffSideOpen.Set(false)
					})
				})
			})
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
		})

		p.fileContentArea(sidePaneKey, "diff-side", false, r.Active, sideTarget)
	})
}

func (p *Page) diffFileHeaderRow(machineID, root string, row flatDiffRow, sideFileRel *ui.Memo[string]) {
	ui.Row().Style(
		s.MinHeight(32), s.Margin(8, 12, 2, 12), s.Padding(0, 10), s.Gap(8), s.Radius(6),
		s.Align(s.Center), s.Background(theme.Panel), s.BorderWidth(1), s.BorderColor(theme.Divider),
	).Children(func() {
		ui.Icon(icon.Doc).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
		label := row.filePath
		if row.oldPath != "" && row.oldPath != row.filePath {
			label = row.oldPath + " → " + row.filePath
		}
		ui.Text(label).Style(
			s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		if row.binary {
			widget.Chip("binary", widget.MarkQuiet)
		} else {
			if row.additions > 0 {
				ui.Text(fmt.Sprintf("+%d", row.additions)).Style(s.Font("monospace"), theme.FontSize(11), s.FontWeight(600), s.TextColor(theme.Success), s.FontFeatures("tnum"), s.NoShrink(true))
			}
			if row.deletions > 0 {
				ui.Text(fmt.Sprintf("-%d", row.deletions)).Style(s.Font("monospace"), theme.FontSize(11), s.FontWeight(600), s.TextColor(theme.Danger), s.FontFeatures("tnum"), s.NoShrink(true))
			}
		}
		if !row.deleted && row.filePath != "" {
			fileRel := row.filePath
			sideTip := locales.FilesOpenSideFile(fileRel)
			sideBtn := ui.ButtonBase().Key("side-"+fileRel).Label(sideTip).Tooltip(sideTip).Style(
				s.Width(24), s.Height(24), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if p.diffSideOpen.Get() && sideFileRel.Get() == fileRel {
						return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
					}
					return s.Of(
						s.TextColor(pal.TextMuted),
						s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
					)
				}),
			).Children(func() {
				ui.Icon(icon.Panel).Style(s.Width(14), s.Height(14))
			})
			sideBtn.OnClick(func() {
				p.diffSidePick.Set(fileRel)
				p.diffSideOpen.Set(true)
			})
		}
		if row.filePath != "" {
			abs := joinRemotePath(root, row.filePath)
			widget.IconButton(icon.Doc, locales.FilesOpenFile(), func() { p.openFile(machineID, abs) })
		}
	})
}

func unifiedDiffRow(l diffLine, hl *diffCellHighlight) {
	if l.kind == diffLineHunk {
		ui.Row().Style(
			s.MinHeight(24), s.Padding(2, 14), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				return s.Of(s.Background(pal.Accent.Alpha(0.10)), s.TextColor(pal.Accent))
			}),
		).Children(func() {
			ui.Text(l.text).Selectable().Style(s.Font("monospace"), theme.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"))
		})
		return
	}
	if l.kind == diffLineMeta {
		ui.Row().Style(s.MinHeight(20), s.Padding(1, 14), s.Align(s.Center)).Children(func() {
			ui.Text(l.text).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
		return
	}

	sign := " "
	switch l.kind {
	case diffLineAdd:
		sign = "+"
	case diffLineDel:
		sign = "-"
	}

	ui.Row().Style(
		s.MinHeight(20), s.Align(s.Start), s.Padding(0, 12, 0, 0),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			switch l.kind {
			case diffLineAdd:
				return s.Background(pal.Success.Alpha(0.14))
			case diffLineDel:
				return s.Background(pal.Danger.Alpha(0.14))
			default:
				return s.Attr{}
			}
		}),
	).Children(func() {
		ui.Box().Style(
			s.Width(3), s.Height(s.Fill), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				switch l.kind {
				case diffLineAdd:
					return s.Background(pal.Success)
				case diffLineDel:
					return s.Background(pal.Danger)
				default:
					return s.Background(s.Transparent)
				}
			}),
		)
		ui.Text(formatDiffLineNum(l.oldLine)).Style(
			s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
			s.Width(44), s.TextAlign(s.End), s.Padding(0, 6, 0, 4), s.NoShrink(true),
		)
		ui.Text(formatDiffLineNum(l.newLine)).Style(
			s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
			s.Width(44), s.TextAlign(s.End), s.Padding(0, 6, 0, 2), s.NoShrink(true),
		)
		ui.Text(sign).Style(
			s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.Width(16), s.TextAlign(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				pal := theme.For()
				switch l.kind {
				case diffLineAdd:
					return s.TextColor(pal.Success)
				case diffLineDel:
					return s.TextColor(pal.Danger)
				default:
					return s.TextColor(pal.TextFaint)
				}
			}),
		)
		diffCodeText(l.text, l.kind, hl)
	})
}

func splitDiffRowView(row splitDiffRow, leftHL, rightHL *diffCellHighlight) {
	if row.hunk {
		unifiedDiffRow(diffLine{kind: diffLineHunk, text: row.text}, nil)
		return
	}
	if row.meta {
		unifiedDiffRow(diffLine{kind: diffLineMeta, text: row.text}, nil)
		return
	}
	ui.Row().Style(s.MinHeight(20), s.Align(s.Stretch)).Children(func() {
		splitCellView(row.left, leftHL)
		ui.Box().Style(s.Width(1), s.Background(theme.Divider), s.NoShrink(true))
		splitCellView(row.right, rightHL)
	})
}

func splitCellView(cell splitDiffCell, hl *diffCellHighlight) {
	ui.Row().Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(0, 8, 0, 0), s.Align(s.Start),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if !cell.has {
				return s.Background(pal.Panel.Alpha(0.5))
			}
			switch cell.kind {
			case diffLineAdd:
				return s.Background(pal.Success.Alpha(0.14))
			case diffLineDel:
				return s.Background(pal.Danger.Alpha(0.14))
			default:
				return s.Attr{}
			}
		}),
	).Children(func() {
		ui.Text(formatDiffLineNum(cell.line)).Style(
			s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
			s.Width(42), s.TextAlign(s.End), s.Padding(0, 8, 0, 4), s.NoShrink(true),
		)
		if cell.has {
			diffCodeText(cell.text, cell.kind, hl)
		}
	})
}

func diffCodeText(text string, kind diffLineKind, hl *diffCellHighlight) {
	var toks []syntax.Token
	var inline []byteRange
	if hl != nil {
		toks = hl.toks
		inline = hl.inline
	}
	ui.Spans(func() []ui.Span {
		pal := theme.For()
		edTheme := syntaxThemeFor(theme.Name(), pal)
		return codeLineSpans(text, toks, inline, diffInlineBg(pal, kind), edTheme)
	}).Selectable().Style(
		s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text),
		s.LineHeight(1.4), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
	)
}

func formatDiffLineNum(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", n)
}

func inlineModeSwitch(key, leftLabel string, leftActive func() bool, onLeft func(), rightLabel string, rightActive func() bool, onRight func()) {
	ui.Row().Key(key).Style(
		s.Padding(2), s.Gap(2), s.Radius(6), s.Background(theme.Chip), s.NoShrink(true), s.Align(s.Center),
	).Children(func() {
		segBtn(key+"-l", leftLabel, leftActive, onLeft)
		segBtn(key+"-r", rightLabel, rightActive, onRight)
	})
}

func segBtn(key, label string, active func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Style(
		s.Height(20), s.Padding(0, 8), s.Radius(4), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active() {
				return s.Of(s.Background(pal.Card), s.TextColor(pal.Text))
			}
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Text(label).Style(
			theme.FontSize(11.5), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if active() {
					return s.FontWeight(500)
				}
				return s.FontWeight(400)
			}),
		)
	}).OnClick(onClick)
}
