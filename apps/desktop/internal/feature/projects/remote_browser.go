package projects

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/local"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	recentFoldersSection = "project_recent_folders"
	recentFolderLimit    = 3
	browserPageSize      = 50
)

type recentFolders struct {
	Machines map[string][]string `json:"machines,omitempty"`
}

func readRecentFolders(store *local.Store) recentFolders {
	if store == nil {
		return recentFolders{Machines: map[string][]string{}}
	}
	var saved recentFolders
	if !store.ReadProfile(recentFoldersSection, &saved) || saved.Machines == nil {
		saved.Machines = map[string][]string{}
	}
	for id, paths := range saved.Machines {
		saved.Machines[id] = recentPathList(paths)
	}
	return saved
}

func recentPathList(paths []string) []string {
	out := make([]string, 0, min(len(paths), recentFolderLimit))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" || slices.Contains(out, path) {
			continue
		}
		out = append(out, path)
		if len(out) == recentFolderLimit {
			break
		}
	}
	return out
}

func rememberRecentFolder(saved *recentFolders, machineID, path string) {
	if saved == nil || machineID == "" {
		return
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	if saved.Machines == nil {
		saved.Machines = map[string][]string{}
	}
	paths := append([]string{path}, saved.Machines[machineID]...)
	saved.Machines[machineID] = recentPathList(paths)
}

func writeRecentFolders(store *local.Store, saved recentFolders) {
	if store != nil {
		store.WriteProfile(recentFoldersSection, saved)
	}
}

type browserStatus string

const (
	browserReady    browserStatus = "ready"
	browserLoading  browserStatus = "loading"
	browserSlow     browserStatus = "slow"
	browserOffline  browserStatus = "offline"
	browserPending  browserStatus = "pending"
	browserDenied   browserStatus = "permission_denied"
	browserNotFound browserStatus = "not_found"
)

type directoryCache struct {
	entries  []protocol.DirectoryEntry
	hasMore  bool
	complete bool
}

func filterHiddenDirectories(entries []protocol.DirectoryEntry, showHidden bool) []protocol.DirectoryEntry {
	out := make([]protocol.DirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDirectory || (!showHidden && strings.HasPrefix(entry.Name, ".")) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func nextDirectoryOffset(offset, count int) int {
	if offset < 0 {
		offset = 0
	}
	if count < 0 {
		count = 0
	}
	return offset + count
}

func mapBrowserError(err error) browserStatus {
	if err == nil {
		return browserReady
	}
	var httpErr *client.Error
	if errors.As(err, &httpErr) {
		switch httpErr.Status {
		case 400, 404:
			return browserNotFound
		case 403:
			return browserDenied
		case 503:
			return browserOffline
		}
	}
	if errors.Is(err, remote.ErrNoClient) || errors.Is(err, context.Canceled) {
		return browserOffline
	}
	return browserOffline
}

func browserPath(machine protocol.Machine, path string) string {
	_ = machine
	path = strings.TrimSpace(path)
	if path == "" {
		return "~"
	}
	if path == "~/" {
		return "~"
	}
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	return path
}

func browserVisiblePath(machine protocol.Machine, path string) string {
	_ = machine
	path = browserPath(machine, path)
	return path
}

type folderBrowser struct {
	rem   *remote.State
	store *local.Store

	open     *ui.Signal[bool]
	machine  *ui.Signal[string]
	cwd      *ui.Signal[string]
	selected *ui.Signal[string]
	hidden   *ui.Signal[bool]
	status   *ui.Signal[browserStatus]
	entries  *ui.Signal[[]protocol.DirectoryEntry]
	hasMore  *ui.Signal[bool]
	loading  *ui.Signal[bool]
	cursor   *ui.Signal[int]
	redraw   *ui.Signal[int]

	cache    map[string]directoryCache
	history  []string
	future   []string
	recent   recentFolders
	request  uint64
	slow     func()
	ctx      *ui.Context
	onUse    func(string)
	onChange func(string)
}

func newFolderBrowser(rem *remote.State, store *local.Store) *folderBrowser {
	return &folderBrowser{
		rem:      rem,
		store:    store,
		open:     ui.NewSignal(false),
		machine:  ui.NewSignal(""),
		cwd:      ui.NewSignal(""),
		selected: ui.NewSignal(""),
		hidden:   ui.NewSignal(false),
		status:   ui.NewSignal(browserReady),
		entries:  ui.NewSignalFunc([]protocol.DirectoryEntry(nil), slices.Equal),
		hasMore:  ui.NewSignal(false),
		loading:  ui.NewSignal(false),
		cursor:   ui.NewSignal(-1),
		redraw:   ui.NewSignal(0),
		cache:    map[string]directoryCache{},
		recent:   readRecentFolders(store),
	}
}

func (b *folderBrowser) touch() { b.redraw.Update(func(n int) int { return n + 1 }) }

func (b *folderBrowser) machineValue() protocol.Machine {
	for _, machine := range b.rem.Machines() {
		if machine.ID == b.machine.Peek() {
			return machine
		}
	}
	return protocol.Machine{}
}

func (b *folderBrowser) Open(machineID, path string, onUse func(string)) {
	machine := protocol.Machine{}
	for _, candidate := range b.rem.Machines() {
		if candidate.ID == machineID {
			machine = candidate
			break
		}
	}
	if machine.ID == "" {
		return
	}
	b.onUse = onUse
	b.openTarget(machine.ID, path)
	b.open.Set(true)
}

func (b *folderBrowser) openTarget(machineID, path string) {
	machine := protocol.Machine{}
	for _, candidate := range b.rem.Machines() {
		if candidate.ID == machineID {
			machine = candidate
			break
		}
	}
	if machine.ID == "" {
		b.stopLoading()
		b.machine.Set("")
		b.cwd.Set("")
		b.selected.Set("")
		b.entries.Set(nil)
		b.hasMore.Set(false)
		b.touch()
		return
	}
	path = browserPath(machine, path)
	b.machine.Set(machine.ID)
	b.cwd.Set(path)
	b.selected.Set("")
	b.hidden.Set(false)
	b.cursor.Set(-1)
	b.history = nil
	b.future = nil
	b.recent = readRecentFolders(b.store)
	b.load(false)
}

func (b *folderBrowser) stopLoading() {
	b.request++
	if b.slow != nil {
		b.slow()
		b.slow = nil
	}
	b.loading.Set(false)
}

func (b *folderBrowser) close() {
	b.stopLoading()
	b.open.Set(false)
}

func (b *folderBrowser) effectivePath() string {
	if p := b.selected.Peek(); p != "" {
		return p
	}
	return b.cwd.Peek()
}

func (b *folderBrowser) notifyChange() {
	if b.onChange != nil {
		b.onChange(b.effectivePath())
	}
}

func (b *folderBrowser) remember(machineID, path string) {
	visible := browserVisiblePath(protocol.Machine{ID: machineID}, path)
	rememberRecentFolder(&b.recent, machineID, visible)
	writeRecentFolders(b.store, b.recent)
}

func (b *folderBrowser) machineChanged(id string) {
	if id == "" || id == b.machine.Peek() {
		return
	}
	machine := protocol.Machine{}
	for _, candidate := range b.rem.Machines() {
		if candidate.ID == id {
			machine = candidate
			break
		}
	}
	if machine.ID == "" {
		return
	}
	b.machine.Set(id)
	b.cwd.Set("~")
	b.selected.Set("")
	b.history = nil
	b.future = nil
	b.cursor.Set(-1)
	b.load(false)
	b.notifyChange()
}

func (b *folderBrowser) key() string { return b.machine.Peek() + "\x00" + b.cwd.Peek() }

func (b *folderBrowser) cachedVisible() []protocol.DirectoryEntry {
	return filterHiddenDirectories(b.cache[b.key()].entries, b.hidden.Peek())
}

func (b *folderBrowser) load(more bool) {
	machine := b.machineValue()
	if machine.ID == "" {
		return
	}
	if machine.State != protocol.MachineApproved {
		b.status.Set(browserPending)
		b.loading.Set(false)
		b.entries.Set(b.cachedVisible())
		b.touch()
		return
	}
	key := b.key()
	cached := b.cache[key]
	if !machine.Online {
		b.status.Set(browserOffline)
		b.loading.Set(false)
		b.entries.Set(filterHiddenDirectories(cached.entries, b.hidden.Peek()))
		b.hasMore.Set(cached.hasMore)
		b.touch()
		return
	}
	b.request++
	request := b.request
	if !more {
		b.status.Set(browserLoading)
		b.loading.Set(true)
		b.entries.Set(nil)
		b.hasMore.Set(false)
	} else {
		b.loading.Set(true)
	}
	b.touch()
	if b.slow != nil {
		b.slow()
		b.slow = nil
	}
	b.armSlowTimer(request)
	offset := 0
	if more {
		offset = nextDirectoryOffset(0, len(cached.entries))
	}
	b.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		list, err := c.MachineDirectories(ctx, machine.ID, protocol.DirectoryRequest{Path: b.cwd.Peek(), Limit: browserPageSize, Offset: offset})
		return func() {
			if request != b.request {
				return
			}
			if b.slow != nil {
				b.slow()
				b.slow = nil
			}
			if more {
				cached.entries = append(cached.entries, list.Entries...)
			} else {
				cached.entries = slices.Clone(list.Entries)
			}
			cached.hasMore = list.HasMore
			cached.complete = !list.HasMore
			b.cache[key] = cached
			b.entries.Set(filterHiddenDirectories(cached.entries, b.hidden.Peek()))
			b.hasMore.Set(cached.hasMore)
			b.status.Set(browserReady)
			b.loading.Set(false)
			b.cursor.Set(-1)
			b.touch()
		}, err
	}, func(err error) {
		if request != b.request {
			return
		}
		if b.slow != nil {
			b.slow()
			b.slow = nil
		}
		b.loading.Set(false)
		b.status.Set(mapBrowserError(err))
		b.entries.Set(filterHiddenDirectories(cached.entries, b.hidden.Peek()))
		b.hasMore.Set(cached.hasMore)
		b.touch()
	})
}

func (b *folderBrowser) armSlowTimer(request uint64) {
	if b.ctx == nil || b.slow != nil || !b.loading.Peek() {
		return
	}
	b.slow = b.ctx.After(3*time.Second, func() {
		if request == b.request && b.loading.Peek() {
			b.status.Set(browserSlow)
			b.touch()
		}
	})
}

func (b *folderBrowser) setHidden(show bool) {
	b.hidden.Set(show)
	b.entries.Set(b.cachedVisible())
	b.cursor.Set(-1)
	b.touch()
}

func (b *folderBrowser) navigate(path string) {
	machine := b.machineValue()
	path = browserPath(machine, path)
	if path == b.cwd.Peek() {
		if b.selected.Peek() != "" {
			b.selected.Set("")
			b.cursor.Set(-1)
			b.touch()
			b.notifyChange()
		}
		return
	}
	b.history = append(b.history, b.cwd.Peek())
	b.future = nil
	b.cwd.Set(path)
	b.selected.Set("")
	b.cursor.Set(-1)
	b.load(false)
	b.notifyChange()
}

func (b *folderBrowser) back() {
	if len(b.history) == 0 {
		return
	}
	current := b.cwd.Peek()
	path := b.history[len(b.history)-1]
	b.history = b.history[:len(b.history)-1]
	b.future = append(b.future, current)
	b.cwd.Set(path)
	b.selected.Set("")
	b.cursor.Set(-1)
	b.load(false)
	b.notifyChange()
}

func (b *folderBrowser) forward() {
	if len(b.future) == 0 {
		return
	}
	current := b.cwd.Peek()
	path := b.future[len(b.future)-1]
	b.future = b.future[:len(b.future)-1]
	b.history = append(b.history, current)
	b.cwd.Set(path)
	b.selected.Set("")
	b.cursor.Set(-1)
	b.load(false)
	b.notifyChange()
}

func parentPath(path string) string {
	path = strings.TrimRight(path, "/")
	if path == "" || path == "/" {
		return "/"
	}
	at := strings.LastIndexByte(path, '/')
	if at <= 0 {
		return "/"
	}
	return path[:at]
}

func (b *folderBrowser) up() {
	if b.cwd.Peek() == "/" || b.cwd.Peek() == "~" {
		return
	}
	b.navigate(parentPath(b.cwd.Peek()))
}

func (b *folderBrowser) choose(index int) {
	entries := filterHiddenDirectories(b.entries.Peek(), b.hidden.Peek())
	if index < 0 || index >= len(entries) {
		return
	}
	b.cursor.Set(index)
	b.selected.Set(joinRemotePath(b.cwd.Peek(), entries[index].Name))
	b.touch()
	b.notifyChange()
}

func (b *folderBrowser) move(delta int) {
	entries := filterHiddenDirectories(b.entries.Peek(), b.hidden.Peek())
	if len(entries) == 0 {
		return
	}
	index := b.cursor.Peek() + delta
	index = min(max(index, 0), len(entries)-1)
	b.choose(index)
}

func (b *folderBrowser) enterSelection() {
	path := b.selected.Peek()
	if path == "" {
		return
	}
	b.navigate(path)
}

func (b *folderBrowser) use() {
	machine := b.machineValue()
	if machine.ID == "" || machine.State != protocol.MachineApproved || b.status.Peek() == browserDenied || b.status.Peek() == browserPending {
		return
	}
	path := b.selected.Peek()
	if path == "" {
		path = b.cwd.Peek()
	}
	visible := browserVisiblePath(machine, path)
	rememberRecentFolder(&b.recent, machine.ID, visible)
	writeRecentFolders(b.store, b.recent)
	b.open.Set(false)
	if b.onUse != nil {
		b.onUse(visible)
	}
}

func joinRemotePath(parent, name string) string {
	if parent == "/" {
		return "/" + name
	}
	return strings.TrimRight(parent, "/") + "/" + name
}

func (b *folderBrowser) place(path string) {
	b.navigate(path)
}

type browserBodyOpts struct {
	approvedOnly bool
	listHeight   func() float32
	onNoMachines func()
}

func (b *folderBrowser) renderBody(rev *ui.Signal[uint64], opts browserBodyOpts) bool {
	if rev != nil {
		_ = rev.Get()
	}
	_ = b.redraw.Get()
	machines := b.rem.Machines()
	ids := make([]string, 0, len(machines))
	labels := map[string]string{}
	for _, machine := range machines {
		if opts.approvedOnly {
			if machine.State != protocol.MachineApproved {
				continue
			}
		} else if machine.State != protocol.MachineApproved && machine.State != protocol.MachinePending {
			continue
		}
		ids = append(ids, machine.ID)
		state := locales.ProjectBrowseOffline()
		if machine.State != protocol.MachineApproved {
			state = locales.ProjectBrowsePending()
		} else if machine.Online {
			state = locales.ProjectBrowseOnline()
		}
		labels[machine.ID] = machine.Name + " · " + state
	}
	if len(ids) == 0 {
		ui.Column().Style(s.Padding(20, 16), s.Gap(10), s.Align(s.Start)).Children(func() {
			ui.Text(locales.ProjectBrowseNoMachines()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted))
			if opts.onNoMachines != nil {
				opts.onNoMachines()
			}
		})
		return false
	}
	ui.Row().Style(s.Padding(12, 16, 8, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(locales.ProjectBrowseMachine()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.Width(64))
		ui.Box().Style(s.Width(300)).Children(func() {
			widget.Choose(b.machine, ids, func(id string) string { return labels[id] }, b.machineChanged)
		})
		machine := b.machineValue()
		if machine.State != protocol.MachineApproved {
			ui.Text(locales.ProjectBrowseApprovalRequired()).Style(theme.FontSize(12), s.TextColor(theme.For().Attention))
		} else if !machine.Online {
			ui.Text(locales.ProjectBrowseOffline()).Style(theme.FontSize(12), s.TextColor(theme.For().Attention))
		}
	})
	ui.Row().Style(s.Gap(10), s.Padding(0, 16, 10, 16), s.Align(s.Center)).Children(func() {
		ui.Text(locales.ProjectBrowsePlaces()).Style(theme.FontSize(12), s.FontWeight(600), s.TextColor(theme.TextMuted), s.Width(64))
		place := func(label, path string, svg *ui.SVG) {
			selected := path == b.cwd.Get()
			button := ui.ButtonBase().Label(label).Style(
				s.Height(28), s.Padding(0, 9), s.Gap(6), s.Radius(7), s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if selected {
						return s.Of(s.Background(pal.RowSelected), s.TextColor(pal.Text))
					}
					return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
				}),
			).Children(func() {
				ui.Icon(svg).Style(s.Width(14), s.Height(14))
				ui.Text(label).Style(theme.FontSize(12), s.SingleLine(true))
			})
			button.OnClick(func() { b.place(path) })
		}
		machine := b.machineValue()
		place(locales.ProjectBrowseHome(), "~", icon.Folder)
		place(locales.ProjectBrowseFileSystem(), "/", icon.Machine)
		for _, path := range b.recent.Machines[machine.ID] {
			place(locales.ProjectBrowseRecent(pathLeaf(path)), path, icon.Reload)
		}
	})
	ui.Row().Style(s.Padding(0, 16, 8, 16), s.Gap(6), s.Align(s.Center)).Children(func() {
		back := widget.IconButton(icon.ArrowLeft, locales.ProjectBrowseBack(), b.back)
		back.Disabled(len(b.history) == 0)
		forward := widget.IconButton(icon.ArrowRight, locales.ProjectBrowseForward(), b.forward)
		forward.Disabled(len(b.future) == 0)
		up := widget.IconButton(icon.ArrowDown, locales.ProjectBrowseUp(), b.up)
		up.Style(s.Rotate(180))
		up.Disabled(b.cwd.Peek() == "/" || b.cwd.Peek() == "~")
		ui.Icon(icon.Folder).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted))
		ui.Row().Style(s.Gap(2), s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Ellipsis("…")).Children(func() {
			for _, segment := range browserSegments(browserVisiblePath(b.machineValue(), b.cwd.Get())) {
				segment := segment
				if segment.label == "…" {
					ui.Text(segment.label).Style(s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.TextFaint), s.NoShrink(true))
					continue
				}
				button := ui.ButtonBase().Label(segment.label).Style(s.Height(24), s.Padding(0, 4), s.Radius(5), s.NoShrink(true), s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.TextColor(pal.TextMuted), s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)))
				})).Children(func() {
					ui.Text(segment.label).Style(s.Font("monospace"), theme.FontSize(12), s.SingleLine(true))
				})
				button.OnClick(func() { b.navigate(segment.path) })
			}
		})
		ui.Spacer()
		ui.ButtonBase().Label(locales.ProjectBrowseShowHidden()).Style(s.Height(26), s.Padding(0, 8), s.Radius(6), s.TextColor(theme.TextMuted)).Children(func() {
			ui.Text(func() string {
				if b.hidden.Get() {
					return locales.ProjectBrowseHideHidden()
				}
				return locales.ProjectBrowseShowHidden()
			}).Style(theme.FontSize(12))
		}).OnClick(func() { b.setHidden(!b.hidden.Peek()) })
		widget.IconButton(icon.Reload, locales.Refresh(), func() { b.load(false) })
	})
	ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
	status := b.status.Get()
	if status == browserOffline || status == browserSlow {
		msg := locales.ProjectBrowseOfflineCache()
		if status == browserSlow {
			msg = locales.ProjectBrowseStillLoading()
		}
		ui.Row().Style(s.Padding(8, 16), s.Gap(8), s.Background(theme.For().Attention.Alpha(0.1))).Children(func() {
			ui.Text(msg).Style(theme.FontSize(12), s.TextColor(theme.For().Attention))
		})
	}
	if status == browserPending || status == browserDenied || status == browserNotFound {
		message := locales.ProjectBrowseApprovalDetail()
		if status == browserDenied {
			message = locales.ProjectBrowseDenied()
		}
		if status == browserNotFound {
			message = locales.ProjectBrowseNotFound()
		}
		ui.Text(message).Style(theme.FontSize(12), s.TextColor(theme.For().Attention), s.Padding(10, 16))
	}
	scrollAttrs := []s.Attr{s.MinHeight(120), s.Padding(6, 16)}
	if opts.listHeight != nil {
		scrollAttrs = append(scrollAttrs, s.Height(func() s.Length { return s.Px(opts.listHeight()) }))
	} else {
		scrollAttrs = append(scrollAttrs, s.Height(300))
	}
	ui.ScrollView().Style(scrollAttrs...).Children(func() {
		entries := b.entries.Get()
		if b.loading.Get() && len(entries) == 0 {
			ui.Text(locales.ProjectBrowseLoading()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.Padding(16))
		} else if len(entries) == 0 && status == browserReady {
			ui.Text(locales.ProjectBrowseEmpty()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.Padding(16))
		} else {
			for i, entry := range entries {
				idx, entry := i, entry
				path := joinRemotePath(b.cwd.Peek(), entry.Name)
				ui.Row().Key(path).Style(
					s.Height(32), s.Radius(7), s.Align(s.Center), s.Padding(0, 4, 0, 0),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						if b.selected.Get() == path {
							return s.Background(pal.RowSelected)
						}
						return s.Hover(s.Background(pal.RowHover))
					}),
				).Children(func() {
					row := ui.ButtonBase().Key("pick-"+path).Label(entry.Name).Role(ui.RoleOption).AccessSelected(func() bool { return b.selected.Get() == path }).Style(
						s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(0, 6, 0, 10), s.Gap(8), s.Align(s.Center),
						s.Background(s.Transparent),
					).Children(func() {
						ui.Icon(icon.Folder).Style(s.Width(15), s.Height(15), s.TextColor(theme.TextMuted), s.NoShrink(true))
						ui.Text(entry.Name).Style(s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					})
					row.OnClick(func() { b.choose(idx) })
					row.OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind == ui.PointerPress && ev.Clicks >= 2 {
							b.choose(idx)
							b.enterSelection()
						}
					})
					openBtn := ui.ButtonBase().Key("open-"+path).Label(locales.ProjectBrowseOpen(entry.Name)).Tooltip(locales.ProjectBrowseOpen(entry.Name)).Style(
						s.Width(24), s.Height(24), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							return s.Of(s.TextColor(pal.TextFaint), s.Hover(s.Background(pal.Text.Alpha(0.08)), s.TextColor(pal.Text)))
						}),
					).Children(func() {
						ui.Icon(icon.Chevron).Style(s.Width(11), s.Height(11))
					})
					openBtn.OnClick(func() { b.navigate(path) })
				})
			}
			if b.hasMore.Get() {
				widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, b.loading.Get, func() { b.load(true) }).Style(s.Margin(0, 0, 0, 4))
			}
		}
	})
	return true
}

func (b *folderBrowser) View() {
	ui.DialogBase(b.open, func(backdrop, panel ui.Element) {
		b.ctx = ui.Current()
		ui.OnCleanup(func() { b.ctx = nil })
		rev := widget.Track(b.rem)

		backdrop.Style(s.Background(theme.Overlay))
		panel.Label(locales.ProjectBrowseTitle()).Style(
			s.Width(720), s.MaxHeight(700), s.Radius(16), s.Background(theme.Popover), s.Overflow(s.Clip), theme.Floating(),
		)
		ui.Row().Style(s.Height(48), s.Padding(0, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Folder).Style(s.Width(17), s.Height(17), s.TextColor(theme.TextMuted))
			ui.Text(locales.ProjectBrowseTitle()).Style(theme.FontSize(15), s.FontWeight(600), s.TextColor(theme.Text))
			ui.Spacer()
			widget.IconButton(icon.Close, locales.Cancel(), b.close)
		})
		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
		ui.Dynamic(func() {
			if !b.renderBody(rev, browserBodyOpts{}) {
				return
			}
			ui.Row().Style(s.Padding(8, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if b.selected.Get() != "" {
						return locales.ProjectBrowseSelected()
					}
					return locales.ProjectBrowseCurrent()
				}).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
				ui.Text(func() string {
					path := b.selected.Get()
					if path == "" {
						path = b.cwd.Get()
					}
					return browserVisiblePath(b.machineValue(), path)
				}).Style(s.Font("monospace"), theme.FontSize(12), s.TextColor(theme.Text), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			})
			ui.Row().Style(s.Padding(8, 16, 14, 16), s.Gap(8), s.Justify(s.End)).Children(func() {
				widget.Button(locales.Cancel(), widget.PlainButton, false, b.close)
				widget.Button(locales.ProjectBrowseUse(), widget.PrimaryButton, func() bool {
					switch b.status.Get() {
					case browserPending, browserDenied, browserNotFound, browserLoading, browserSlow:
						return true
					}
					return b.machineValue().State != protocol.MachineApproved
				}, b.use)
			})
		})
		ui.Shortcut(0, ui.KeyDown, func() { b.move(1) })
		ui.Shortcut(0, ui.KeyUp, func() { b.move(-1) })
		ui.Shortcut(0, ui.KeyRight, b.enterSelection)
		ui.Shortcut(0, ui.KeyLeft, b.back)
		ui.Shortcut(0, ui.KeyEnter, b.use)
		ui.Shortcut(ui.Cmd, ui.KeyEnter, b.use)
		ui.Shortcut(0, ui.KeyEscape, b.close)
	})
}

func pathLeaf(path string) string {
	path = strings.TrimRight(path, "/")
	if path == "" {
		return "/"
	}
	if at := strings.LastIndexByte(path, '/'); at >= 0 {
		return path[at+1:]
	}
	return path
}

type browserSegment struct {
	label string
	path  string
}

func browserSegments(path string) []browserSegment {
	path = browserPath(protocol.Machine{}, path)
	if path == "/" || path == "~" {
		return []browserSegment{{label: path, path: path}}
	}
	base := "/"
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if strings.HasPrefix(path, "~/") {
		base = "~"
		parts = strings.Split(strings.TrimPrefix(path, "~/"), "/")
	}
	out := []browserSegment{{label: base, path: base}}
	current := base
	for _, part := range parts {
		if part == "" {
			continue
		}
		current = joinRemotePath(current, part)
		out = append(out, browserSegment{label: part, path: current})
	}
	if len(out) > 5 {
		return append(append([]browserSegment{}, out[:1]...), append([]browserSegment{{label: "…"}}, out[len(out)-3:]...)...)
	}
	return out
}
