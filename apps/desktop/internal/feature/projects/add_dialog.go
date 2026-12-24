package projects

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"strings"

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

var projectNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func validProjectName(name string) bool {
	return projectNamePattern.MatchString(strings.TrimSpace(name))
}

func validProjectPath(path string) bool {
	path = strings.TrimSpace(path)
	return path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "/")
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isProjectNameByte(b byte) bool {
	return isASCIIAlnum(b) || b == '.' || b == '_' || b == '-'
}

func deriveProjectName(path string) string {
	path = strings.TrimSpace(path)
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	if path == "" || path == "~" || path == "/" {
		return ""
	}
	leaf := pathLeaf(path)
	if leaf == "" || leaf == "~" || leaf == "." || leaf == ".." {
		return ""
	}
	var b strings.Builder
	gap := false
	for i := range len(leaf) {
		ch := leaf[i]
		if isProjectNameByte(ch) {
			if gap && b.Len() > 0 {
				b.WriteByte('-')
			}
			gap = false
			b.WriteByte(ch)
		} else {
			gap = true
		}
	}
	out := b.String()
	for len(out) > 0 && !isASCIIAlnum(out[0]) {
		out = out[1:]
	}
	out = strings.TrimRight(out, "-")
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	if !validProjectName(out) {
		return ""
	}
	return out
}

func resolveApprovedMachine(machines []protocol.Machine, ref string) (protocol.Machine, bool) {
	ref = strings.TrimSpace(ref)
	if ref != "" {
		for _, m := range machines {
			if m.State == protocol.MachineApproved && (m.ID == ref || m.Name == ref) {
				return m, true
			}
		}
	}
	var fallback protocol.Machine
	for _, m := range machines {
		if m.State != protocol.MachineApproved {
			continue
		}
		if m.Online {
			return m, true
		}
		if fallback.ID == "" {
			fallback = m
		}
	}
	return fallback, fallback.ID != ""
}

func addDialogWidth(winW float32) float32 {
	if winW <= 0 {
		winW = 1280
	}
	return min(max(winW-40, 420), 680)
}

func addDialogMaxHeight(winH float32) float32 {
	if winH <= 0 {
		winH = 860
	}
	return min(max(winH-40, 360), 680)
}

func addDialogListHeight(winH float32) float32 {
	if winH <= 0 {
		winH = 860
	}
	return min(max(winH-420, 140), 230)
}

type addProjectDialog struct {
	rem            *remote.State
	store          *local.Store
	browser        *folderBrowser
	onOpenMachines func()
	onCreated      func(protocol.Project)

	open      *ui.Signal[bool]
	name      *ui.Signal[string]
	path      *ui.Signal[string]
	desc      *ui.Signal[string]
	busy      *ui.Signal[bool]
	submitErr *ui.Signal[string]

	lastAutoName string
}

func newAddProjectDialog(rem *remote.State, store *local.Store, onOpenMachines func(), onCreated func(protocol.Project)) *addProjectDialog {
	d := &addProjectDialog{
		rem:            rem,
		store:          store,
		browser:        newFolderBrowser(rem, store),
		onOpenMachines: onOpenMachines,
		onCreated:      onCreated,
		open:           ui.NewSignal(false),
		name:           ui.NewSignal(""),
		path:           ui.NewSignal(""),
		desc:           ui.NewSignal(""),
		busy:           ui.NewSignal(false),
		submitErr:      ui.NewSignal(""),
	}
	d.browser.onChange = d.applyPathFromBrowser
	return d
}

func (d *addProjectDialog) Open(machineRef string) {
	d.name.Set("")
	d.lastAutoName = ""
	d.desc.Set("")
	d.busy.Set(false)
	d.submitErr.Set("")
	if m, ok := resolveApprovedMachine(d.rem.Machines(), machineRef); ok {
		d.path.Set("~")
		d.browser.openTarget(m.ID, "~")
	} else {
		d.path.Set("")
		d.browser.openTarget("", "")
	}
	d.open.Set(true)
}

func (d *addProjectDialog) Close() {
	d.browser.stopLoading()
	d.busy.Set(false)
	d.submitErr.Set("")
	d.open.Set(false)
}

func (d *addProjectDialog) Reset() {
	d.Close()
	d.name.Set("")
	d.path.Set("")
	d.desc.Set("")
	d.lastAutoName = ""
	clear(d.browser.cache)
}

func (d *addProjectDialog) IsOpen() bool { return d.open.Get() }

func (d *addProjectDialog) PeekOpen() bool { return d.open.Peek() }

func (d *addProjectDialog) applyPathFromBrowser(path string) {
	d.path.Set(path)
	d.syncAutoName(path)
	d.submitErr.Set("")
}

func (d *addProjectDialog) syncAutoName(path string) {
	cur := strings.TrimSpace(d.name.Peek())
	if cur != "" && cur != d.lastAutoName {
		return
	}
	next := deriveProjectName(path)
	d.lastAutoName = next
	d.name.Set(next)
}

func (d *addProjectDialog) selectedApprovedMachine(machineID string) (protocol.Machine, bool) {
	if machineID == "" {
		return protocol.Machine{}, false
	}
	for _, m := range d.rem.Machines() {
		if m.ID == machineID && m.State == protocol.MachineApproved {
			return m, true
		}
	}
	return protocol.Machine{}, false
}

func (d *addProjectDialog) check(machineID, path, name string, busy bool) (ready bool, hint string) {
	m, ok := d.selectedApprovedMachine(machineID)
	if !ok {
		return false, ""
	}
	path = strings.TrimSpace(path)
	name = strings.TrimSpace(name)
	if path != "" && !validProjectPath(path) {
		return false, locales.ProjectPathInvalid()
	}
	if name != "" && !validProjectName(name) {
		return false, locales.FieldProjectNameHelp()
	}
	if name != "" {
		for _, pr := range d.rem.Projects() {
			if pr.MachineID == m.ID && pr.Name == name {
				return false, locales.ProjectNameExists(name, m.Name)
			}
		}
	}
	if busy || path == "" || name == "" {
		return false, ""
	}
	return true, ""
}

func (d *addProjectDialog) validation(rev *ui.Signal[uint64]) (bool, string) {
	_ = rev.Get()
	return d.check(d.browser.machine.Get(), d.path.Get(), d.name.Get(), d.busy.Get())
}

func (d *addProjectDialog) canSubmitPeek() bool {
	ready, _ := d.check(d.browser.machine.Peek(), d.path.Peek(), d.name.Peek(), d.busy.Peek())
	return ready
}

func (d *addProjectDialog) submit() {
	if !d.canSubmitPeek() {
		return
	}
	machineID := d.browser.machine.Peek()
	path := strings.TrimSpace(d.path.Peek())
	name := strings.TrimSpace(d.name.Peek())
	desc := strings.TrimSpace(d.desc.Peek())
	req := protocol.CreateProjectRequest{
		Name:        name,
		Description: desc,
		Machine:     machineID,
		Path:        path,
	}
	d.busy.Set(true)
	d.submitErr.Set("")
	d.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		pr, err := c.CreateProject(ctx, req)
		return func() {
			d.browser.remember(machineID, cmp.Or(pr.Path, path))
			d.rem.UpsertProject(pr)
			d.rem.ReloadSetup()
			d.Close()
			if d.onCreated != nil {
				d.onCreated(pr)
			}
		}, err
	}, func(err error) {
		d.busy.Set(false)
		d.submitErr.Set(formatAddProjectError(err))
	})
}

func formatAddProjectError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, remote.ErrNoClient) {
		return locales.NotConnected()
	}
	var httpErr *client.Error
	if errors.As(err, &httpErr) && strings.TrimSpace(httpErr.Message) != "" {
		return strings.TrimSpace(httpErr.Message)
	}
	return err.Error()
}

type addMachineWatchKey struct {
	rev    uint64
	id     string
	online bool
	ok     bool
}

type addEditWatchKey struct {
	machine string
	path    string
	name    string
	desc    string
}

func (d *addProjectDialog) View() {
	c := ui.Current()
	winSize := c.Size()

	ui.Watch(d.open.Get, func(isOpen, prev bool) {
		if prev && !isOpen {
			d.browser.stopLoading()
			d.busy.Set(false)
			d.submitErr.Set("")
		}
	})

	ui.DialogBase(d.open, func(backdrop, panel ui.Element) {
		d.browser.ctx = ui.Current()
		d.browser.armSlowTimer(d.browser.request)
		ui.OnCleanup(func() { d.browser.ctx = nil })
		rev := widget.Track(d.rem)

		ui.Watch(func() addMachineWatchKey {
			r := rev.Get()
			id := d.browser.machine.Get()
			m, ok := d.selectedApprovedMachine(id)
			return addMachineWatchKey{rev: r, id: id, online: m.Online, ok: ok}
		}, func(cur, prev addMachineWatchKey) {
			if !cur.ok {
				if m, ok := resolveApprovedMachine(d.rem.Machines(), ""); ok {
					start := cmp.Or(strings.TrimSpace(d.path.Peek()), "~")
					if !validProjectPath(start) {
						start = "~"
					}
					d.path.Set(start)
					d.browser.openTarget(m.ID, start)
				}
				return
			}
			if cur.id == prev.id && cur.online && !prev.online && d.browser.status.Peek() == browserOffline {
				d.browser.load(false)
			}
		})

		ui.Watch(d.path.Get, func(path, prev string) {
			if path != prev {
				d.syncAutoName(path)
			}
		})

		ui.Watch(func() addEditWatchKey {
			return addEditWatchKey{
				machine: d.browser.machine.Get(),
				path:    d.path.Get(),
				name:    d.name.Get(),
				desc:    d.desc.Get(),
			}
		}, func(cur, prev addEditWatchKey) {
			if cur != prev && d.submitErr.Peek() != "" {
				d.submitErr.Set("")
			}
		})

		hasApproved := ui.NewMemo(func() bool {
			_ = rev.Get()
			_, ok := resolveApprovedMachine(d.rem.Machines(), "")
			return ok
		})
		pathField := newPathPicker(d.rem, d.path, func() string {
			return d.browser.machine.Get()
		})

		backdrop.Style(s.Background(theme.Overlay))
		panel.Key("add-project-dialog").Label(locales.NewProject()).Style(
			s.Width(func() s.Length { return s.Px(addDialogWidth(winSize.Get().Width)) }),
			s.MaxHeight(func() s.Length { return s.Px(addDialogMaxHeight(winSize.Get().Height)) }),
			s.Radius(14), s.Background(theme.Popover),
			s.BorderWidth(1), s.BorderColor(theme.Divider),
			s.Overflow(s.Clip), theme.Floating(),
		)

		ui.Row().Key("add-project-header").Style(
			s.Height(46), s.Padding(0, 12, 0, 16), s.Gap(8), s.Align(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(icon.FolderPlus).Style(s.Width(16), s.Height(16), s.TextColor(theme.TextMuted), s.NoShrink(true))
			ui.Text(locales.NewProject()).Style(theme.FontSize(14.5), s.FontWeight(600), s.TextColor(theme.Text), s.SingleLine(true))
			ui.Spacer()
			widget.IconButton(icon.Close, locales.Close(), d.Close)
		})
		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))

		ui.Dynamic(func() {
			var onNoMachines func()
			if d.onOpenMachines != nil {
				onNoMachines = func() {
					widget.Button(locales.OpenMachinesInSettings(), widget.PlainButton, false, func() {
						d.Close()
						d.onOpenMachines()
					})
				}
			}
			d.browser.renderBody(rev, browserBodyOpts{
				approvedOnly: true,
				listHeight:   func() float32 { return addDialogListHeight(winSize.Get().Height) },
				onNoMachines: onNoMachines,
			})
		})

		ui.Show(hasApproved.Get, func() {
			ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
			ui.Column().Key("add-project-fields").Style(
				s.Padding(12, 16), s.Gap(10), s.Background(theme.Panel), s.NoShrink(true),
			).Children(func() {
				ui.Column().Style(s.Gap(4)).Children(func() {
					ui.Text(locales.FieldPath()).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted))
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						pathField.View("~/src/my-app").Style(s.Font("monospace"), theme.FontSize(12))
						ui.Show(func() bool {
							p := strings.TrimSpace(d.path.Get())
							if !validProjectPath(p) {
								return false
							}
							cur := d.browser.selected.Get()
							if cur == "" {
								cur = d.browser.cwd.Get()
							}
							return browserPath(protocol.Machine{}, p) != cur
						}, func() {
							widget.IconButton(icon.Return, locales.ProjectBrowseGo(), func() {
								p := strings.TrimSpace(d.path.Peek())
								if validProjectPath(p) {
									d.browser.navigate(p)
								}
							})
						})
					})
				})

				ui.Row().Style(s.Gap(10), s.Align(s.Start)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(locales.FieldName()).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted))
						widget.TextField(d.name, "my-app")
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(locales.FieldDesc()).Style(theme.FontSize(11.5), s.FontWeight(500), s.TextColor(theme.TextMuted))
						widget.TextField(d.desc, locales.FieldProjectDescHelp())
					})
				})
			})
		})

		ui.Box().Style(s.Height(1), s.Background(theme.Divider), s.NoShrink(true))
		ui.Row().Key("add-project-footer").Style(
			s.Padding(10, 16, 12, 16), s.Gap(10), s.Align(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					if errMsg := d.submitErr.Get(); errMsg != "" {
						ui.Text(errMsg).Style(theme.FontSize(12), s.TextColor(theme.Danger), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
						return
					}
					if _, hint := d.validation(rev); hint != "" {
						ui.Text(hint).Style(theme.FontSize(12), s.TextColor(theme.Attention), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
					}
				})
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				widget.Button(locales.Cancel(), widget.PlainButton, d.busy.Get, d.Close)
				widget.Button(locales.ProjectAdd(), widget.PrimaryButton, func() bool {
					ready, _ := d.validation(rev)
					return !ready
				}, d.submit)
			})
		})

		ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
			if d.canSubmitPeek() {
				d.submit()
			}
		})
	})
}
