package widget

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type RuntimeModel struct {
	Runtime protocol.Kind
	Model   string
	Effort  string
}

func (m RuntimeModel) name() string {
	if m.Model != "" {
		return m.Model
	}
	return string(m.Runtime)
}

func (m RuntimeModel) Tip() string {
	if m.Runtime == "" {
		return ""
	}
	model, effort := m.Model, m.Effort
	if model == "" {
		model = locales.ModelDefault()
	}
	if effort == "" {
		effort = locales.EffortDefault()
	}
	return locales.RuntimeModelTip(string(m.Runtime), model, effort)
}

func RuntimeChip(k protocol.Kind) ui.Element {
	return ui.Row().Key(string(k)).Style(
		s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Padding(2, 7, 2, 6), s.Radius(6),
		s.Background(theme.Chip),
	).Children(func() {
		ui.Icon(icon.Runtime(k)).Style(s.Width(11), s.Height(11), s.NoShrink(true), s.TextColor(theme.TextMuted))
		ui.Text(string(k)).Style(
			s.FontSize(11.5), s.FontWeight(500), s.SingleLine(true), s.TextColor(theme.TextMuted),
		)
	})
}

func ModelChip(get func() RuntimeModel) {
	m := ui.NewMemo(get)
	ui.Show(func() bool { return m.Get() != RuntimeModel{} }, func() {
		ui.Row().Key("runtime-model").Tooltip(func() string { return m.Get().Tip() }).Style(
			s.Gap(5), s.Align(s.Center), s.NoShrink(true), s.MaxWidth(240),
		).Children(func() {
			ui.Icon(func() *ui.SVG { return icon.Runtime(m.Get().Runtime) }).Style(
				s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(theme.TextMuted),
			)
			ui.Text(func() string { return m.Get().name() }).Style(
				s.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			ui.Show(func() bool { return m.Get().Effort != "" }, func() {
				ui.Text(func() string { return "· " + m.Get().Effort }).Style(
					s.FontSize(12.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true),
				)
			})
		})
	})
}

// ModelText is the model of an agent, or its runtime when it uses the default
// model of the runtime, then its effort. Its tooltip names all three.
func ModelText(m RuntimeModel) {
	ui.Row().Tooltip(m.Tip()).Style(s.Gap(4), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
		ui.Text(m.name()).Style(
			s.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		if m.Effort != "" {
			ui.Text("· "+m.Effort).Style(s.FontSize(12.5), s.TextColor(theme.TextFaint), s.SingleLine(true), s.NoShrink(true))
		}
	})
}
