package projects

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type fileStatus string

const (
	fileReady    fileStatus = "ready"
	fileLoading  fileStatus = "loading"
	fileSlow     fileStatus = "slow"
	fileOffline  fileStatus = "offline"
	fileDenied   fileStatus = "permission_denied"
	fileNotFound fileStatus = "not_found"
)

type fileListingCache struct {
	entries []protocol.DirectoryEntry
	hasMore bool
}

func filterHiddenEntries(entries []protocol.DirectoryEntry, showHidden bool) []protocol.DirectoryEntry {
	out := make([]protocol.DirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		if !showHidden && strings.HasPrefix(entry.Name, ".") {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func mapFileStatus(err error) fileStatus {
	if err == nil {
		return fileReady
	}
	var httpErr *client.Error
	if errors.As(err, &httpErr) {
		switch httpErr.Status {
		case 400, 404:
			return fileNotFound
		case 403:
			return fileDenied
		case 503:
			return fileOffline
		}
	}
	if errors.Is(err, remote.ErrNoClient) || errors.Is(err, context.Canceled) {
		return fileOffline
	}
	return fileOffline
}

func fileRangeOffset(result protocol.FileReadResult) int64 {
	if result.NextOffset <= 0 || result.NextOffset <= result.Size {
		return result.NextOffset
	}
	return result.Size
}

func appendFileContent(existing string, result protocol.FileReadResult) string {
	if result.Kind != "text" {
		return existing
	}
	return existing + result.Content
}

func numberedLines(content string) []string {
	if content == "" {
		return nil
	}
	return strings.Split(content, "\n")
}

type fileViewer struct {
	rem *remote.State

	machineID string
	root      *ui.Signal[string]
	cwd       *ui.Signal[string]
	selected  *ui.Signal[string]
	hidden    *ui.Signal[bool]
	status    *ui.Signal[fileStatus]
	entries   *ui.Signal[[]protocol.DirectoryEntry]
	hasMore   *ui.Signal[bool]
	loading   *ui.Signal[bool]
	readBusy  *ui.Signal[bool]
	content   *ui.Signal[string]
	result    *ui.Signal[protocol.FileReadResult]
	redraw    *ui.Signal[int]

	cache   map[string]fileListingCache
	request uint64
	readReq uint64
	slow    func()
}

func newFileViewer(rem *remote.State) *fileViewer {
	return &fileViewer{
		rem:      rem,
		root:     ui.NewSignal(""),
		cwd:      ui.NewSignal(""),
		selected: ui.NewSignal(""),
		hidden:   ui.NewSignal(false),
		status:   ui.NewSignal(fileReady),
		entries:  ui.NewSignalFunc([]protocol.DirectoryEntry(nil), slices.Equal),
		hasMore:  ui.NewSignal(false),
		loading:  ui.NewSignal(false),
		readBusy: ui.NewSignal(false),
		content:  ui.NewSignal(""),
		result:   ui.NewSignalFunc(protocol.FileReadResult{}, func(a, b protocol.FileReadResult) bool { return a == b }),
		redraw:   ui.NewSignal(0),
		cache:    map[string]fileListingCache{},
	}
}

func (v *fileViewer) touch() { v.redraw.Update(func(n int) int { return n + 1 }) }

func (v *fileViewer) reset(machineID, root string) {
	if machineID == "" || root == "" || (machineID == v.machineID && root == v.root.Peek()) {
		return
	}
	v.machineID = machineID
	v.root.Set(root)
	v.cwd.Set(root)
	v.selected.Set("")
	v.hidden.Set(false)
	v.status.Set(fileReady)
	v.entries.Set(nil)
	v.hasMore.Set(false)
	v.content.Set("")
	v.result.Set(protocol.FileReadResult{})
	v.cache = map[string]fileListingCache{}
	v.load(false)
}

func (v *fileViewer) machine() protocol.Machine {
	for _, machine := range v.rem.Machines() {
		if machine.ID == v.machineID {
			return machine
		}
	}
	return protocol.Machine{}
}

func (v *fileViewer) load(more bool) {
	machine := v.machine()
	if machine.ID == "" {
		return
	}
	key := v.cwd.Peek()
	cached := v.cache[key]
	if !machine.Online {
		v.status.Set(fileOffline)
		v.loading.Set(false)
		v.entries.Set(filterHiddenEntries(cached.entries, v.hidden.Peek()))
		v.hasMore.Set(cached.hasMore)
		v.touch()
		return
	}
	v.request++
	request := v.request
	if !more {
		v.status.Set(fileLoading)
		v.entries.Set(nil)
		v.hasMore.Set(false)
	}
	v.loading.Set(true)
	v.touch()
	if v.slow != nil {
		v.slow()
	}
	v.slow = ui.Current().After(3*time.Second, func() {
		if request == v.request && v.loading.Peek() {
			v.status.Set(fileSlow)
			v.touch()
		}
	})
	offset := 0
	if more {
		offset = nextDirectoryOffset(0, len(cached.entries))
	}
	v.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		list, err := c.MachineDirectories(ctx, machine.ID, protocol.DirectoryRequest{Path: key, IncludeFiles: true, Limit: browserPageSize, Offset: offset})
		return func() {
			if request != v.request {
				return
			}
			if v.slow != nil {
				v.slow()
				v.slow = nil
			}
			if more {
				cached.entries = append(cached.entries, list.Entries...)
			} else {
				cached.entries = slices.Clone(list.Entries)
			}
			cached.hasMore = list.HasMore
			v.cache[key] = cached
			v.entries.Set(filterHiddenEntries(cached.entries, v.hidden.Peek()))
			v.hasMore.Set(cached.hasMore)
			v.status.Set(fileReady)
			v.loading.Set(false)
			v.touch()
		}, err
	}, func(err error) {
		if request != v.request {
			return
		}
		if v.slow != nil {
			v.slow()
			v.slow = nil
		}
		v.loading.Set(false)
		v.status.Set(mapFileStatus(err))
		v.entries.Set(filterHiddenEntries(cached.entries, v.hidden.Peek()))
		v.hasMore.Set(cached.hasMore)
		v.touch()
	})
}

func (v *fileViewer) navigate(path string) {
	if path == "" || path == v.cwd.Peek() || !withinProject(path, v.root.Peek()) {
		return
	}
	v.cwd.Set(path)
	v.selected.Set("")
	v.content.Set("")
	v.result.Set(protocol.FileReadResult{})
	v.load(false)
}

func withinProject(path, root string) bool {
	path, root = strings.TrimRight(path, "/"), strings.TrimRight(root, "/")
	return root == "" || path == root || strings.HasPrefix(path, root+"/")
}

func (v *fileViewer) choose(entry protocol.DirectoryEntry) {
	path := joinRemotePath(v.cwd.Peek(), entry.Name)
	if entry.IsDirectory {
		v.navigate(path)
		return
	}
	v.selected.Set(path)
	v.read(path)
}

func (v *fileViewer) read(path string) {
	if path == "" || !withinProject(path, v.root.Peek()) {
		return
	}
	machine := v.machine()
	if machine.ID == "" {
		return
	}
	v.readReq++
	request := v.readReq
	v.readBusy.Set(true)
	v.status.Set(fileLoading)
	v.content.Set("")
	v.result.Set(protocol.FileReadResult{})
	v.touch()
	v.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		result, err := c.MachineFile(ctx, machine.ID, protocol.FileReadRequest{Path: path})
		return func() {
			if request != v.readReq {
				return
			}
			v.readBusy.Set(false)
			v.status.Set(fileReady)
			v.result.Set(result)
			v.content.Set(result.Content)
			v.touch()
		}, err
	}, func(err error) {
		if request != v.readReq {
			return
		}
		v.readBusy.Set(false)
		v.status.Set(mapFileStatus(err))
		v.touch()
	})
}

func (v *fileViewer) moreContent() {
	result := v.result.Peek()
	if result.NextOffset <= 0 || v.readBusy.Peek() || v.selected.Peek() == "" {
		return
	}
	machine := v.machine()
	if machine.ID == "" {
		return
	}
	v.readReq++
	request := v.readReq
	v.readBusy.Set(true)
	v.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		next, err := c.MachineFile(ctx, machine.ID, protocol.FileReadRequest{Path: v.selected.Peek(), Offset: fileRangeOffset(result)})
		return func() {
			if request != v.readReq {
				return
			}
			v.readBusy.Set(false)
			v.result.Set(next)
			v.content.Set(appendFileContent(v.content.Peek(), next))
			v.status.Set(fileReady)
			v.touch()
		}, err
	}, func(err error) {
		if request != v.readReq {
			return
		}
		v.readBusy.Set(false)
		v.status.Set(mapFileStatus(err))
		v.touch()
	})
}

func (v *fileViewer) setHidden(show bool) {
	v.hidden.Set(show)
	v.entries.Set(filterHiddenEntries(v.cache[v.cwd.Peek()].entries, show))
	v.touch()
}

func (v *fileViewer) up() {
	if v.cwd.Peek() == v.root.Peek() {
		return
	}
	v.navigate(parentPath(v.cwd.Peek()))
}

func (v *fileViewer) statusMessage() string {
	switch v.status.Get() {
	case fileOffline:
		return locales.ProjectFilesOfflineCache()
	case fileSlow:
		return locales.ProjectFilesSlowTitle()
	case fileDenied:
		return locales.ProjectFilesPermission()
	case fileNotFound:
		return locales.ProjectFilesNotFound()
	}
	return ""
}

func (v *fileViewer) View() {
	ui.Dynamic(func() {
		_ = v.redraw.Get()
		widget.Section("files", widget.SectionSpec{
			Title: locales.ProjectFiles(), Desc: locales.ProjectFilesDescription(),
			Actions: func() {
				widget.Button(func() string {
					if v.hidden.Get() {
						return locales.ProjectFilesHideHidden()
					}
					return locales.ProjectFilesShowHidden()
				}, widget.PlainButton, false, func() { v.setHidden(!v.hidden.Peek()) })
				widget.IconButton(icon.Reload, locales.Refresh(), func() { v.load(false) })
			},
		}, func() {
			if msg := v.statusMessage(); msg != "" {
				ui.Text(msg).Style(theme.FontSize(12), s.TextColor(theme.For().Attention), s.Padding(10, 14))
			}
			ui.Row().Style(s.Height(420), s.MinHeight(240), s.Align(s.Stretch)).Children(func() {
				ui.Column().Style(s.Width(300), s.MinWidth(220), s.Padding(8), s.Gap(2), s.Background(theme.Panel), s.Overflow(s.Clip)).Children(func() {
					ui.Row().Style(s.Height(30), s.Gap(6), s.Align(s.Center), s.Padding(0, 6)).Children(func() {
						ui.Icon(icon.Folder).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted))
						ui.Text(func() string { return browserVisiblePath(v.machine(), v.cwd.Get()) }).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.Text), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
						ui.Spacer()
						widget.IconButton(icon.ArrowDown, locales.ProjectBrowseUp(), v.up).Style(s.Rotate(180))
					})
					ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
						entries := v.entries.Get()
						if v.loading.Get() && len(entries) == 0 {
							ui.Text(locales.ProjectFilesLoading()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.Padding(12))
						} else if len(entries) == 0 && v.status.Get() == fileReady {
							ui.Text(locales.ProjectFilesEmpty()).Style(theme.FontSize(13), s.TextColor(theme.TextMuted), s.Padding(12))
						} else {
							for _, entry := range entries {
								entry := entry
								path := joinRemotePath(v.cwd.Peek(), entry.Name)
								row := ui.ButtonBase().Key(path).Label(entry.Name).Role(ui.RoleOption).AccessSelected(func() bool { return v.selected.Get() == path }).Style(
									s.Height(30), s.Padding(0, 8), s.Gap(6), s.Radius(6), s.Align(s.Center), s.Dynamic(func() s.Attr {
										pal := theme.For()
										if v.selected.Get() == path {
											return s.Background(pal.RowSelected)
										}
										return s.Hover(s.Background(pal.RowHover))
									}),
								).Children(func() {
									ui.Icon(func() *ui.SVG {
										if entry.IsDirectory {
											return icon.Folder
										}
										return icon.Doc
									}()).Style(s.Width(14), s.Height(14), s.TextColor(theme.TextMuted))
									ui.Text(entry.Name).Style(s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
									if !entry.IsDirectory {
										ui.Text(formatBytes(entry.Size)).Style(theme.FontSize(10.5), s.TextColor(theme.TextFaint), s.NoShrink(true))
									}
								})
								row.OnClick(func() { v.choose(entry) })
							}
							if v.hasMore.Get() {
								widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, v.loading.Get, func() { v.load(true) }).Style(s.Margin(2, 4))
							}
						}
					})
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(14), s.Gap(8), s.Background(theme.Card), s.Overflow(s.Clip)).Children(func() { v.preview() })
			})
		})
	})
}

func (v *fileViewer) preview() {
	path := v.selected.Get()
	result := v.result.Get()
	if path == "" {
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(icon.Doc).Style(s.Width(24), s.Height(24), s.TextColor(theme.TextFaint))
			ui.Text(locales.ProjectFilesChoose()).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
			ui.Text(locales.ProjectFilesChooseDetail()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
		})
		return
	}
	if status := v.status.Get(); status == fileLoading || status == fileSlow || status == fileDenied || status == fileNotFound || status == fileOffline {
		fileStatusCard(status)
		return
	}
	if result.AbsolutePath == "" {
		fileStatusCard(fileLoading)
		return
	}
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icon.Doc).Style(s.Width(15), s.Height(15), s.TextColor(theme.TextMuted))
			ui.Text(pathLeaf(path)).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			ui.Text(locales.ProjectFilesReadOnly()).Style(theme.FontSize(11), s.TextColor(theme.TextFaint))
		})
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text(result.Kind).Style(theme.FontSize(11), s.TextColor(theme.TextMuted))
			ui.Text(result.MimeType).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(formatBytes(result.Size)).Style(theme.FontSize(11), s.TextColor(theme.TextFaint))
		})
		if result.TooLarge || result.Kind == "binary" {
			metadataCard(result)
			return
		}
		if result.Kind == "image" {
			imagePreview(result)
			return
		}
		if result.Kind != "text" {
			metadataCard(result)
			return
		}
		if result.Truncated || result.NextOffset > 0 {
			ui.Row().Style(s.Padding(6, 8), s.Gap(8), s.Radius(6), s.Background(theme.For().Accent.Alpha(0.1))).Children(func() {
				ui.Text(locales.ProjectFilesLoaded(formatBytes(int64(len(v.content.Get()))))).Style(theme.FontSize(11), s.TextColor(theme.TextMuted))
				ui.Spacer()
				widget.Button(locales.ProjectBrowseLoadMore(), widget.PlainButton, v.readBusy.Get, v.moreContent)
			})
		}
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Background(theme.Panel), s.Radius(8), s.Padding(8, 0)).Children(func() {
			lines := numberedLines(v.content.Get())
			for i, line := range lines {
				line := line
				ui.Row().Style(s.MinHeight(20), s.Align(s.Start)).Children(func() {
					ui.Text(fmt.Sprintf("%4d", i+1)).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.TextFaint), s.Width(42), s.TextAlign(s.End), s.Padding(0, 8, 0, 0), s.NoShrink(true))
					ui.Text(line).Selectable().Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.Text), s.LineHeight(1.35), s.Padding(0, 8), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				})
			}
		})
	})
}

func fileStatusCard(status fileStatus) {
	title, detail := locales.ProjectFilesLoadingTitle(), locales.ProjectFilesLoadingDetail()
	switch status {
	case fileSlow:
		title, detail = locales.ProjectFilesSlowTitle(), locales.ProjectFilesSlowDetail()
	case fileOffline:
		title, detail = locales.ProjectFilesOfflineTitle(), locales.ProjectFilesOfflineDetail()
	case fileDenied:
		title, detail = locales.ProjectFilesPermissionTitle(), locales.ProjectFilesPermissionDetail()
	case fileNotFound:
		title, detail = locales.ProjectFilesNotFoundTitle(), locales.ProjectFilesNotFoundDetail()
	}
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
		ui.Icon(icon.Doc).Style(s.Width(24), s.Height(24), s.TextColor(theme.For().Attention))
		ui.Text(title).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
		ui.Text(detail).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
	})
}

func metadataCard(result protocol.FileReadResult) {
	ui.Column().Style(s.Gap(8), s.Padding(14), s.Radius(8), s.Background(theme.Panel)).Children(func() {
		title := locales.ProjectFilesBinary()
		if result.TooLarge {
			title = locales.ProjectFilesTooLarge()
		}
		ui.Text(title).Style(theme.FontSize(14), s.FontWeight(600), s.TextColor(theme.Text))
		ui.Text(locales.ProjectFilesMetadataOnly()).Style(theme.FontSize(12), s.TextColor(theme.TextMuted))
		for _, item := range []struct{ name, value string }{
			{locales.ProjectFilesPath(), result.AbsolutePath}, {locales.ProjectFilesSize(), formatBytes(result.Size)}, {locales.ProjectFilesType(), result.MimeType}, {locales.ProjectFilesPermissions(), result.Permissions},
		} {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Text(item.name).Style(theme.FontSize(11), s.TextColor(theme.TextFaint), s.Width(80))
				ui.Text(item.value).Style(s.Font("monospace"), theme.FontSize(11), s.TextColor(theme.Text), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			})
		}
	})
}

func imagePreview(result protocol.FileReadResult) {
	data, err := base64.StdEncoding.DecodeString(result.Content)
	if err != nil || len(data) == 0 {
		metadataCard(result)
		return
	}
	if svg, err := ui.ParseSVG(data); err == nil {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Panel), s.Radius(8), s.Padding(16)).Children(func() { ui.Image(svg).Style(s.MaxWidth(480), s.MaxHeight(320)) })
		return
	}
	if bitmap, err := ui.DecodeBitmap(data); err == nil {
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.Panel), s.Radius(8), s.Padding(16)).Children(func() { ui.Image(bitmap).Style(s.MaxWidth(480), s.MaxHeight(320)) })
		return
	}
	metadataCard(result)
}

func formatBytes(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(size)/(1024*1024))
}
