package files

import (
	"fmt"
	"path"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type changesBodyKind uint8

const (
	chgNoMachine changesBodyKind = iota
	chgLoading
	chgError
	chgNotRepo
	chgClean
	chgList
)

type changesHeaderSnap struct {
	hasScope    bool
	machineID   string
	root        string
	repoRoot    string
	branch      string
	ahead       int
	behind      int
	isRepo      bool
	changeCount int
	offline     bool
	truncated   bool
}

type changeListRow struct {
	key       string
	isSection bool
	title     string
	count     int
	machineID string
	repoRoot  string
	change    protocol.GitFileChange
}

func (p *Page) ChangesView(r *ui.Route) {
	r.Title(locales.PanelChanges())
	remRev := widget.Track(p.rem)
	c := ui.Current()

	scopeWatch := p.scopeWatchMemo(remRev, r)
	ui.Watch(scopeWatch.Get, func(req, _ scopeWatchSnap) {
		c.Post(func() { p.resolveScope(req.routeMachine, req.routeRoot) })
	})

	headerSnap := ui.NewMemo(func() changesHeaderSnap {
		_ = p.rev.Get()
		if p.machineID == "" || p.root == "" {
			return changesHeaderSnap{}
		}
		st := p.gitCache[dirKey{machineID: p.machineID, path: p.root}]
		repoRoot := st.result.Root
		if repoRoot == "" {
			repoRoot = p.root
		}
		return changesHeaderSnap{
			hasScope:    true,
			machineID:   p.machineID,
			root:        p.root,
			repoRoot:    repoRoot,
			branch:      st.result.Branch,
			ahead:       st.result.Ahead,
			behind:      st.result.Behind,
			isRepo:      st.result.IsRepo,
			changeCount: len(st.result.Changes),
			offline:     st.status == statusOffline && st.loaded,
			truncated:   st.result.Truncated,
		}
	})

	bodyKind := ui.NewMemo(func() changesBodyKind {
		_ = p.rev.Get()
		if p.machineID == "" || p.root == "" {
			return chgNoMachine
		}
		st := p.gitCache[dirKey{machineID: p.machineID, path: p.root}]
		if st.loading && !st.loaded {
			return chgLoading
		}
		if !st.loaded && st.status != statusReady && st.status != statusLoading {
			return chgError
		}
		if !st.result.IsRepo {
			return chgNotRepo
		}
		if len(st.result.Changes) == 0 {
			return chgClean
		}
		return chgList
	})

	changeRows := ui.NewMemoFunc(func() []changeListRow {
		_ = p.rev.Get()
		if p.machineID == "" || p.root == "" {
			return nil
		}
		machineID, root := p.machineID, p.root
		st := p.gitCache[dirKey{machineID: machineID, path: root}]
		if !st.result.IsRepo || len(st.result.Changes) == 0 {
			return nil
		}
		repoRoot := st.result.Root
		if repoRoot == "" {
			repoRoot = root
		}
		var staged, working []protocol.GitFileChange
		for _, ch := range st.result.Changes {
			if ch.Staged {
				staged = append(staged, ch)
			} else {
				working = append(working, ch)
			}
		}
		rows := make([]changeListRow, 0, len(staged)+len(working)+2)
		prefix := machineID + "\x00" + repoRoot + "\x00"
		if len(staged) > 0 {
			rows = append(rows, changeListRow{
				key: prefix + "sec:staged", isSection: true, title: locales.GitStagedChanges(), count: len(staged),
			})
			for _, ch := range staged {
				rows = append(rows, changeListRow{
					key: prefix + "s:" + ch.Path, machineID: machineID, repoRoot: repoRoot, change: ch,
				})
			}
		}
		if len(working) > 0 {
			rows = append(rows, changeListRow{
				key: prefix + "sec:working", isSection: true, title: locales.GitWorkingChanges(), count: len(working),
			})
			for _, ch := range working {
				rows = append(rows, changeListRow{
					key: prefix + "w:" + ch.Path, machineID: machineID, repoRoot: repoRoot, change: ch,
				})
			}
		}
		return rows
	}, slices.Equal)

	ui.Column().Key("git-changes").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
		p.scopeHeader(remRev, false)

		ui.Dynamic(func() {
			snap := headerSnap.Get()
			if !snap.hasScope {
				return
			}
			// Branch & action toolbar.
			ui.Row().Key("git-toolbar").Style(
				s.Height(32), s.Padding(0, 6, 0, 10), s.Gap(6), s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Icon(icon.GitBranch).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
				branch := snap.branch
				if branch == "" {
					branch = locales.PanelChanges()
				}
				ui.Text(branch).Tooltip(snap.repoRoot).Style(
					s.Font("monospace"), theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.Text),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				if snap.ahead > 0 || snap.behind > 0 {
					ui.Text(fmt.Sprintf("↑%d ↓%d", snap.ahead, snap.behind)).Style(
						s.Font("monospace"), theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"), s.NoShrink(true),
					)
				}
				ui.Spacer()
				if snap.isRepo && snap.changeCount > 0 {
					widget.Button(locales.GitViewAllDiff(), widget.PlainButton, false, func() {
						p.openDiff(snap.machineID, snap.repoRoot, "", false)
					})
				}
				widget.IconButton(icon.Reload, locales.Refresh(), func() { p.loadGitStatus(snap.machineID, snap.root) })
			})

			if snap.offline {
				p.noticeStrip(locales.ProjectFilesOfflineCache())
			}
			if snap.truncated {
				p.noticeStrip(locales.GitStatusTruncated())
			}
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
		})

		ui.DynamicOn(bodyKind.Get, func(kind changesBodyKind) {
			switch kind {
			case chgNoMachine:
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.ProjectBrowseNoMachines()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
				})
			case chgLoading:
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					widget.StatusIcon("running", false, 14)
					ui.Text(locales.GitLoading()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
				})
			case chgError:
				ui.Dynamic(func() {
					_ = p.rev.Get()
					machineID, root := p.machineID, p.root
					st := p.gitCache[dirKey{machineID: machineID, path: root}]
					ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
						ui.Text(st.errText).Style(theme.FontSize(12.5), s.TextColor(theme.Attention))
						widget.Button(locales.FilesRetry(), widget.PlainButton, false, func() { p.loadGitStatus(machineID, root) })
					})
				})
			case chgNotRepo:
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.GitNotRepoTitle()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text))
					ui.Text(locales.GitNotRepoDetail()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.TextAlign(s.Center))
				})
			case chgClean:
				ui.Column().Style(s.Grow(1), s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Icon(icon.GitBranch).Style(s.Width(22), s.Height(22), s.TextColor(theme.TextFaint))
					ui.Text(locales.GitCleanTitle()).Style(theme.FontSize(13), s.FontWeight(600), s.TextColor(theme.Text))
					ui.Text(locales.GitCleanDetail()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.TextAlign(s.Center))
				})
			case chgList:
				ui.List(changeRows, func(row changeListRow) string { return row.key }, func(row changeListRow, _ ui.ListRow) {
					if row.isSection {
						ui.Row().Key(row.key).Style(s.Height(26), s.Padding(4, 6, 0, 6), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(row.title).Style(theme.FontSize(11.5), s.FontWeight(600), s.TextColor(theme.TextMuted))
							ui.Text(fmt.Sprintf("%d", row.count)).Style(
								theme.FontSize(11), s.TextColor(theme.TextFaint), s.FontFeatures("tnum"),
							)
						})
						return
					}
					p.changeRow(row.key, row.machineID, row.repoRoot, row.change)
				}).Style(s.Grow(1), s.MinHeight(0), s.Padding(4, 6, 12, 6))
			}
		})
	})
}

func (p *Page) changeRow(rowKey, machineID, repoRoot string, ch protocol.GitFileChange) {
	base := path.Base(ch.Path)
	dir := path.Dir(ch.Path)
	if dir == "." {
		dir = ""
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
