package files

import (
	"encoding/base64"
	"strconv"
	"strings"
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
	machineID    string
	machineName  string
	online       bool
	filePath     string
	absPath      string
	docKind      string
	mimeType     string
	size         int64
	permissions  string
	hasMeta      bool
	hasContent   bool
	mdPreviewOn  bool
	canBack      bool
	canForward   bool
	hasDiff      bool
	diffRoot     string
	diffRel      string
	diffStaged   bool
	diagErrors    int
	diagWarnings  int
	diagInfo      int
	diagTotal     int
	activeChat    ActiveChatTarget
	hasActiveChat bool
}

type fileNoticeSnap struct {
	show        bool
	machineID   string
	filePath    string
	loadedBytes int64
	truncated   bool
	nextOffset  int64
	more        bool
	offline     bool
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
		_ = p.diagRev.Get()
		mdPreviewOn := p.mdPreview.Get()
		t := target()
		if t.machineID == "" || t.filePath == "" {
			return fileHeaderSnap{}
		}
		ms := machineSnap.Get()
		doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
		kind := classifyFileBody(t.machineID, t.filePath, doc, mdPreviewOn)
		diffRoot, diffRel, diffStaged, hasDiff := p.gitChangeForFile(t.machineID, t.filePath)
		dErr, dWarn, dInfo, dTotal := p.diagnosticsSummary(t.machineID, t.filePath)
		var activeChat ActiveChatTarget
		var hasActiveChat bool
		if p.quoteHost.ActiveChat != nil {
			_ = remRev.Get()
			activeChat, hasActiveChat = p.quoteHost.ActiveChat()
		}
		return fileHeaderSnap{
			machineID:     t.machineID,
			machineName:   ms.name,
			online:        ms.online,
			filePath:      t.filePath,
			absPath:       doc.result.AbsolutePath,
			docKind:       doc.result.Kind,
			mimeType:      doc.result.MimeType,
			size:          doc.result.Size,
			permissions:   doc.result.Permissions,
			hasMeta:       kind != bodyEmpty && kind != bodyStatus,
			hasContent:    doc.content != "",
			mdPreviewOn:   mdPreviewOn,
			canBack:       p.jumps.CanBack(),
			canForward:    p.jumps.CanForward(),
			hasDiff:       hasDiff,
			diffRoot:      diffRoot,
			diffRel:       diffRel,
			diffStaged:    diffStaged,
			diagErrors:    dErr,
			diagWarnings:  dWarn,
			diagInfo:      dInfo,
			diagTotal:     dTotal,
			activeChat:    activeChat,
			hasActiveChat: hasActiveChat,
		}
	})

	ui.Column().Key("file-viewer-tab").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		headerHost := ui.Column().Key("file-header-host").Style(s.NoShrink(true), s.Align(s.Stretch))
		headerSize := headerHost.Size()
		headerHost.Children(func() {
			ui.Dynamic(func() {
				snap := headerSnap.Get()
				if snap.machineID == "" || snap.filePath == "" {
					return
				}
				w := headerSize.Get().Width
				compactMachine := w > 0 && w < 740
				compactDiags := w > 0 && w < 640
				showSize := w == 0 || w >= 620
				maxCrumbs := 3
				if w > 0 && w < 600 {
					maxCrumbs = 2
				}
				if w > 0 && w < 460 {
					maxCrumbs = 1
				}
				isMD := isMarkdownPath(snap.filePath) && snap.docKind == "text"
				isCode := snap.docKind == "text" && (!isMarkdownPath(snap.filePath) || !snap.mdPreviewOn)

				// Quiet VS Code-style single-row breadcrumb + borderless ghost action bar.
				ui.Row().Key("file-header").Style(
					s.MinHeight(28), s.Padding(2, 10), s.Gap(6),
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
					s.Background(theme.Card),
				).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(96), s.Gap(6), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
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
						ui.Row().Tooltip(machineName).Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true), s.MaxWidth(112)).Children(func() {
							widget.Dot(mark)
							if !compactMachine {
								ui.Text(machineName).Style(
									theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted),
									s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
								)
							}
						})

						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
							crumbs := compactPathCrumbs(pathCrumbs(snap.filePath), maxCrumbs)
							fileTip := fileMetadataTooltip(snap)
							if len(crumbs) > 1 {
								ui.Row().Style(s.Shrink(1), s.MinWidth(0), s.Gap(2), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
									for i, cr := range crumbs[:len(crumbs)-1] {
										if i > 0 {
											ui.Text("›").Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.NoShrink(true))
										}
										targetDir := cr.path
										ui.ButtonBase().Key("crumb-"+cr.label+"-"+targetDir).Label(cr.label).Tooltip(targetDir).Style(
											s.Height(22), s.MaxWidth(96), s.Padding(0, 4), s.Radius(4), s.Align(s.Center), s.NoShrink(true),
											s.Dynamic(func() s.Attr {
												pal := theme.For()
												return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
											}),
										).Children(func() {
											ui.Text(cr.label).Style(s.Font("monospace"), theme.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
										}).OnClick(func() { p.revealFolder(snap.machineID, targetDir) })
									}
									ui.Text("›").Style(theme.FontSize(11.5), s.TextColor(theme.TextFaint), s.NoShrink(true))
								})
							}
							if len(crumbs) > 0 {
								last := crumbs[len(crumbs)-1]
								ui.Text(last.label).Tooltip(fileTip).Style(
									s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
									s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(180), s.NoShrink(true),
								)
							}
						})

						if snap.hasMeta && showSize {
							ui.Text(formatBytes(snap.size)).Tooltip(fileMetadataTooltip(snap)).Style(
								s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint),
								s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true), s.Margin(0, 2, 0, 4),
							)
						}

						if snap.hasMeta && snap.docKind == "text" && snap.diagTotal > 0 {
							openDiags := func() {
								p.openDiagnosticsPicker(paneKey, snap.machineID, snap.filePath, inPanel)
							}
							ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								if snap.diagErrors > 0 {
									disp := locales.FilesDiagErrors(snap.diagErrors)
									if compactDiags {
										disp = strconv.Itoa(snap.diagErrors)
									}
									diagSummaryChip("diag-errors", locales.FilesDiagErrors(snap.diagErrors), disp, widget.MarkBad, openDiags)
								}
								if snap.diagWarnings > 0 {
									disp := locales.FilesDiagWarnings(snap.diagWarnings)
									if compactDiags {
										disp = strconv.Itoa(snap.diagWarnings)
									}
									diagSummaryChip("diag-warnings", locales.FilesDiagWarnings(snap.diagWarnings), disp, widget.MarkWarn, openDiags)
								}
								if snap.diagErrors == 0 && snap.diagWarnings == 0 && snap.diagInfo > 0 {
									disp := locales.FilesDiagInfo(snap.diagInfo)
									if compactDiags {
										disp = strconv.Itoa(snap.diagInfo)
									}
									diagSummaryChip("diag-info", locales.FilesDiagInfo(snap.diagInfo), disp, widget.MarkAccent, openDiags)
								}
							})
						}
					})

					ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						hasContextGroup := false
						if isMD {
							hasContextGroup = true
							inlineModeSwitch("md-mode",
								locales.FilesPreview(), p.mdPreview.Get, func() { p.mdPreview.Set(true) },
								locales.FilesSource(), func() bool { return !p.mdPreview.Get() }, func() { p.mdPreview.Set(false) },
							)
						}
						if isCode && p.canAttachCodeQuote() {
							hasContextGroup = true
							addTip := locales.FilesQuoteAddToChatTip()
							if snap.hasActiveChat && snap.activeChat.Title != "" {
								addTip = locales.FilesQuoteAddToNamed(snap.activeChat.Title)
							}
							if inPanel {
								fileIconButton("add-to-chat", icon.Chat, addTip, false, func() {
									p.addCodeQuoteToActiveOrPick(paneKey)
								})
							} else {
								ui.Row().Style(s.Gap(0), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									ui.ButtonBase().Key("add-to-chat").Label(locales.FilesQuoteAddToChat()).Tooltip(addTip).Style(
										s.Height(22), s.Padding(0, 6), s.Gap(4), s.Radius(4), s.Align(s.Center), s.NoShrink(true),
										s.Dynamic(func() s.Attr {
											pal := theme.For()
											return s.Of(
												s.Background(s.Transparent),
												s.TextColor(pal.Accent),
												s.Hover(s.Background(pal.RowHover)),
											)
										}),
									).Children(func() {
										ui.Icon(icon.Chat).Style(s.Width(12), s.Height(12), s.NoShrink(true))
										ui.Text(locales.FilesQuoteAddToChat()).Style(theme.FontSize(11.5), s.FontWeight(500), s.SingleLine(true))
									}).OnClick(func() { p.addCodeQuoteToActiveOrPick(paneKey) })

									if snap.hasActiveChat {
										ui.ButtonBase().Key("add-to-chat-pick").Label(locales.FilesQuoteChooseChat()).Tooltip(locales.FilesQuoteChooseChatTip()).Style(
											s.Width(18), s.Height(22), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
											s.Dynamic(func() s.Attr {
												pal := theme.For()
												return s.Of(
													s.Background(s.Transparent),
													s.TextColor(pal.TextMuted),
													s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
												)
											}),
										).Children(func() {
											ui.Icon(icon.Chevron).Style(s.Width(9), s.Height(9), s.Rotate(90))
										}).OnClick(func() { p.openCodeQuotePicker(paneKey) })
									}
								})
							}
						}
						if snap.hasDiff {
							hasContextGroup = true
							fileDiffBadge(func() {
								p.openDiff(snap.machineID, snap.diffRoot, snap.diffRel, snap.diffStaged)
							})
						}

						if isCode {
							if hasContextGroup {
								toolbarDivider()
							}
							fileIconButton("outline", icon.Tasks, locales.FilesOutline(), false, func() {
								p.requestSymbols(paneKey)
							})
							fileIconButton("find", icon.Search, locales.FilesFind(), false, func() {
								if st := p.editors.State(paneKey); st != nil {
									st.Run(editor.Find)
								}
							})
							miniToggle("wrap-toggle", locales.FilesWrap(), locales.FilesWrap(), p.wrapLines.Get, func() {
								p.wrapLines.Set(!p.wrapLines.Peek())
							})
							hasContextGroup = true
						}

						if hasContextGroup {
							toolbarDivider()
						}
						p.fileCopyToolbar(snap.machineID, snap.filePath, snap.absPath, snap.docKind, snap.hasContent, copied, copyText, inPanel)
						fileIconButton("reveal", icon.Folder, locales.FilesReveal(), false, func() {
							p.revealFolder(snap.machineID, parentRemotePath(snap.filePath))
						})
						if !inPanel && p.openPanel != nil {
							fileIconButton("open-right", icon.Panel, locales.FilesOpenOnRight(), false, func() {
								p.openFileInPanel(snap.machineID, snap.filePath)
							})
						}
						fileIconButton("reload", icon.Reload, locales.Refresh(), false, func() { p.loadFile(snap.machineID, snap.filePath, false) })
					})
				})
				ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(func() s.Color {
					return theme.For().Divider.Alpha(0.6)
				}))
			})
		})

		p.fileContentArea(paneKey, paneSlot, inPanel, r.Active, target)
		p.lspPickerOverlay(paneKey)
	})
}

func toolbarDivider() {
	ui.Box().Style(s.Width(1), s.Height(12), s.Margin(0, 2), s.NoShrink(true), s.Background(func() s.Color {
		return theme.For().Divider.Alpha(0.6)
	}))
}

func fileIconButton[L ui.StringValue](key string, svg *ui.SVG, label L, highlighted bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		s.Width(22), s.Height(22), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if highlighted {
				return s.Of(
					s.Background(pal.Success.Alpha(0.14)),
					s.TextColor(pal.Success),
				)
			}
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(13), s.Height(13))
	}).OnClick(onClick)
}

func fileDiffBadge(onClick func()) {
	ui.ButtonBase().Key("view-diff").Label(locales.FilesViewDiff()).Tooltip(locales.FilesViewDiff()).Style(
		s.Height(22), s.Padding(0, 6), s.Gap(4), s.Radius(4), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(pal.Attention),
				s.Hover(s.Background(pal.RowHover)),
			)
		}),
	).Children(func() {
		ui.Icon(icon.GitBranch).Style(s.Width(12), s.Height(12), s.NoShrink(true))
		ui.Text(locales.FilesDiffShort()).Style(theme.FontSize(11.5), s.FontWeight(500), s.SingleLine(true))
	}).OnClick(onClick)
}

func fileMetadataTooltip(snap fileHeaderSnap) string {
	path := snap.absPath
	if path == "" {
		path = snap.filePath
	}
	if !snap.hasMeta {
		return path
	}
	var parts []string
	if snap.docKind != "" {
		parts = append(parts, snap.docKind)
	}
	if snap.mimeType != "" {
		parts = append(parts, snap.mimeType)
	}
	parts = append(parts, formatBytes(snap.size))
	if snap.permissions != "" {
		parts = append(parts, snap.permissions)
	}
	parts = append(parts, locales.ProjectFilesReadOnly())
	if path == "" {
		return strings.Join(parts, " · ")
	}
	return path + "\n" + strings.Join(parts, " · ")
}

// compactPathCrumbs keeps the trailing parent folders and filename visible so
// deep remote paths never push the file name off-screen.
func compactPathCrumbs(crumbs []pathCrumb, maxItems int) []pathCrumb {
	if maxItems < 1 || len(crumbs) <= maxItems {
		return crumbs
	}
	if maxItems == 1 {
		return crumbs[len(crumbs)-1:]
	}
	tail := crumbs[len(crumbs)-(maxItems-1):]
	hiddenParent := crumbs[len(crumbs)-maxItems]
	out := make([]pathCrumb, 0, maxItems)
	out = append(out, pathCrumb{label: "…", path: hiddenParent.path})
	out = append(out, tail...)
	return out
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
		fileIconButtonDynamic("copy-compact", icon.Copy, func() string {
			if copied.Get() == copyKind {
				return locales.FilesCopied()
			}
			if copyKind == "content" {
				return locales.FilesCopyContent()
			}
			return locales.FilesCopyPath()
		}, func() bool { return copied.Get() == copyKind }, func() {
			if copyKind == "content" {
				copyText(copyKind, readContent())
				return
			}
			copyText(copyKind, readPath())
		})
		return
	}
	if docKind == "text" && hasContent {
		fileIconButtonDynamic("copy-content", icon.Copy, func() string {
			if copied.Get() == "content" {
				return locales.FilesCopied()
			}
			return locales.FilesCopyContent()
		}, func() bool { return copied.Get() == "content" }, func() {
			copyText("content", readContent())
		})
	}
	fileIconButtonDynamic("copy-path", icon.Doc, func() string {
		if copied.Get() == "path" {
			return locales.FilesCopied()
		}
		return locales.FilesCopyPath()
	}, func() bool { return copied.Get() == "path" }, func() {
		copyText("path", readPath())
	})
}

func fileIconButtonDynamic[L ui.StringValue](key string, svg *ui.SVG, label L, highlighted func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		s.Width(22), s.Height(22), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if highlighted != nil && highlighted() {
				return s.Of(
					s.Background(pal.Success.Alpha(0.14)),
					s.TextColor(pal.Success),
				)
			}
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(13), s.Height(13))
	}).OnClick(onClick)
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

	noticeSnap := ui.NewMemo(func() fileNoticeSnap {
		_ = p.rev.Get()
		t := target()
		if t.machineID == "" || t.filePath == "" {
			return fileNoticeSnap{}
		}
		doc := p.fileCache[fileKey{machineID: t.machineID, path: t.filePath}]
		kind := classifyFileBody(t.machineID, t.filePath, doc, p.mdPreview.Get())
		if kind == bodyEmpty || kind == bodyStatus {
			return fileNoticeSnap{}
		}
		offline := doc.status == statusOffline
		truncated := doc.result.Truncated || doc.result.NextOffset > 0
		if !offline && !truncated {
			return fileNoticeSnap{}
		}
		return fileNoticeSnap{
			show:        true,
			machineID:   t.machineID,
			filePath:    t.filePath,
			loadedBytes: int64(len(doc.content)),
			truncated:   doc.result.Truncated,
			nextOffset:  doc.result.NextOffset,
			more:        doc.more,
			offline:     offline,
		}
	})

	// Conditional offline/truncated notice stays reactive in its own strip so
	// the native code editor below never remounts on unrelated rev updates.
	ui.Dynamic(func() {
		snap := noticeSnap.Get()
		if !snap.show {
			return
		}
		ui.Row().Key("file-notice-bar").Style(
			s.MinHeight(26), s.Padding(3, 12), s.Gap(8), s.Align(s.Center), s.NoShrink(true),
			s.Dynamic(func() s.Attr { return s.Background(theme.For().Attention.Alpha(0.1)) }),
			s.Overflow(s.ClipX),
		).Children(func() {
			if snap.offline {
				ui.Text(locales.ProjectFilesOfflineCache()).Style(theme.FontSize(11), s.TextColor(theme.Attention), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			}
			if snap.truncated || snap.nextOffset > 0 {
				if snap.offline {
					ui.Text("·").Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.NoShrink(true))
				}
				ui.Text(locales.ProjectFilesLoaded(formatBytes(snap.loadedBytes))).Style(theme.FontSize(11), s.TextColor(theme.Attention), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
			}
			ui.Spacer()
			if snap.truncated || snap.nextOffset > 0 {
				widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, snap.more, func() {
					p.loadFile(snap.machineID, snap.filePath, true)
				})
			}
		})
		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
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
						p.addCodeQuoteToActiveOrPick(paneKey)
					})
					if _, hasActive := p.peekActiveChat(); hasActive {
						m.Item(locales.FilesQuoteChooseChat()).Shortcut(ui.Cmd|ui.Shift, ui.KeyL).OnClick(func() {
							p.openCodeQuotePicker(paneKey)
						})
					}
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

func diagSummaryChip(key, label, display string, mark widget.Mark, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Tooltip(label + " — " + locales.FilesLspDiagnostics()).Style(
		s.Padding(2, 6), s.Radius(5), s.Align(s.Center), s.Gap(4), s.NoShrink(true),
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
		ui.Text(display).Style(theme.FontSize(11), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true))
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
