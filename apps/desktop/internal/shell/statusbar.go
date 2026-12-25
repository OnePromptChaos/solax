package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/data/work"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const StatusBarH = 26

func (sh *Shell) statusbar(remRev, inbRev *ui.Signal[uint64]) {
	conn := ui.NewMemo(func() remote.Conn {
		_ = remRev.Get()
		return sh.rem.Conn()
	})
	type summary struct {
		working, needs int
	}
	stats := ui.NewMemo(func() summary {
		_ = remRev.Get()
		_ = inbRev.Get()
		l := work.Split(sh.rem.Tasks(), sh.rem.Workflows().Runs, sh.inb.Unread)
		return summary{
			working: len(l.Working), needs: len(l.Needs),
		}
	})

	ui.Row().Key("statusbar").Style(
		s.Height(StatusBarH), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 12), s.Gap(12),
		s.Background(s.Transparent),
	).Children(func() {
		sh.statusItem("conn", func() string {
			cn := conn.Get()
			t := cn.Server
			if cn.Err != nil {
				t += "\n" + ErrorText(cn.Err)
			}
			return t
		}, func() {
			sh.Open(route.SettingsSection(route.SettingsServer))
		}, func() {
			ui.Box().Style(
				s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
				s.Background(func() s.Color {
					pal := theme.For()
					switch conn.Get().State {
					case remote.Connected:
						return pal.Success
					case remote.Connecting:
						return pal.Attention
					default:
						return pal.Danger
					}
				}),
			)
			ui.Text(func() string { return text.StateWord(conn.Get().State) }).Style(
				theme.FontSize(11.5), s.SingleLine(true),
			)
		})

		ui.Show(func() bool { return stats.Get().working > 0 }, func() {
			sh.statusItem("working", nil, func() {
				if id, _ := sh.quickTaskTarget(""); id != "" {
					sh.OpenSession(id)
				}
			}, func() {
				widget.StatusIcon("running", false, 10)
				ui.Text(func() string { return locales.StatusWorking(stats.Get().working) }).Style(
					theme.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true),
				)
			})
		})

		ui.Show(func() bool { return stats.Get().needs > 0 }, func() {
			sh.statusItem("needs", nil, func() {
				if ref, _ := sh.quickRunTarget(""); ref != "" {
					sh.Open(route.Workflow(ref))
					return
				}
				sh.Open(route.SettingsSection(route.SettingsWorkflows))
			}, func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(theme.Attention), s.NoShrink(true))
				ui.Text(func() string { return locales.StatusNeedsYou(stats.Get().needs) }).Style(
					theme.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true),
				)
			})
		})

		ui.Spacer()

		sh.statusItem("reload", func() string { return text.Tip(locales.ActionReload(), "data.reload") }, func() {
			sh.Run("data.reload")
		}, func() {
			ui.Icon(icon.Reload).Style(s.Width(11), s.Height(11), s.NoShrink(true))
			ui.Text(locales.ActionReload()).Style(theme.FontSize(11.5), s.SingleLine(true))
		})
	})
}

func (sh *Shell) statusItem(key string, tip func() string, onClick func(), body func()) {
	b := ui.ButtonBase().Key("sb-"+key).Style(
		s.Height(20), s.Padding(0, 5), s.Gap(5), s.Radius(4), s.Align(s.Center), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			pal := theme.For()
			return s.Of(
				s.TextColor(pal.TextMuted),
				s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
			)
		}),
	).Children(body)
	if tip != nil {
		b.Tooltip(tip)
	}
	if onClick != nil {
		b.OnClick(onClick)
	}
}
