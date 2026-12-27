package machines

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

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

type envRow struct {
	id        int
	key       *ui.Signal[string]
	value     *ui.Signal[string]
	autoFocus bool
}

type runtimeDraft struct {
	baseBinary *ui.Signal[string]
	binary     *ui.Signal[string]
	baseEnv    map[string]string
	rows       []*envRow
	nextID     int
	rowsRev    *ui.Signal[uint64]
	busy       *ui.Signal[bool]
	saved      *ui.Signal[bool]
	savedSig   string
	saveErr    *ui.Signal[string]
	errSig     string
}

func newRuntimeDraft(rc protocol.RuntimeConfig) *runtimeDraft {
	d := &runtimeDraft{
		baseBinary: ui.NewSignal(""),
		binary:     ui.NewSignal(""),
		rowsRev:    ui.NewSignal[uint64](0),
		busy:       ui.NewSignal(false),
		saved:      ui.NewSignal(false),
		saveErr:    ui.NewSignal(""),
	}
	d.load(rc)
	return d
}

func (d *runtimeDraft) load(rc protocol.RuntimeConfig) {
	bin := strings.TrimSpace(rc.Binary)
	d.baseBinary.Set(bin)
	d.binary.Set(bin)
	d.baseEnv = cloneEnv(rc.Env)
	d.rows = make([]*envRow, 0, len(d.baseEnv))
	for _, k := range slices.Sorted(maps.Keys(d.baseEnv)) {
		d.nextID++
		d.rows = append(d.rows, &envRow{
			id:    d.nextID,
			key:   ui.NewSignal(k),
			value: ui.NewSignal(d.baseEnv[k]),
		})
	}
	d.busy.Set(false)
	d.saveErr.Set("")
	d.errSig = ""
	d.bumpRows()
}

func (d *runtimeDraft) syncServer(rc protocol.RuntimeConfig) {
	if d.busy.Peek() || ui.Untrack(d.dirty) {
		return
	}
	if strings.TrimSpace(rc.Binary) == d.baseBinary.Peek() && maps.Equal(rc.Env, d.baseEnv) {
		return
	}
	d.load(rc)
}

func (d *runtimeDraft) addRow() {
	d.nextID++
	d.rows = append(d.rows, &envRow{
		id:        d.nextID,
		key:       ui.NewSignal(""),
		value:     ui.NewSignal(""),
		autoFocus: true,
	})
	d.saved.Set(false)
	d.savedSig = ""
	d.saveErr.Set("")
	d.errSig = ""
	d.bumpRows()
}

func (d *runtimeDraft) removeRow(id int) {
	d.rows = slices.DeleteFunc(d.rows, func(r *envRow) bool { return r.id == id })
	d.saved.Set(false)
	d.savedSig = ""
	d.saveErr.Set("")
	d.errSig = ""
	d.bumpRows()
}

func (d *runtimeDraft) revert() {
	d.load(protocol.RuntimeConfig{Binary: d.baseBinary.Peek(), Env: d.baseEnv})
	d.saved.Set(false)
	d.savedSig = ""
}

func (d *runtimeDraft) bumpRows() {
	d.rowsRev.Update(func(v uint64) uint64 { return v + 1 })
}

func (d *runtimeDraft) collect(track bool) (binary string, env map[string]string, valErr string) {
	read := func(sig *ui.Signal[string]) string {
		if track {
			return sig.Get()
		}
		return sig.Peek()
	}
	if track {
		_ = d.rowsRev.Get()
	}
	binary = strings.TrimSpace(read(d.binary))
	seen := make(map[string]bool, len(d.rows))
	for _, r := range d.rows {
		k := read(r.key)
		v := read(r.value)
		if k == "" && v == "" {
			continue
		}
		if k == "" {
			if valErr == "" {
				valErr = locales.RuntimeEnvErrKeyEmpty()
			}
			continue
		}
		if !validEnvKey(k) {
			if valErr == "" {
				valErr = locales.RuntimeEnvErrKeyInvalid(k)
			}
			continue
		}
		if !validEnvValue(v) {
			if valErr == "" {
				valErr = locales.RuntimeEnvErrKeyInvalid(k)
			}
			continue
		}
		if seen[k] {
			if valErr == "" {
				valErr = locales.RuntimeEnvErrKeyDuplicate(k)
			}
			continue
		}
		seen[k] = true
		if env == nil {
			env = map[string]string{}
		}
		env[k] = v
	}
	return binary, env, valErr
}

func (d *runtimeDraft) dirty() bool {
	bin, env, valErr := d.collect(true)
	if valErr != "" {
		return true
	}
	return bin != d.baseBinary.Get() || !maps.Equal(env, d.baseEnv)
}

func (d *runtimeDraft) validationError() string {
	_, _, valErr := d.collect(true)
	return valErr
}

func (d *runtimeDraft) signature() string {
	_ = d.rowsRev.Get()
	var b strings.Builder
	b.WriteString(d.binary.Get())
	for _, r := range d.rows {
		b.WriteByte(0)
		b.WriteString(r.key.Get())
		b.WriteByte('=')
		b.WriteString(r.value.Get())
	}
	return b.String()
}

func (d *runtimeDraft) showSaved() bool {
	return d.saved.Get() && d.signature() == d.savedSig
}

func (d *runtimeDraft) activeSaveErr() string {
	msg := d.saveErr.Get()
	if msg == "" || d.signature() != d.errSig {
		return ""
	}
	return msg
}

type runtimeConfigState struct {
	machineID   string
	gen         uint64
	expanded    *ui.Signal[protocol.Kind]
	loading     *ui.Signal[bool]
	loaded      *ui.Signal[bool]
	unsupported *ui.Signal[bool]
	loadErr     *ui.Signal[string]
	rev         *ui.Signal[uint64]
	configs     map[protocol.Kind]protocol.RuntimeConfig
	drafts      map[protocol.Kind]*runtimeDraft
}

func newRuntimeConfigState() *runtimeConfigState {
	return &runtimeConfigState{
		expanded:    ui.NewSignal(protocol.Kind("")),
		loading:     ui.NewSignal(false),
		loaded:      ui.NewSignal(false),
		unsupported: ui.NewSignal(false),
		loadErr:     ui.NewSignal(""),
		rev:         ui.NewSignal[uint64](0),
		configs:     map[protocol.Kind]protocol.RuntimeConfig{},
		drafts:      map[protocol.Kind]*runtimeDraft{},
	}
}

func (st *runtimeConfigState) reset() {
	st.machineID = ""
	st.gen++
	st.expanded.Set("")
	st.loading.Set(false)
	st.loaded.Set(false)
	st.unsupported.Set(false)
	st.loadErr.Set("")
	st.configs = map[protocol.Kind]protocol.RuntimeConfig{}
	st.drafts = map[protocol.Kind]*runtimeDraft{}
	st.bump()
}

func (st *runtimeConfigState) bump() {
	st.rev.Update(func(v uint64) uint64 { return v + 1 })
}

func (st *runtimeConfigState) ensureDraft(kind protocol.Kind) *runtimeDraft {
	if d, ok := st.drafts[kind]; ok {
		return d
	}
	d := newRuntimeDraft(st.configs[kind])
	st.drafts[kind] = d
	st.bump()
	return d
}

func (st *runtimeConfigState) draftFor(kind protocol.Kind) *runtimeDraft {
	if d, ok := st.drafts[kind]; ok {
		return d
	}
	d := newRuntimeDraft(st.configs[kind])
	st.drafts[kind] = d
	return d
}

func (st *runtimeConfigState) applyLoaded(configs map[protocol.Kind]protocol.RuntimeConfig) {
	next := make(map[protocol.Kind]protocol.RuntimeConfig, len(configs))
	for k, rc := range configs {
		next[k] = protocol.RuntimeConfig{
			Binary: strings.TrimSpace(rc.Binary),
			Env:    cloneEnv(rc.Env),
		}
	}
	st.configs = next
	for k, d := range st.drafts {
		d.syncServer(next[k])
	}
	if open := st.expanded.Peek(); open != "" {
		st.draftFor(open)
	}
	st.loaded.Set(true)
	st.loading.Set(false)
	st.unsupported.Set(false)
	st.loadErr.Set("")
	st.bump()
}

func (st *runtimeConfigState) applySaved(kind protocol.Kind, rc protocol.RuntimeConfig) {
	clean := protocol.RuntimeConfig{
		Binary: strings.TrimSpace(rc.Binary),
		Env:    cloneEnv(rc.Env),
	}
	if clean.Binary == "" && len(clean.Env) == 0 {
		delete(st.configs, kind)
	} else {
		st.configs[kind] = clean
	}
	if d, ok := st.drafts[kind]; ok {
		d.load(clean)
		d.savedSig = ui.Untrack(d.signature)
		d.saved.Set(true)
	}
	st.bump()
}

func (p *Page) syncRuntimeConfigs(m protocol.Machine) {
	if m.ID == "" {
		if p.rtCfg.machineID != "" {
			p.rtCfg.reset()
		}
		return
	}
	if p.rtCfg.machineID != m.ID {
		p.rtCfg.reset()
		p.rtCfg.machineID = m.ID
	}
	if m.State != protocol.MachineApproved || !m.Online {
		p.rtCfg.loading.Set(false)
		return
	}
	if !p.rtCfg.loaded.Peek() && !p.rtCfg.loading.Peek() && !p.rtCfg.unsupported.Peek() && p.rtCfg.loadErr.Peek() == "" {
		p.loadRuntimeConfigs(m.ID)
	}
}

func (p *Page) loadRuntimeConfigs(machineID string) {
	if machineID == "" {
		return
	}
	if p.rtCfg.machineID != machineID {
		p.rtCfg.reset()
		p.rtCfg.machineID = machineID
	}
	p.rtCfg.gen++
	gen := p.rtCfg.gen
	p.rtCfg.loading.Set(true)
	p.rtCfg.unsupported.Set(false)
	p.rtCfg.loadErr.Set("")

	var res protocol.MachineRuntimeConfigs
	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		var err error
		res, err = c.MachineRuntimeConfigs(ctx, machineID)
		return nil, err
	}, func(err error) {
		if p.rtCfg.machineID != machineID || p.rtCfg.gen != gen {
			return
		}
		p.rtCfg.loading.Set(false)
		if err == nil {
			p.rtCfg.applyLoaded(res.Runtimes)
			return
		}
		if errors.Is(err, remote.ErrStale) || errors.Is(err, remote.ErrNoClient) {
			return
		}
		var ce *client.Error
		if errors.As(err, &ce) && ce.Status == http.StatusNotImplemented {
			p.rtCfg.unsupported.Set(true)
			return
		}
		p.rtCfg.loadErr.Set(err.Error())
	})
}

func (p *Page) saveRuntimeConfig(machineID string, kind protocol.Kind, d *runtimeDraft) {
	if d.busy.Peek() {
		return
	}
	bin, env, valErr := d.collect(false)
	if valErr != "" {
		d.errSig = ui.Untrack(d.signature)
		d.saveErr.Set(valErr)
		return
	}
	d.busy.Set(true)
	d.saved.Set(false)
	d.savedSig = ""
	d.saveErr.Set("")
	d.errSig = ""

	req := protocol.UpdateRuntimeConfigRequest{
		Runtime: kind,
		Binary:  bin,
		Env:     env,
	}
	var res protocol.UpdateRuntimeConfigResponse
	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		var err error
		res, err = c.UpdateMachineRuntimeConfig(ctx, machineID, kind, req)
		return func() {
			if len(res.Runtimes) > 0 {
				p.rem.SetMachineRuntimes(machineID, res.Runtimes)
			}
		}, err
	}, func(err error) {
		d.busy.Set(false)
		if err != nil {
			if !errors.Is(err, remote.ErrStale) {
				d.errSig = ui.Untrack(d.signature)
				d.saveErr.Set(err.Error())
			}
			return
		}
		if p.rtCfg.machineID == machineID {
			p.rtCfg.applySaved(kind, res.Config)
		}
	})
}

func (p *Page) cliRow(m protocol.Machine, pr protocol.RuntimeProbe) {
	kind := pr.Kind
	editable := m.State != protocol.MachineRevoked
	isOpen := func() bool { return editable && p.rtCfg.expanded.Get() == kind }

	ui.Column().Key("rt-" + string(kind)).Children(func() {
		headerBody := func() {
			if editable {
				ui.Icon(icon.Chevron).Style(
					s.Width(10), s.Height(10), s.TextColor(theme.TextFaint), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if isOpen() {
							return s.Rotate(90)
						}
						return s.Rotate(0)
					}),
				)
			}
			widget.Emblem(icon.Runtime(kind), false, widget.EmblemSmall)
			ui.Text(string(kind)).Style(
				s.Width(80), s.NoShrink(true), theme.FontSize(13), s.FontWeight(500),
				s.TextColor(theme.Text), s.SingleLine(true),
			)
			note := []s.Attr{theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0)}
			if pr.OK {
				ui.Text(pr.Version).Selectable().Style(append(note, s.Font("monospace"), theme.FontSize(12))...)
			} else {
				ui.Text(pr.Problem).Selectable().Style(note...)
			}
			if pr.OK && len(pr.Models) > 0 {
				widget.Chip(locales.RuntimeModelCount(len(pr.Models)), widget.MarkQuiet).Tooltip(runtimeModelsTip(pr.Models))
			}
			if editable {
				ui.Dynamic(func() {
					_ = p.rtCfg.rev.Get()
					d := p.rtCfg.drafts[kind]
					if d != nil && d.dirty() {
						widget.Chip(locales.RuntimeUnsavedBadge(), widget.MarkWarn)
						return
					}
					if !p.rtCfg.loaded.Get() {
						return
					}
					rc := p.rtCfg.configs[kind]
					if n := len(rc.Env); n > 0 {
						widget.Chip(locales.RuntimeEnvCount(n), widget.MarkQuiet)
					}
					if rc.Binary != "" {
						widget.Chip(locales.RuntimeBinaryBadge(), widget.MarkQuiet)
					}
				})
			}
			if pr.OK {
				widget.Chip(locales.RuntimeReady(), widget.MarkGood)
			} else {
				widget.Chip(locales.RuntimeNotAvailable(), widget.MarkBad)
			}
		}

		if editable {
			ui.ButtonBase().Key("rt-head-"+string(kind)).Label(string(kind)).Style(
				s.Gap(10), s.Align(s.Center), s.MinHeight(46), s.Padding(0, widget.SectionPad),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					if isOpen() {
						return s.Background(pal.RowHover)
					}
					return s.Of(s.Background(s.Transparent), s.Hover(s.Background(pal.RowHover)))
				}),
			).Children(headerBody).OnClick(func() {
				if p.rtCfg.expanded.Peek() == kind {
					p.rtCfg.expanded.Set("")
					return
				}
				if p.rtCfg.loaded.Peek() {
					p.rtCfg.ensureDraft(kind)
				}
				p.rtCfg.expanded.Set(kind)
				if m.Online && m.State == protocol.MachineApproved && !p.rtCfg.loaded.Peek() && !p.rtCfg.loading.Peek() && !p.rtCfg.unsupported.Peek() {
					p.loadRuntimeConfigs(m.ID)
				}
			})
		} else {
			ui.Row().Key("rt-head-"+string(kind)).Style(
				s.Gap(12), s.Align(s.Center), s.MinHeight(46), s.Padding(0, widget.SectionPad),
			).Children(headerBody)
		}

		ui.Show(isOpen, func() {
			p.runtimeEditorView(m, kind)
		})
	})
}

func (p *Page) runtimeEditorView(m protocol.Machine, kind protocol.Kind) {
	ui.Column().Key("rt-editor-"+string(kind)).Style(
		s.Padding(14, widget.SectionPad, 16, widget.SectionPad),
		s.Gap(14),
		s.Background(theme.Card),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(theme.Divider),
	).Children(func() {
		if !m.Online {
			ui.Text(locales.RuntimeConfigOffline()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.LineHeight(1.45))
			return
		}
		ui.Dynamic(func() {
			loadErr := p.rtCfg.loadErr.Get()
			switch {
			case p.rtCfg.loading.Get() && !p.rtCfg.loaded.Get():
				ui.Text(locales.RuntimeConfigLoading()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted))
			case p.rtCfg.unsupported.Get():
				ui.Text(locales.RuntimeConfigUnsupported()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.LineHeight(1.45))
			case loadErr != "" && !p.rtCfg.loaded.Get():
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(locales.RuntimeConfigLoadFailed(loadErr)).Style(
						theme.FontSize(12.5), s.TextColor(theme.Danger), s.Grow(1), s.MinWidth(0), s.LineHeight(1.45),
					)
					widget.Button(locales.RuntimeRetryLoad(), widget.PlainButton, false, func() {
						p.loadRuntimeConfigs(m.ID)
					})
				})
			case !p.rtCfg.loaded.Get():
				ui.Text(locales.RuntimeConfigOffline()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.LineHeight(1.45))
			default:
				p.runtimeDraftForm(m.ID, kind, p.rtCfg.draftFor(kind))
			}
		})
	})
}

func (p *Page) runtimeDraftForm(machineID string, kind protocol.Kind, d *runtimeDraft) {
	ui.Column().Key("env-section").Style(s.Gap(8)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(locales.RuntimeEnvVars()).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text))
				ui.Text(locales.RuntimeEnvHelp()).Style(theme.FontSize(12), s.LineHeight(1.4), s.TextColor(theme.TextMuted))
			})
			widget.Button(locales.RuntimeEnvAdd(), widget.PlainButton, d.busy.Get, d.addRow).Key("env-add-" + string(kind))
		})

		ui.Dynamic(func() {
			_ = d.rowsRev.Get()
			if len(d.rows) == 0 {
				ui.Text(locales.RuntimeEnvEmpty()).Style(
					theme.FontSize(12), s.TextColor(theme.TextFaint), s.Padding(4, 0),
				)
				return
			}
			ui.Column().Style(s.Gap(8)).Children(func() {
				for _, row := range d.rows {
					r := row
					ui.Row().Key(fmt.Sprintf("env-row-%d", r.id)).Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Row().Style(s.Width(196), s.NoShrink(true)).Children(func() {
							in := widget.TextField(r.key, locales.RuntimeEnvKeyPlaceholder())
							in.Style(s.Font("monospace"), theme.FontSize(12.5))
							if r.autoFocus {
								r.autoFocus = false
								in.AutoFocus()
							}
						})
						ui.Text("=").Style(s.Font("monospace"), theme.FontSize(12.5), s.TextColor(theme.TextFaint), s.NoShrink(true))
						ui.Row().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							in := widget.TextField(r.value, locales.RuntimeEnvValuePlaceholder())
							in.Style(s.Font("monospace"), theme.FontSize(12.5))
						})
						widget.IconButton(icon.Close, locales.RuntimeEnvRemove(), func() { d.removeRow(r.id) }).Key(fmt.Sprintf("env-rm-%d", r.id))
					})
				}
			})
		})
	})

	ui.Column().Key("binary-section").Style(s.Gap(6)).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(locales.RuntimeBinary()).Style(theme.FontSize(12.5), s.FontWeight(600), s.TextColor(theme.Text))
			ui.Text(locales.RuntimeBinaryHelp()).Style(theme.FontSize(12), s.LineHeight(1.4), s.TextColor(theme.TextMuted))
		})
		ui.Row().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			in := widget.TextField(d.binary, locales.RuntimeBinaryPlaceholder())
			in.Key("rt-bin-"+string(kind)).Style(s.Font("monospace"), theme.FontSize(12.5))
		})
	})

	errText := func() string {
		if msg := d.validationError(); msg != "" {
			return msg
		}
		return d.activeSaveErr()
	}
	ui.Show(func() bool { return errText() != "" }, func() {
		ui.Text(errText).Selectable().Style(theme.FontSize(12), s.LineHeight(1.4), s.TextColor(theme.Danger))
	})

	ui.Row().Key("rt-actions").Style(s.Gap(8), s.Align(s.Center), s.Padding(2, 0, 0, 0)).Children(func() {
		ui.Text(func() string {
			if d.showSaved() {
				return locales.RuntimeSaved()
			}
			return locales.RuntimeSaveNote()
		}).Style(
			theme.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
			s.TextColor(func() s.Color {
				pal := theme.For()
				if d.showSaved() {
					return pal.Success
				}
				return pal.TextFaint
			}),
		)
		widget.Button(locales.Cancel(), widget.PlainButton, func() bool {
			return !d.dirty() || d.busy.Get()
		}, d.revert).Key("rt-cancel-" + string(kind))
		widget.Button(func() string {
			if d.busy.Get() {
				return locales.RuntimeSaving()
			}
			return locales.RuntimeSave()
		}, widget.PrimaryButton, func() bool {
			return !d.dirty() || d.busy.Get() || d.validationError() != ""
		}, func() {
			p.saveRuntimeConfig(machineID, kind, d)
		}).Key("rt-save-" + string(kind))
	})
}

func runtimeModelsTip(models []protocol.ModelInfo) string {
	if len(models) == 0 {
		return ""
	}
	const maxShown = 16
	limit := min(len(models), maxShown)
	lines := make([]string, 0, limit+1)
	for _, m := range models[:limit] {
		name := cmp.Or(m.Name, m.ID)
		if m.Default {
			name += " (" + locales.SessionConfigDefault() + ")"
		}
		lines = append(lines, name)
	}
	if len(models) > maxShown {
		lines = append(lines, fmt.Sprintf("+%d", len(models)-maxShown))
	}
	return strings.Join(lines, "\n")
}

func cloneEnv(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	return maps.Clone(src)
}

func validEnvKey(k string) bool {
	return k != "" && !strings.ContainsAny(k, "=\x00 \t\r\n")
}

func validEnvValue(v string) bool {
	return !strings.ContainsRune(v, '\x00')
}
