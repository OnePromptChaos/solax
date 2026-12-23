package files

import (
	"fmt"
	"path"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (p *Page) ChangesView(r *ui.Route) {
	r.Title(locales.PanelChanges())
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

	ui.Column().Key("git-changes").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		p.scopeHeader(remRev, false)

		ui.Dynamic(func() {
			_ = remRev.Get()
			_ = p.rev.Get()
			if p.machineID == "" || p.root == "" {
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.ProjectBrowseNoMachines()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
				})
				return
			}
			machineID, root := p.machineID, p.root
			st := p.gitCache[dirKey{machineID: machineID, path: root}]

			// Branch & action toolbar.
			ui.Row().Key("git-toolbar").Style(
				s.Height(32), s.Padding(0, 6, 0, 10), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Icon(icon.GitBranch).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
				branch := st.result.Branch
				if branch == "" {
					branch = locales.PanelChanges()
				}
				ui.Text(branch).Tooltip(st.result.Root).Style(
					s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				if st.result.Ahead > 0 || st.result.Behind > 0 {
					ui.Text(fmt.Sprintf("↑%d ↓%d", st.result.Ahead, st.result.Behind)).Style(
						s.Font("monospace"), theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
				ui.Spacer()
				if st.result.IsRepo && len(st.result.Changes) > 0 {
					repoRoot := st.result.Root
					if repoRoot == "" {
						repoRoot = root
					}
					widget.Button(locales.GitViewAllDiff(), widget.PlainButton, false, func() {
						p.openDiff(machineID, repoRoot, "", false)
					})
				}
				widget.IconButton(icon.Reload, locales.Refresh(), func() { p.loadGitStatus(machineID, root) })
			})

			if st.status == statusOffline && st.loaded {
				p.noticeStrip(locales.ProjectFilesOfflineCache())
			}
			if st.result.Truncated {
				p.noticeStrip(locales.GitStatusTruncated())
			}
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))

			if st.loading && !st.loaded {
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					widget.StatusIcon("running", false, 14)
					ui.Text(locales.GitLoading()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
				})
				return
			}
			if !st.loaded && st.status != statusReady && st.status != statusLoading {
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					ui.Text(st.errText).Style(theme.FontSize(12.5), s.TextColor(theme.Attention))
					widget.Button(locales.FilesRetry(), widget.PlainButton, false, func() { p.loadGitStatus(machineID, root) })
				})
				return
			}
			if !st.result.IsRepo {
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.GitNotRepoTitle()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text))
					ui.Text(locales.GitNotRepoDetail()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.TextAlign(s.Center))
				})
				return
			}

			var staged, working []protocol.GitFileChange
			for _, ch := range st.result.Changes {
				if ch.Staged {
					staged = append(staged, ch)
				} else {
					working = append(working, ch)
				}
			}
			if len(staged) == 0 && len(working) == 0 {
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.GitCleanTitle()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text))
					ui.Text(locales.GitCleanDetail()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.TextAlign(s.Center))
				})
				return
			}

			repoRoot := st.result.Root
			if repoRoot == "" {
				repoRoot = root
			}

			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(6, 6, 12, 6)).Children(func() {
				if len(staged) > 0 {
					p.changeSection("staged", locales.GitStagedChanges(), machineID, repoRoot, staged)
				}
				if len(working) > 0 {
					p.changeSection("working", locales.GitWorkingChanges(), machineID, repoRoot, working)
				}
			})
		})
	})
}

func (p *Page) changeSection(key, title, machineID, repoRoot string, items []protocol.GitFileChange) {
	ui.Column().Key("sec-" + key).Style(s.Gap(1), s.Padding(0, 0, 10, 0)).Children(func() {
		ui.Row().Style(s.Height(24), s.Padding(0, 6), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextMuted))
			ui.Text(fmt.Sprintf("%d", len(items))).Style(
				theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
			)
		})
		for _, ch := range items {
			p.changeRow(machineID, repoRoot, ch)
		}
	})
}

func (p *Page) changeRow(machineID, repoRoot string, ch protocol.GitFileChange) {
	base := path.Base(ch.Path)
	dir := path.Dir(ch.Path)
	if dir == "." {
		dir = ""
	}
	rowKey := ch.Path
	if ch.Staged {
		rowKey = "s:" + rowKey
	}
	ui.Row().Key("chg-"+rowKey).Style(s.Height(28), s.Gap(2), s.Align(s.Center)).Children(func() {
		btn := ui.ButtonBase().Key("open-diff-"+rowKey).Label(ch.Path).Tooltip(ch.Path).Style(
			s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0, 6), s.Gap(6), s.Radius(6), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				return s.Hover(s.Background(theme.For().RowHover))
			}),
		).Children(func() {
			ui.Text(gitStatusLabel(ch.Status)).Style(
				s.Font("monospace"), theme.FontSize(11), s.FontWeight(700), s.Width(14), s.TextAlign(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(gitStatusColor(theme.For(), ch.Status))
				}),
			)
			ui.Text(base).Style(
				s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			if dir != "" {
				ui.Text(dir).Style(
					s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
			} else {
				ui.Spacer()
			}
			if ch.Binary {
				ui.Text("bin").Style(s.Font("monospace"), theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.NoShrink(true))
			} else {
				if ch.Additions > 0 {
					ui.Text(fmt.Sprintf("+%d", ch.Additions)).Style(
						s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.Success), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
				if ch.Deletions > 0 {
					ui.Text(fmt.Sprintf("-%d", ch.Deletions)).Style(
						s.Font("monospace"), theme.FontSize(10.5), s.FontWeight(500), s.TextColor(theme.Danger), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
			}
		})
		btn.OnClick(func() {
			p.openDiff(machineID, repoRoot, ch.Path, ch.Staged)
		})

		if ch.Status != "D" {
			absPath := joinRemotePath(repoRoot, ch.Path)
			widget.IconButton(icon.Doc, locales.FilesOpenFile(), func() {
				p.openFile(machineID, absPath)
			})
			if p.openPanel != nil {
				subtleIconButton("panel-"+rowKey, icon.Panel, locales.FilesOpenOnRight(), func() {
					p.openFileInPanel(machineID, absPath)
				})
			}
		}
	})
}
