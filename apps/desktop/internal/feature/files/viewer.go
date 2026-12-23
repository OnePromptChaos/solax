package files

import (
	"encoding/base64"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type fileTarget struct {
	active  bool
	machine string
	path    string
	online  bool
}

type fileHeaderSnap struct {
	machineID   string
	machineName string
	online      bool
	filePath    string
	absPath     string
	docKind     string
	hasContent  bool
	mdPreviewOn bool
	canBack     bool
	canForward  bool
	hasDiff     bool
	diffRoot    string
	diffRel     string
	diffStaged  bool
}

type fileMetaSnap struct {
	show         bool
	machineID    string
	filePath     string
	kind         string
	mimeType     string
	size         int64
	permissions  string
	loadedBytes  int64
	truncated    bool
	nextOffset   int64
	more         bool
	offline      bool
	diagErrors   int
	diagWarnings int
	diagInfo     int
	diagTotal    int
}

type diagSyncKey struct {
	machineID string
	filePath  string
	fileReq   uint64
	diagRev   uint64
}

type filePaneState struct {
	machineID string
	filePath  string
	line      int
	col       int
}

func parsePositiveQuery(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (p *Page) FileView(r *ui.Route) {
	// Drop backgrounded main file pages when leaving /file so kept-alive router
	// pages never hold extra editors or compete over file state.
	r.KeepAlive(false)
	remRev := widget.Track(p.rem)
	c := ui.Current()
	inPanel := widget.InPanel()
	paneSlot := "file-main"
	if inPanel {
		paneSlot = "file-panel"
	}
	paneKey := p.allocPaneKey(paneSlot)
	ui.OnCleanup(func() { p.releasePane(paneKey) })
	copied, copyText := newCopyHelper(c)

	r.Title(func() string {
		if path := r.Query("path"); path != "" {
			return baseRemoteName(path)
		}
		return locales.PanelFiles()
	})

	machineSnap := p.machineSnapMemo(remRev, func() string { return r.Query("machine") })

	ui.Watch(func() fileTarget {
		return fileTarget{
			active:  r.Active(),
			machine: r.Query("machine"),
			path:    cleanRemotePath(r.Query("path")),
			online:  machineSnap.Get().online,
		}
	}, func(t, _ fileTarget) {
		if t.active && t.machine != "" && t.path != "" {
			c.Post(func() { p.ensureFileLoaded(t.machine, t.path, false) })
		}
	})

	target := func() filePaneState {
		return filePaneState{
			machineID: r.Query("machine"),
			filePath:  cleanRemotePath(r.Query("path")),
			line:      parsePositiveQuery(r.Query("line")),
			col:       parsePositiveQuery(r.Query("col")),
		}
	}

	headerSnap := ui.NewMemo(func() fileHeaderSnap {
		_ = p.rev.Get()
		mdPreviewOn := p.mdPreview.Get()
		t := target()
		if t.machineID == "" || t.filePath == "" {
			return fileHeaderSnap{}
		}
		ms := machineSnap.Get()
		doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
		diffRoot, diffRel, diffStaged, hasDiff := p.gitChangeForFile(t.machineID, t.filePath)
		return fileHeaderSnap{
			machineID:   t.machineID,
			machineName: ms.name,
			online:      ms.online,
			filePath:    t.filePath,
			absPath:     doc.result.AbsolutePath,
			docKind:     doc.result.Kind,
			hasContent:  doc.content != "",
			mdPreviewOn: mdPreviewOn,
			canBack:     p.jumps.CanBack(),
			canForward:  p.jumps.CanForward(),
			hasDiff:     hasDiff,
			diffRoot:    diffRoot,
			diffRel:     diffRel,
			diffStaged:  diffStaged,
		}
	})

	ui.Column().Key("file-viewer-tab").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			snap := headerSnap.Get()
			if snap.machineID == "" || snap.filePath == "" {
				return
			}
			isCode := snap.docKind == "text" && (!isMarkdownPath(snap.filePath) || !snap.mdPreviewOn)

			// Breadcrumb + action bar.
			ui.Row().Key("file-header").Style(
				s.MinHeight(40), s.Padding(6, 12), s.Gap(8), s.Wrap(true),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
				s.Background(theme.Chrome),
			).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(160), s.Gap(8), s.Align(s.Center)).Children(func() {
					if snap.canBack || snap.canForward {
						ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							jumpNavButton("jump-back", icon.ArrowLeft, locales.FilesJumpBack(), snap.canBack, func() {
								p.jumpBack(paneKey)
							})
							jumpNavButton("jump-fwd", icon.ArrowRight, locales.FilesJumpForward(), snap.canForward, func() {
								p.jumpForward(paneKey)
							})
						})
					}

					machineName := snap.machineName
					if machineName == "" {
						machineName = snap.machineID
					}
					mark := widget.MarkQuiet
					if snap.online {
						mark = widget.MarkGood
					}
					ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						widget.Dot(mark)
						ui.Text(machineName).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted), s.SingleLine(true))
					})

					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
						crumbs := pathCrumbs(snap.filePath)
						for i, cr := range crumbs {
							if i > 0 {
								ui.Text("/").Style(s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.NoShrink(true))
							}
							isLast := i == len(crumbs)-1
							if isLast {
								ui.Text(cr.label).Style(
									s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
									s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
								)
								continue
							}
							targetDir := cr.path
							ui.ButtonBase().Key("crumb-"+targetDir).Label(cr.label).Tooltip(targetDir).Style(
								s.Height(22), s.Padding(0, 4), s.Radius(4), s.Align(s.Center), s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									pal := theme.For()
									return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
								}),
							).Children(func() {
								ui.Text(cr.label).Style(s.Font("monospace"), theme.FontSize(11.5), s.SingleLine(true))
							}).OnClick(func() { p.revealFolder(snap.machineID, targetDir) })
						}
					})
				})

				ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true), s.MinWidth(0)).Children(func() {
					if snap.hasDiff {
						widget.Button(locales.FilesViewDiff(), widget.PlainButton, false, func() {
							p.openDiff(snap.machineID, snap.diffRoot, snap.diffRel, snap.diffStaged)
						})
					}
					if isCode {
						if p.canAttachCodeQuote() {
							if inPanel {
								widget.IconButton(icon.Chat, locales.FilesQuoteAddToChatTip(), func() {
									p.openCodeQuotePicker(paneKey)
								})
							} else {
								ui.ButtonBase().Key("add-to-chat").Label(locales.FilesQuoteAddToChat()).Tooltip(locales.FilesQuoteAddToChatTip()).Style(
									s.Height(26), s.Padding(0, 9), s.Gap(5), s.Radius(6), s.Align(s.Center), s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										pal := theme.For()
										return s.Of(
											s.Background(pal.Accent.Alpha(0.14)),
											s.TextColor(pal.Accent),
											s.Hover(s.Background(pal.Accent.Alpha(0.24))),
										)
									}),
								).Children(func() {
									ui.Icon(icon.Chat).Style(s.Width(13), s.Height(13), s.NoShrink(true))
									ui.Text(locales.FilesQuoteAddToChat()).Style(theme.FontSize(12), s.FontWeight(500), s.SingleLine(true))
								}).OnClick(func() { p.openCodeQuotePicker(paneKey) })
							}
						}
						widget.IconButton(icon.Tasks, locales.FilesOutline(), func() {
							p.requestSymbols(paneKey)
						})
						widget.IconButton(icon.Search, locales.FilesFind(), func() {
							if st := p.editors.State(paneKey); st != nil {
								st.Run(editor.Find)
							}
						})
					}
					p.fileFormatToolbar("", snap.filePath, snap.docKind, snap.mdPreviewOn)
					widget.IconButton(icon.Folder, locales.FilesReveal(), func() {
						p.revealFolder(snap.machineID, parentRemotePath(snap.filePath))
					})
					p.fileCopyToolbar(snap.machineID, snap.filePath, snap.absPath, snap.docKind, snap.hasContent, copied, copyText, inPanel)
					if !inPanel && p.openPanel != nil {
						widget.IconButton(icon.Panel, locales.FilesOpenOnRight(), func() {
							p.openFileInPanel(snap.machineID, snap.filePath)
						})
					}
					widget.IconButton(icon.Reload, locales.Refresh(), func() { p.loadFile(snap.machineID, snap.filePath, false) })
				})
			})
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
		})

		p.fileContentArea(paneKey, paneSlot, inPanel, r.Active, target)
		p.lspPickerOverlay(paneKey)
	})
}

func jumpNavButton(key string, svg *ui.SVG, label string, enabled bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(label).Disabled(!enabled).Style(
		s.Width(24), s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if !enabled {
				return s.TextColor(pal.TextFaint.Alpha(0.45))
			}
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(12), s.Height(12))
	}).OnClick(func() {
		if enabled && onClick != nil {
			onClick()
		}
	})
}

func newCopyHelper(c *ui.Context) (*ui.Signal[string], func(kind, val string)) {
	copied := ui.NewSignal("")
	copyText := func(kind, val string) {
		if val == "" {
			return
		}
		c.WriteClipboard(val)
		copied.Set(kind)
		c.After(1500*time.Millisecond, func() {
			if copied.Peek() == kind {
				copied.Set("")
			}
		})
	}
	return copied, copyText
}

func (p *Page) fileFormatToolbar(keyPrefix, filePath, docKind string, mdPreviewOn bool) {
	isMD := isMarkdownPath(filePath)
	if isMD && docKind == "text" {
		inlineModeSwitch(keyPrefix+"md-mode",
			locales.FilesPreview(), p.mdPreview.Get, func() { p.mdPreview.Set(true) },
			locales.FilesSource(), func() bool { return !p.mdPreview.Get() }, func() { p.mdPreview.Set(false) },
		)
	}
	if docKind == "text" && (!isMD || !mdPreviewOn) {
		miniToggle(keyPrefix+"wrap-toggle", locales.FilesWrap(), locales.FilesWrap(), p.wrapLines.Get, func() {
			p.wrapLines.Set(!p.wrapLines.Peek())
		})
	}
}

func (p *Page) fileCopyToolbar(machineID, filePath, absPath, docKind string, hasContent bool, copied *ui.Signal[string], copyText func(kind, val string), compact bool) {
	readPath := func() string {
		if absPath != "" {
			return absPath
		}
		return filePath
	}
	readContent := func() string {
		return p.fileCache[fileKey{machineID: machineID, path: filePath}].content
	}
	if compact {
		copyKind := "path"
		if docKind == "text" && hasContent {
			copyKind = "content"
		}
		widget.IconButton(icon.Copy, func() string {
			if copied.Get() == copyKind {
				return locales.FilesCopied()
			}
			if copyKind == "content" {
				return locales.FilesCopyContent()
			}
			return locales.FilesCopyPath()
		}, func() {
			if copyKind == "content" {
				copyText(copyKind, readContent())
				return
			}
			copyText(copyKind, readPath())
		})
		return
	}
	widget.Button(func() string {
		if copied.Get() == "path" {
			return locales.FilesCopied()
		}
		return locales.FilesCopyPath()
	}, widget.PlainButton, false, func() {
		copyText("path", readPath())
	})
	if docKind == "text" && hasContent {
		widget.Button(func() string {
			if copied.Get() == "content" {
				return locales.FilesCopied()
			}
			return locales.FilesCopyContent()
		}, widget.PlainButton, false, func() {
			copyText("content", readContent())
		})
	}
}

type fileBodyKind uint8

const (
	bodyEmpty fileBodyKind = iota
	bodyStatus
	bodyMeta
	bodyImage
	bodyMarkdown
	bodyCode
)

func classifyFileBody(machineID, filePath string, doc fileDocState, mdPreviewOn bool) fileBodyKind {
	if machineID == "" || filePath == "" {
		return bodyEmpty
	}
	if doc.loading && !doc.loaded {
		return bodyStatus
	}
	if !doc.loaded && doc.status != statusReady && doc.status != statusLoading {
		return bodyStatus
	}
	if doc.result.AbsolutePath == "" {
		return bodyStatus
	}
	if doc.result.TooLarge || doc.result.Kind == "binary" {
		return bodyMeta
	}
	if doc.result.Kind == "image" {
		return bodyImage
	}
	if doc.result.Kind != "text" {
		return bodyMeta
	}
	if isMarkdownPath(filePath) && mdPreviewOn {
		return bodyMarkdown
	}
	return bodyCode
}

func (p *Page) fileContentArea(paneKey, paneSlot string, inPanel bool, active func() bool, target func() filePaneState) {
	bodyKind := ui.NewMemo(func() fileBodyKind {
		_ = p.rev.Get()
		t := target()
		if t.machineID == "" || t.filePath == "" {
			return bodyEmpty
		}
		doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
		return classifyFileBody(t.machineID, t.filePath, doc, p.mdPreview.Get())
	})

	metaSnap := ui.NewMemo(func() fileMetaSnap {
		_ = p.rev.Get()
		_ = p.diagRev.Get()
		t := target()
		if t.machineID == "" || t.filePath == "" {
			return fileMetaSnap{}
		}
		doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
		kind := classifyFileBody(t.machineID, t.filePath, doc, p.mdPreview.Get())
		if kind == bodyEmpty || kind == bodyStatus {
			return fileMetaSnap{}
		}
		dErr, dWarn, dInfo, dTotal := p.diagnosticsSummary(t.machineID, t.filePath)
		return fileMetaSnap{
			show:         true,
			machineID:    t.machineID,
			filePath:     t.filePath,
			kind:         doc.result.Kind,
			mimeType:     doc.result.MimeType,
			size:         doc.result.Size,
			permissions:  doc.result.Permissions,
			loadedBytes:  int64(len(doc.content)),
			truncated:    doc.result.Truncated,
			nextOffset:   doc.result.NextOffset,
			more:         doc.more,
			offline:      doc.status == statusOffline,
			diagErrors:   dErr,
			diagWarnings: dWarn,
			diagInfo:     dInfo,
			diagTotal:    dTotal,
		}
	})

	// Metadata & offline banner stay reactive in their own strip so the native
	// code editor below never remounts on unrelated rev updates.
	ui.Dynamic(func() {
		snap := metaSnap.Get()
		if !snap.show {
			return
		}
		ui.Row().Style(
			s.Padding(5, 14), s.Gap(10), s.Align(s.Center), s.NoShrink(true),
			s.Background(theme.Panel), s.Overflow(s.ClipX),
		).Children(func() {
			if snap.kind != "" {
				ui.Text(snap.kind).Style(theme.FontSize(11), s.TextColor(theme.TextMuted), s.NoShrink(true))
			}
			if snap.mimeType != "" {
				ui.Text(snap.mimeType).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			}
			ui.Text(formatBytes(snap.size)).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true))
			if snap.permissions != "" {
				ui.Text(snap.permissions).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.NoShrink(true))
			}
			ui.Spacer()
			if snap.truncated || snap.nextOffset > 0 {
				ui.Text(locales.ProjectFilesLoaded(formatBytes(snap.loadedBytes))).Style(theme.FontSize(11), s.TextColor(theme.Attention), s.NoShrink(true))
				widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, snap.more, func() {
					p.loadFile(snap.machineID, snap.filePath, true)
				})
			}
			if snap.kind == "text" && snap.diagTotal > 0 {
				openDiags := func() {
					p.openDiagnosticsPicker(paneKey, snap.machineID, snap.filePath, inPanel)
				}
				if snap.diagErrors > 0 {
					diagSummaryChip("diag-errors", locales.FilesDiagErrors(snap.diagErrors), widget.MarkBad, openDiags)
				}
				if snap.diagWarnings > 0 {
					diagSummaryChip("diag-warnings", locales.FilesDiagWarnings(snap.diagWarnings), widget.MarkWarn, openDiags)
				}
				if snap.diagErrors == 0 && snap.diagWarnings == 0 && snap.diagInfo > 0 {
					diagSummaryChip("diag-info", locales.FilesDiagInfo(snap.diagInfo), widget.MarkAccent, openDiags)
				}
			}
			widget.Chip(locales.ProjectFilesReadOnly(), widget.MarkQuiet)
		})
		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
		if snap.offline {
			p.noticeStrip(locales.ProjectFilesOfflineCache())
		}
	})

	ui.DynamicOn(bodyKind.Get, func(kind fileBodyKind) {
		switch kind {
		case bodyEmpty:
			fileEmptyState()
		case bodyStatus:
			ui.Dynamic(func() {
				_ = p.rev.Get()
				t := target()
				doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
				if doc.loading && !doc.loaded || doc.result.AbsolutePath == "" && (doc.status == statusReady || doc.status == statusLoading) {
					fileStatusCard(statusLoading, nil)
					return
				}
				fileStatusCard(doc.status, func() { p.loadFile(t.machineID, t.filePath, false) })
			})
		case bodyMeta:
			ui.Dynamic(func() {
				_ = p.rev.Get()
				t := target()
				doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
				fileMetadataCard(doc.result)
			})
		case bodyImage:
			ui.Dynamic(func() {
				_ = p.rev.Get()
				t := target()
				doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
				fileImagePreview(doc.result)
			})
		case bodyMarkdown:
			ui.Dynamic(func() {
				_ = p.rev.Get()
				t := target()
				doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
				ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(18, 24)).Children(func() {
					ui.Row().Style(s.Justify(s.Center)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(widget.ReadW)).Children(func() {
							size := theme.BaseFontSize()
							markdown.View(doc.content, &markdown.Options{
								Theme: &markdown.Theme{FontSize: float32(size)},
							})
						})
					})
				})
			})
		case bodyCode:
			onInput := p.codeInputHandler(paneKey)
			onDef := func(_ *editor.State, offset int) {
				p.requestDefinition(paneKey, offset)
			}
			onHover := func(_ *editor.State, req editor.HoverRequest) {
				p.requestHover(paneKey, req)
			}
			contextMenu := func(m *ui.Menu) {
				st := p.editors.State(paneKey)
				if st == nil {
					return
				}
				off := st.Cursor()
				if p.canAttachCodeQuote() {
					m.Item(locales.FilesQuoteAddToChat()).Shortcut(ui.Cmd, ui.KeyL).OnClick(func() {
						p.openCodeQuotePicker(paneKey)
					})
					m.Separator()
				}
				m.Item(locales.FilesLspFindReferences()).Shortcut(ui.Shift, ui.KeyF12).OnClick(func() {
					p.requestReferences(paneKey, off)
				})
				m.Item(locales.FilesLspGoToImplementation()).Shortcut(ui.Cmd, ui.KeyF12).OnClick(func() {
					p.requestImplementation(paneKey, off)
				})
				m.Item(locales.FilesLspShowHover()).OnClick(func() {
					p.requestHoverAt(paneKey, off, true)
				})
				m.Item(locales.FilesLspOutline()).Shortcut(ui.Cmd|ui.Shift, ui.KeyO).OnClick(func() {
					p.requestSymbols(paneKey)
				})
			}
			p.editors.View(func() CodeViewSpec {
				_ = p.rev.Get()
				t := target()
				if active == nil || active() {
					p.setPaneContext(paneKey, paneSlot, t.machineID, t.filePath, inPanel)
				}
				doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
				return CodeViewSpec{
					Key:       paneKey,
					Slot:      paneSlot,
					MachineID: t.machineID,
					FilePath:  t.filePath,
					Content:   doc.content,
					Wrap:      p.wrapLines.Get(),
					VimMode:   p.vimMode.Get(),
					Line:      t.line,
					Col:       t.col,
					JumpSeq:   p.jumpSeq.Get(),
					Callbacks: CodeViewCallbacks{
						OnInput:      onInput,
						OnDefinition: onDef,
						OnHover:      onHover,
						ContextMenu:  contextMenu,
					},
				}
			})
			ui.Watch(func() diagSyncKey {
				_ = p.rev.Get()
				t := target()
				fk := fileKey{machineID: t.machineID, path: t.filePath}
				return diagSyncKey{
					machineID: t.machineID,
					filePath:  t.filePath,
					fileReq:   p.fileReq[fk],
					diagRev:   p.diagRev.Get(),
				}
			}, func(k, _ diagSyncKey) {
				if k.machineID != "" && k.filePath != "" {
					p.applyDiagnosticsToPane(paneKey, k.machineID, k.filePath)
				}
			})
		}
	})

	p.lspNoticeOverlay(paneKey)
	p.codeQuoteOverlay(paneKey)
}

func diagSummaryChip(key, label string, mark widget.Mark, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(locales.FilesLspDiagnostics()).Style(
		s.Padding(2, 7), s.Radius(6), s.Align(s.Center), s.Gap(5), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			col := mark.Color(pal)
			return s.Of(
				s.TextColor(col),
				s.Background(col.Alpha(0.14)),
				s.Hover(s.Background(col.Alpha(0.24))),
			)
		}),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(func() s.Color {
			return mark.Color(theme.For())
		}))
		ui.Text(label).Style(theme.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true))
	}).OnClick(onClick)
}

func fileEmptyState() {
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
		ui.Icon(icon.Doc).Style(s.Width(26), s.Height(26), s.TextColor(theme.TextFaint))
		ui.Text(locales.ProjectFilesChoose()).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
		ui.Text(locales.ProjectFilesChooseDetail()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
	})
}

func fileStatusCard(st remoteStatus, retry func()) {
	title, detail := locales.ProjectFilesLoadingTitle(), locales.ProjectFilesLoadingDetail()
	switch st {
	case statusSlow:
		title, detail = locales.ProjectFilesSlowTitle(), locales.ProjectFilesSlowDetail()
	case statusOffline:
		title, detail = locales.ProjectFilesOfflineTitle(), locales.ProjectFilesOfflineDetail()
	case statusDenied:
		title, detail = locales.ProjectFilesPermissionTitle(), locales.ProjectFilesPermissionDetail()
	case statusNotFound:
		title, detail = locales.ProjectFilesNotFoundTitle(), locales.ProjectFilesNotFoundDetail()
	}
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(24)).Children(func() {
		if st == statusLoading {
			widget.StatusIcon("running", false, 18)
		} else {
			ui.Icon(icon.Doc).Style(s.Width(24), s.Height(24), s.TextColor(theme.Attention))
		}
		ui.Text(title).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
		ui.Text(detail).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
		if retry != nil && st != statusLoading {
			widget.Button(locales.FilesRetry(), widget.PlainButton, false, retry)
		}
	})
}

func fileMetadataCard(result protocol.FileReadResult) {
	ui.Column().Style(s.Grow(1), s.Padding(24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MaxWidth(520), s.Gap(8), s.Padding(16), s.Radius(10),
			s.Background(theme.Panel), s.BorderWidth(1), s.BorderColor(theme.Divider),
		).Children(func() {
			title := locales.ProjectFilesBinary()
			if result.TooLarge {
				title = locales.ProjectFilesTooLarge()
			}
			ui.Text(title).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
			ui.Text(locales.ProjectFilesMetadataOnly()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
			for _, item := range []struct{ name, value string }{
				{locales.ProjectFilesPath(), result.AbsolutePath},
				{locales.ProjectFilesSize(), formatBytes(result.Size)},
				{locales.ProjectFilesType(), result.MimeType},
				{locales.ProjectFilesPermissions(), result.Permissions},
			} {
				if item.value == "" {
					continue
				}
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Text(item.name).Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.Width(84), s.NoShrink(true))
					ui.Text(item.value).Selectable().Style(s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.Text), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				})
			}
		})
	})
}

func fileImagePreview(result protocol.FileReadResult) {
	data, err := base64.StdEncoding.DecodeString(result.Content)
	if err != nil || len(data) == 0 {
		fileMetadataCard(result)
		return
	}
	if svg, err := ui.ParseSVG(data); err == nil {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Panel), s.Padding(24)).Children(func() {
			ui.Image(svg).Style(s.MaxWidth(720), s.MaxHeight(520))
		})
		return
	}
	if bitmap, err := ui.DecodeBitmap(data); err == nil {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Panel), s.Padding(24)).Children(func() {
			ui.Image(bitmap).Style(s.MaxWidth(720), s.MaxHeight(520))
		})
		return
	}
	fileMetadataCard(result)
}
