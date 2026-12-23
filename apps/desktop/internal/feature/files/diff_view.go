package files

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type diffTarget struct {
	machine string
	root    string
	file    string
	staged  bool
	remRev  uint64
}

type flatDiffRow struct {
	key        string
	isHeader   bool
	filePath   string
	oldPath    string
	additions  int
	deletions  int
	binary     bool
	unified    *diffLine
	split      *splitDiffRow
}

func (p *Page) DiffView(r *ui.Route) {
	remRev := widget.Track(p.rem)
	c := ui.Current()

	r.Title(func() string {
		if file := r.Query("file"); file != "" {
			return baseRemoteName(file) + " · Diff"
		}
		return locales.GitAllChanges()
	})

	ui.Watch(func() diffTarget {
		return diffTarget{
			machine: r.Query("machine"),
			root:    cleanRemotePath(r.Query("root")),
			file:    r.Query("file"),
			staged:  r.Query("staged") == "1",
			remRev:  remRev.Get(),
		}
	}, func(t, _ diffTarget) {
		if t.machine != "" && t.root != "" {
			c.Post(func() { p.ensureDiffLoaded(t.machine, t.root, t.file, t.staged, false) })
		}
	})

	flatRows := ui.NewMemoFunc(func() []flatDiffRow {
		_ = p.rev.Get()
		machineID := r.Query("machine")
		root := cleanRemotePath(r.Query("root"))
		file := r.Query("file")
		staged := r.Query("staged") == "1"
		doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
		if !doc.loaded || doc.result.Diff == "" {
			return nil
		}
		files := parseUnifiedDiff(doc.result.Diff, file)
		splitMode := p.diffMode.Get() == "split"
		var out []flatDiffRow
		for fi, f := range files {
			if len(files) > 1 || file == "" {
				out = append(out, flatDiffRow{
					key:       fmt.Sprintf("hdr-%d-%s", fi, f.path),
					isHeader:  true,
					filePath:  f.path,
					oldPath:   f.oldPath,
					additions: f.additions,
					deletions: f.deletions,
					binary:    f.binary,
				})
			}
			if splitMode {
				for ri, sr := range buildSplitRows(f.lines) {
					sr := sr
					out = append(out, flatDiffRow{
						key:   fmt.Sprintf("sp-%d-%d", fi, ri),
						split: &sr,
					})
				}
			} else {
				for li, dl := range f.lines {
					dl := dl
					out = append(out, flatDiffRow{
						key:     fmt.Sprintf("un-%d-%d", fi, li),
						unified: &dl,
					})
				}
			}
		}
		return out
	}, func(a, b []flatDiffRow) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].key != b[i].key || a[i].isHeader != b[i].isHeader || a[i].filePath != b[i].filePath ||
				a[i].additions != b[i].additions || a[i].deletions != b[i].deletions {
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
		}
		return true
	})

	ui.Column().Key("git-diff-tab").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		ui.Dynamic(func() {
			_ = p.rev.Get()
			_ = remRev.Get()
			machineID := r.Query("machine")
			root := cleanRemotePath(r.Query("root"))
			file := r.Query("file")
			staged := r.Query("staged") == "1"
			if machineID == "" || root == "" {
				return
			}
			doc := p.diffCache[diffKey{machineID: machineID, root: root, file: file, staged: staged}]
			m, _ := p.machine(machineID)

			// Diff Header Bar.
			ui.Row().Key("diff-header").Style(
				s.MinHeight(40), s.Padding(6, 12), s.Gap(8), s.Align(s.Center), s.NoShrink(true),
				s.Background(theme.Chrome),
			).Children(func() {
				ui.Icon(icon.GitBranch).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted), s.NoShrink(true))
				title := locales.GitAllChanges()
				if file != "" {
					title = file
				}
				ui.Text(title).Tooltip(joinRemotePath(root, file)).Style(
					s.Font("monospace"), theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				machineName := m.Name
				if machineName == "" {
					machineName = machineID
				}
				widget.Chip(machineName, widget.MarkQuiet)
				if doc.result.Additions > 0 {
					ui.Text(fmt.Sprintf("+%d", doc.result.Additions)).Style(
						s.Font("monospace"), theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.Success), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
				if doc.result.Deletions > 0 {
					ui.Text(fmt.Sprintf("-%d", doc.result.Deletions)).Style(
						s.Font("monospace"), theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.Danger), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
				ui.Spacer()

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

				if file != "" {
					abs := joinRemotePath(root, file)
					widget.IconButton(icon.Doc, locales.FilesOpenFile(), func() { p.openFile(machineID, abs) })
				}
				widget.IconButton(icon.Reload, locales.Refresh(), func() { p.loadDiff(machineID, root, file, staged) })
			})
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))

			if doc.result.Truncated {
				p.noticeStrip(locales.GitDiffTruncated())
			}
			if doc.status == statusOffline && doc.loaded {
				p.noticeStrip(locales.ProjectFilesOfflineCache())
			}

			if doc.loading && !doc.loaded {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					widget.StatusIcon("running", false, 16)
					ui.Text(locales.GitDiffLoading()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted))
				})
				return
			}
			if !doc.loaded && doc.status != statusReady && doc.status != statusLoading {
				fileStatusCard(doc.status, func() { p.loadDiff(machineID, root, file, staged) })
				return
			}
			if doc.result.Binary {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.Doc).Style(s.Width(24), s.Height(24), s.TextColor(theme.TextFaint))
					ui.Text(locales.GitDiffBinary()).Style(theme.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.Text))
				})
				return
			}
			if len(flatRows.Get()) == 0 {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(24), s.Height(24), s.TextColor(theme.TextFaint))
					ui.Text(locales.GitDiffEmpty()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted))
				})
				return
			}

			ui.List(flatRows, func(row flatDiffRow) string { return row.key }, func(row flatDiffRow, _ ui.ListRow) {
				switch {
				case row.isHeader:
					p.diffFileHeaderRow(machineID, root, row)
				case row.unified != nil:
					unifiedDiffRow(*row.unified)
				case row.split != nil:
					splitDiffRowView(*row.split)
				}
			}).Style(s.Grow(1), s.MinHeight(0), s.Padding(4, 0, 16, 0))
		})
	})
}

func (p *Page) diffFileHeaderRow(machineID, root string, row flatDiffRow) {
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
		if row.filePath != "" {
			abs := joinRemotePath(root, row.filePath)
			widget.IconButton(icon.Doc, locales.FilesOpenFile(), func() { p.openFile(machineID, abs) })
		}
	})
}

func unifiedDiffRow(l diffLine) {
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
		ui.Text(l.text).Selectable().Style(
			s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text),
			s.LineHeight(1.4), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
	})
}

func splitDiffRowView(row splitDiffRow) {
	if row.hunk {
		unifiedDiffRow(diffLine{kind: diffLineHunk, text: row.text})
		return
	}
	if row.meta {
		unifiedDiffRow(diffLine{kind: diffLineMeta, text: row.text})
		return
	}
	ui.Row().Style(s.MinHeight(20), s.Align(s.Stretch)).Children(func() {
		splitCellView(row.left)
		ui.Box().Style(s.Width(1), s.Background(theme.Divider), s.NoShrink(true))
		splitCellView(row.right)
	})
}

func splitCellView(cell splitDiffCell) {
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
			ui.Text(cell.text).Selectable().Style(
				s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text),
				s.LineHeight(1.4), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			)
		}
	})
}

func formatDiffLineNum(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", n)
}

func inlineModeSwitch(key, leftLabel string, leftActive func() bool, onLeft func(), rightLabel string, rightActive func() bool, onRight func()) {
	ui.Row().Key(key).Style(
		s.Padding(2), s.Gap(2), s.Radius(7), s.Background(theme.Chip), s.NoShrink(true), s.Align(s.Center),
	).Children(func() {
		segBtn(key+"-l", leftLabel, leftActive, onLeft)
		segBtn(key+"-r", rightLabel, rightActive, onRight)
	})
}

func segBtn(key, label string, active func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Style(
		s.Height(22), s.Padding(0, 8), s.Radius(5), s.Align(s.Center), s.NoShrink(true),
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
