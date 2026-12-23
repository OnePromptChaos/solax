package files

import (
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type scopeReq struct {
	machine string
	root    string
	remRev  uint64
	projID  string
}

func (p *Page) ExplorerView(r *ui.Route) {
	r.Title(locales.PanelFiles())
	remRev := widget.Track(p.rem)
	c := ui.Current()

	ui.Watch(func() scopeReq {
		rv := remRev.Get()
		projID := ""
		if p.activeProject != nil {
			if pr, ok := p.activeProject(); ok {
				projID = pr.ID
			}
		}
		return scopeReq{
			machine: r.Query("machine"),
			root:    r.Query("root"),
			remRev:  rv,
			projID:  projID,
		}
	}, func(req, _ scopeReq) {
		c.Post(func() { p.resolveScope(req.machine, req.root) })
	})

	rows := ui.NewMemoFunc(func() []treeRow {
		_ = p.rev.Get()
		_ = remRev.Get()
		if p.machineID == "" || p.root == "" {
			return nil
		}
		gitSt := p.gitCache[dirKey{machineID: p.machineID, path: p.root}]
		gitByPath, gitDirtyDirs := buildGitIndex(p.root, gitSt.result)
		return projectTreeRows(treeOptions{
			machineID:      p.machineID,
			root:           p.root,
			showHidden:     p.showHidden.Get(),
			compactFolders: p.compactFolders.Get(),
			filter:         p.filterQuery.Get(),
			dirCache:       p.dirCache,
			expanded:       p.expanded,
			gitStatus:      gitByPath,
			gitDirtyDirs:   gitDirtyDirs,
		})
	}, func(a, b []treeRow) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].key != b[i].key || a[i].name != b[i].name || a[i].expanded != b[i].expanded ||
				a[i].loading != b[i].loading || a[i].gitStatus != b[i].gitStatus ||
				a[i].gitDirty != b[i].gitDirty || a[i].errMsg != b[i].errMsg ||
				a[i].isLast != b[i].isLast || !slices.Equal(a[i].guides, b[i].guides) {
				return false
			}
		}
		return true
	})

	ui.Column().Key("files-explorer").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		p.scopeHeader(remRev, true)
		p.explorerToolbar(remRev)

		ui.Show(p.filterOpen.Get, func() {
			ui.Row().Key("files-filter-bar").Style(
				s.Padding(4, 8, 6, 8), s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Row().Style(
					s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 8), s.Gap(6), s.Radius(7),
					s.Align(s.Center), s.BorderWidth(1), s.BorderColor(theme.Divider), s.Background(theme.Panel),
				).Children(func() {
					ui.Icon(icon.Search).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextFaint), s.NoShrink(true))
					in := ui.TextInputBase(p.filterQuery).Placeholder(locales.FilesFilterPlaceholder())
					in.Key("files-filter-input").Label(locales.FilesFilterPlaceholder()).Style(
						s.Grow(1), s.MinWidth(0), theme.FontSize(12),
					)
					ui.Show(func() bool { return p.filterQuery.Get() != "" }, func() {
						widget.IconButton(icon.Close, locales.ClearFilter(), func() { p.filterQuery.Set("") })
					})
				})
			})
		})

		ui.Dynamic(func() {
			_ = p.rev.Get()
			_ = remRev.Get()
			if p.machineID == "" {
				return
			}
			st := p.dirCache[dirKey{machineID: p.machineID, path: p.root}]
			if st.status == statusOffline && len(st.entries) > 0 {
				p.noticeStrip(locales.ProjectFilesOfflineCache())
			}
		})

		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))

		ui.Dynamic(func() {
			_ = remRev.Get()
			_ = p.rev.Get()
			if p.machineID == "" {
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.Machine).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.ProjectBrowseNoMachines()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
				})
				return
			}
			ui.List(rows, func(row treeRow) string { return row.key }, func(row treeRow, _ ui.ListRow) {
				p.treeRowView(row)
			}).Style(s.Grow(1), s.MinHeight(0), s.Padding(4, 4, 10, 4))
		})
	})
}

func (p *Page) scopeHeader(remRev *ui.Signal[uint64], showUp bool) {
	ui.Dynamic(func() {
		_ = remRev.Get()
		_ = p.rev.Get()
		machines := p.approvedMachines()
		if len(machines) == 0 {
			return
		}
		ids := make([]string, 0, len(machines))
		labels := make(map[string]string, len(machines))
		for _, m := range machines {
			ids = append(ids, m.ID)
			st := locales.ProjectBrowseOffline()
			if m.Online {
				st = locales.ProjectBrowseOnline()
			}
			labels[m.ID] = m.Name + " · " + st
		}
		curMachine := ui.NewSignal(p.machineID)
		var activeProj protocol.Project
		hasProj := false
		if p.activeProject != nil {
			activeProj, hasProj = p.activeProject()
		}

		ui.Column().Key("scope-header").Style(
			s.Padding(6, 8, 6, 8), s.Gap(6), s.NoShrink(true), s.Background(theme.Chrome),
		).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(icon.Machine).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					widget.Choose(curMachine, ids, func(id string) string { return labels[id] }, func(id string) {
						if id == "" || id == p.machineID {
							return
						}
						targetRoot := "~"
						for _, pr := range p.rem.Projects() {
							if pr.MachineID == id {
								targetRoot = cleanRemotePath(pr.Path)
								break
							}
						}
						p.setScope(id, targetRoot, true)
					})
				})
			})

			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				if hasProj && activeProj.MachineID != "" {
					projRoot := cleanRemotePath(activeProj.Path)
					active := p.machineID == activeProj.MachineID && p.root == projRoot
					scopeChip("scope-proj", locales.FilesProjectRoot(), active, func() {
						p.setScope(activeProj.MachineID, projRoot, false)
					})
				}
				scopeChip("scope-home", "~", p.root == "~", func() {
					if p.machineID != "" {
						p.setScope(p.machineID, "~", true)
					}
				})
				scopeChip("scope-root", "/", p.root == "/", func() {
					if p.machineID != "" {
						p.setScope(p.machineID, "/", true)
					}
				})
				ui.Text(p.root).Tooltip(p.root).Style(
					s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextMuted),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0), s.Padding(0, 2),
				)
				if showUp && p.root != "/" && p.root != "~" && p.root != "" {
					upBtn := widget.IconButton(icon.ArrowDown, locales.ProjectBrowseUp(), func() {
						if p.machineID != "" {
							p.setScope(p.machineID, parentRemotePath(p.root), true)
						}
					})
					upBtn.Style(s.Rotate(180))
				}
			})
		})
		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
	})
}

func scopeChip(key, label string, active bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Style(
		s.Height(22), s.Padding(0, 7), s.Radius(5), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active {
				return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
			}
			return s.Of(s.Background(pal.Panel), s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Text(label).Style(s.Font("monospace"), theme.FontSize(11), s.FontWeight(500), s.SingleLine(true))
	}).OnClick(onClick)
}

func (p *Page) explorerToolbar(remRev *ui.Signal[uint64]) {
	ui.Row().Key("explorer-toolbar").Style(
		s.Height(30), s.Padding(0, 6, 0, 10), s.Gap(2), s.Align(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Text(func() string {
			_ = p.rev.Get()
			_ = remRev.Get()
			if p.root == "" {
				return locales.PanelFiles()
			}
			return baseRemoteName(p.root)
		}).Tooltip(func() string {
			_ = p.rev.Get()
			return p.root
		}).Style(
			theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)

		filterBtn := widget.IconButton(icon.Search, locales.FilesFilterPlaceholder(), func() {
			next := !p.filterOpen.Peek()
			p.filterOpen.Set(next)
			if !next {
				p.filterQuery.Set("")
			}
		})
		filterBtn.Style(s.Dynamic(func() s.Attr {
			pal := theme.For()
			if p.filterOpen.Get() || p.filterQuery.Get() != "" {
				return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
			}
			return s.TextColor(pal.TextMuted)
		}))

		widget.IconButton(icon.CollapseAll, locales.FilesCollapseAll(), p.collapseAll)

		miniToggle("compact-toggle", "a/b", locales.FilesCompactFolders(), p.compactFolders.Get, func() {
			p.compactFolders.Set(!p.compactFolders.Peek())
		})
		miniToggle("hidden-toggle", ".*", func() string {
			if p.showHidden.Get() {
				return locales.ProjectFilesHideHidden()
			}
			return locales.ProjectFilesShowHidden()
		}, p.showHidden.Get, func() {
			p.showHidden.Set(!p.showHidden.Peek())
		})

		widget.IconButton(icon.Reload, locales.Refresh(), p.refreshExplorer)
	})
}

func miniToggle[V ui.StringValue](key, label string, tip V, active func() bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(tip).Tooltip(tip).Style(
		s.Height(22), s.Padding(0, 5), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			if active() {
				return s.Of(s.Background(pal.ActiveTab), s.TextColor(pal.Text))
			}
			return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
		}),
	).Children(func() {
		ui.Text(label).Style(s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(500), s.SingleLine(true))
	}).OnClick(onClick)
}

func subtleIconButton[L ui.StringValue](key string, svg *ui.SVG, label L, onClick func()) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Tooltip(label).Style(
		s.Width(22), s.Height(22), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.TextColor(pal.TextFaint),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(func() {
		ui.Icon(svg).Style(s.Width(13), s.Height(13))
	})
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b
}

func (p *Page) noticeStrip(msg string) {
	ui.Row().Style(
		s.Padding(6, 10), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			return s.Background(theme.For().Attention.Alpha(0.12))
		}),
	).Children(func() {
		ui.Text(msg).Style(theme.FontSize(11.5), s.TextColor(theme.Attention), s.Grow(1), s.MinWidth(0))
	})
}

const (
	fsIndentW = 14
	fsTrunkX  = 7.0
)

func (p *Page) treeRowView(row treeRow) {
	machineID := p.machineID
	ui.Row().Key(row.key).Style(s.Align(s.Stretch), s.MinHeight(26), s.NoShrink(true)).Children(func() {
		for idx, cont := range row.guides {
			fsTreeTrunk(cont, idx)
		}
		if row.depth > 0 {
			fsTreeBranch(row.isLast)
		}

		switch row.kind {
		case treeRowDir:
			dirPath := row.path
			btn := ui.ButtonBase().Key("btn-" + dirPath).Label(row.name).Tooltip(dirPath).Style(
				s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 6, 0, 4), s.Gap(5), s.Radius(5), s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					return s.Hover(s.Background(theme.For().RowHover))
				}),
			).Children(func() {
				chev := ui.Icon(icon.Chevron).Style(s.Width(10), s.Height(10), s.TextColor(theme.TextFaint), s.NoShrink(true))
				if row.expanded {
					chev.Style(s.Rotate(90))
				}
				ui.Icon(icon.Folder).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
				ui.Text(row.name).Style(
					s.Font("monospace"), theme.FontSize(12), s.FontWeight(500), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				if row.loading {
					widget.StatusIcon("running", false, 10)
				} else if row.gitDirty {
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(theme.Attention))
				}
			})
			btn.OnClick(func() { p.toggleDir(machineID, dirPath) })

		case treeRowFile:
			filePath := row.path
			btn := ui.ButtonBase().Key("btn-" + filePath).Label(row.name).Tooltip(filePath).Style(
				s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 6, 0, 19), s.Gap(5), s.Radius(5), s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					return s.Hover(s.Background(theme.For().RowHover))
				}),
			).Children(func() {
				ui.Icon(icon.Doc).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
				ui.Text(row.name).Style(
					s.Font("monospace"), theme.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
					s.Dynamic(func() s.Attr {
						if row.gitStatus != "" {
							return s.TextColor(gitStatusColor(theme.For(), row.gitStatus))
						}
						return s.TextColor(theme.For().Text)
					}),
				)
				if row.gitStatus != "" {
					ui.Text(gitStatusLabel(row.gitStatus)).Style(
						s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(600), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							return s.TextColor(gitStatusColor(theme.For(), row.gitStatus))
						}),
					)
				} else {
					ui.Text(formatBytes(row.size)).Style(
						theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
			})
			btn.OnClick(func() { p.openFile(machineID, filePath) })
			if p.openPanel != nil {
				subtleIconButton("panel-"+filePath, icon.Panel, locales.FilesOpenOnRight(), func() {
					p.openFileInPanel(machineID, filePath)
				})
			}

		case treeRowLoading:
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(26), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
				widget.StatusIcon("running", false, 10)
				ui.Text(locales.ProjectFilesLoading()).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted))
			})

		case treeRowError:
			dirPath := row.parentPath
			msg := row.errMsg
			if msg == "" {
				msg = locales.ProjectFilesNotFound()
			}
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(3, 6), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(msg).Style(theme.FontSize(11.5), s.TextColor(theme.Attention), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				widget.Button(locales.FilesRetry(), widget.PlainButton, false, func() {
					p.loadDir(machineID, dirPath, false)
				})
			})

		case treeRowLoadMore:
			dirPath := row.parentPath
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(2, 6), s.Align(s.Center)).Children(func() {
				widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, row.loading, func() {
					p.loadDir(machineID, dirPath, true)
				})
			})

		case treeRowEmpty:
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 10), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ProjectFilesEmpty()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
			})
		}
	})
}

func fsGuideColor(pal *theme.Palette) s.Color {
	if pal.Dark {
		return pal.TextFaint.Alpha(0.32)
	}
	return pal.TextFaint.Alpha(0.28)
}

func snapPx(v float32) float32 {
	return float32(math.Floor(float64(v))) + 0.5
}

func fsTreeTrunk(draw bool, _ int) {
	box := ui.Box().PassThrough(true).Style(s.Width(fsIndentW), s.NoShrink(true))
	if !draw {
		return
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := fsGuideColor(theme.Peek(p.Theme()))
		x := snapPx(r.X + fsTrunkX)
		p.Line(x, r.Y, x, r.Y+r.H, 1, col)
	})
}

func fsTreeBranch(isLast bool) {
	box := ui.Box().PassThrough(true).Style(s.Width(fsIndentW), s.NoShrink(true))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		col := fsGuideColor(theme.Peek(p.Theme()))
		x := snapPx(r.X + fsTrunkX)
		cy := snapPx(r.Y + r.H/2)
		if isLast {
			p.Line(x, r.Y, x, cy+0.5, 1, col)
		} else {
			p.Line(x, r.Y, x, r.Y+r.H, 1, col)
		}
		p.Line(x, cy, r.X+r.W-2, cy, 1, col)
	})
}

func gitStatusColor(pal *theme.Palette, code string) s.Color {
	switch strings.ToUpper(code) {
	case "A", "?":
		return pal.Success
	case "D", "U":
		return pal.Danger
	case "R", "C":
		return pal.Accent
	case "M":
		return pal.Attention
	default:
		return pal.TextMuted
	}
}
