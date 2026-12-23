package files

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type fileTarget struct {
	machine string
	path    string
	remRev  uint64
}

type numberedLine struct {
	num  int
	text string
}

func (p *Page) FileView(r *ui.Route) {
	remRev := widget.Track(p.rem)
	c := ui.Current()
	inPanel := widget.InPanel()
	copied, copyText := newCopyHelper(c)

	r.Title(func() string {
		if path := r.Query("path"); path != "" {
			return baseRemoteName(path)
		}
		return locales.PanelFiles()
	})

	ui.Watch(func() fileTarget {
		return fileTarget{
			machine: r.Query("machine"),
			path:    cleanRemotePath(r.Query("path")),
			remRev:  remRev.Get(),
		}
	}, func(t, _ fileTarget) {
		if t.machine != "" && t.path != "" {
			c.Post(func() { p.ensureFileLoaded(t.machine, t.path, false) })
		}
	})

	lines := p.fileLinesMemo(func() (string, string) {
		return r.Query("machine"), cleanRemotePath(r.Query("path"))
	})

	ui.Column().Key("file-viewer-tab").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			_ = p.rev.Get()
			_ = remRev.Get()
			mdPreviewOn := p.mdPreview.Get()
			wrap := p.wrapLines.Get()
			machineID := r.Query("machine")
			filePath := cleanRemotePath(r.Query("path"))
			if machineID == "" || filePath == "" {
				fileEmptyState()
				return
			}
			doc := p.fileCache[fileKey{machineID: machineID, path: filePath}]
			m, _ := p.machine(machineID)
			diffRoot, diffRel, diffStaged, hasDiff := p.gitChangeForFile(machineID, filePath)

			// Breadcrumb + action bar.
			ui.Row().Key("file-header").Style(
				s.MinHeight(40), s.Padding(6, 12), s.Gap(8), s.Wrap(true),
				s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
				s.Background(theme.Chrome),
			).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(160), s.Gap(8), s.Align(s.Center)).Children(func() {
					machineName := m.Name
					if machineName == "" {
						machineName = machineID
					}
					mark := widget.MarkQuiet
					if m.Online {
						mark = widget.MarkGood
					}
					ui.Row().Style(s.Gap(5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						widget.Dot(mark)
						ui.Text(machineName).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted), s.SingleLine(true))
					})

					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Center), s.Overflow(s.ClipX)).Children(func() {
						crumbs := pathCrumbs(filePath)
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
							}).OnClick(func() { p.revealFolder(machineID, targetDir) })
						}
					})
				})

				ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true), s.MinWidth(0)).Children(func() {
					if hasDiff {
						widget.Button(locales.FilesViewDiff(), widget.PlainButton, false, func() {
							p.openDiff(machineID, diffRoot, diffRel, diffStaged)
						})
					}
					p.fileFormatToolbar("", filePath, doc, mdPreviewOn)
					widget.IconButton(icon.Folder, locales.FilesReveal(), func() {
						p.revealFolder(machineID, parentRemotePath(filePath))
					})
					fileCopyToolbar(filePath, doc, copied, copyText, inPanel)
					if !inPanel && p.openPanel != nil {
						widget.IconButton(icon.Panel, locales.FilesOpenOnRight(), func() {
							p.openFileInPanel(machineID, filePath)
						})
					}
					widget.IconButton(icon.Reload, locales.Refresh(), func() { p.loadFile(machineID, filePath, false) })
				})
			})
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))

			p.fileContentBody(machineID, filePath, doc, lines, mdPreviewOn, wrap)
		})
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

func (p *Page) fileLinesMemo(target func() (machineID, filePath string)) *ui.Memo[[]numberedLine] {
	return ui.NewMemoFunc(func() []numberedLine {
		_ = p.rev.Get()
		machineID, filePath := target()
		if machineID == "" || filePath == "" {
			return nil
		}
		doc := p.fileCache[fileKey{machineID: machineID, path: filePath}]
		if doc.content == "" {
			return nil
		}
		raw := strings.Split(doc.content, "\n")
		out := make([]numberedLine, len(raw))
		for i, line := range raw {
			out[i] = numberedLine{num: i + 1, text: line}
		}
		return out
	}, slices.Equal)
}

func (p *Page) fileFormatToolbar(keyPrefix, filePath string, doc fileDocState, mdPreviewOn bool) {
	isMD := isMarkdownPath(filePath)
	if isMD && doc.result.Kind == "text" {
		inlineModeSwitch(keyPrefix+"md-mode",
			locales.FilesPreview(), p.mdPreview.Get, func() { p.mdPreview.Set(true) },
			locales.FilesSource(), func() bool { return !p.mdPreview.Get() }, func() { p.mdPreview.Set(false) },
		)
	}
	if doc.result.Kind == "text" && (!isMD || !mdPreviewOn) {
		miniToggle(keyPrefix+"wrap-toggle", locales.FilesWrap(), locales.FilesWrap(), p.wrapLines.Get, func() {
			p.wrapLines.Set(!p.wrapLines.Peek())
		})
	}
}

func fileCopyToolbar(filePath string, doc fileDocState, copied *ui.Signal[string], copyText func(kind, val string), compact bool) {
	if compact {
		copyKind := "path"
		copyVal := doc.result.AbsolutePath
		if copyVal == "" {
			copyVal = filePath
		}
		if doc.result.Kind == "text" && doc.content != "" {
			copyKind = "content"
			copyVal = doc.content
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
			copyText(copyKind, copyVal)
		})
		return
	}
	widget.Button(func() string {
		if copied.Get() == "path" {
			return locales.FilesCopied()
		}
		return locales.FilesCopyPath()
	}, widget.PlainButton, false, func() {
		val := doc.result.AbsolutePath
		if val == "" {
			val = filePath
		}
		copyText("path", val)
	})
	if doc.result.Kind == "text" && doc.content != "" {
		widget.Button(func() string {
			if copied.Get() == "content" {
				return locales.FilesCopied()
			}
			return locales.FilesCopyContent()
		}, widget.PlainButton, false, func() {
			copyText("content", doc.content)
		})
	}
}

func (p *Page) fileContentBody(machineID, filePath string, doc fileDocState, lines *ui.Memo[[]numberedLine], mdPreviewOn, wrap bool) {
	if machineID == "" || filePath == "" {
		fileEmptyState()
		return
	}
	if doc.loading && !doc.loaded {
		fileStatusCard(statusLoading, nil)
		return
	}
	if !doc.loaded && doc.status != statusReady && doc.status != statusLoading {
		fileStatusCard(doc.status, func() { p.loadFile(machineID, filePath, false) })
		return
	}
	if doc.result.AbsolutePath == "" {
		fileStatusCard(statusLoading, nil)
		return
	}

	// Metadata & truncation bar.
	ui.Row().Style(
		s.Padding(5, 14), s.Gap(10), s.Align(s.Center), s.NoShrink(true),
		s.Background(theme.Panel), s.Overflow(s.ClipX),
	).Children(func() {
		if doc.result.Kind != "" {
			ui.Text(doc.result.Kind).Style(theme.FontSize(11), s.TextColor(theme.TextMuted), s.NoShrink(true))
		}
		if doc.result.MimeType != "" {
			ui.Text(doc.result.MimeType).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		}
		ui.Text(formatBytes(doc.result.Size)).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true))
		if doc.result.Permissions != "" {
			ui.Text(doc.result.Permissions).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.NoShrink(true))
		}
		ui.Spacer()
		if doc.result.Truncated || doc.result.NextOffset > 0 {
			ui.Text(locales.ProjectFilesLoaded(formatBytes(int64(len(doc.content))))).Style(theme.FontSize(11), s.TextColor(theme.Attention), s.NoShrink(true))
			widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, doc.more, func() {
				p.loadFile(machineID, filePath, true)
			})
		}
		widget.Chip(locales.ProjectFilesReadOnly(), widget.MarkQuiet)
	})
	ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))

	if doc.status == statusOffline {
		p.noticeStrip(locales.ProjectFilesOfflineCache())
	}

	if doc.result.TooLarge || doc.result.Kind == "binary" {
		fileMetadataCard(doc.result)
		return
	}
	if doc.result.Kind == "image" {
		fileImagePreview(doc.result)
		return
	}
	if doc.result.Kind != "text" {
		fileMetadataCard(doc.result)
		return
	}
	if isMarkdownPath(filePath) && mdPreviewOn {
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
		return
	}

	ui.List(lines, func(l numberedLine) string { return fmt.Sprintf("ln-%d", l.num) }, func(l numberedLine, _ ui.ListRow) {
		ui.Row().Style(s.MinHeight(20), s.Align(s.Start), s.Padding(0, 12, 0, 0)).Children(func() {
			ui.Text(fmt.Sprintf("%5d", l.num)).Style(
				s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.TextFaint),
				s.FontFeatures("tnum"), s.Width(54), s.TextAlign(s.End),
				s.Padding(0, 12, 0, 6), s.NoShrink(true),
			)
			code := ui.Text(l.text).Selectable().Style(
				s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text),
				s.LineHeight(1.45), s.Grow(1), s.MinWidth(0),
			)
			if !wrap {
				code.Style(s.SingleLine(true), s.Ellipsis("…"))
			}
		})
	}).Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 0))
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
