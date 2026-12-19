package shell

import (
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

func (sh *Shell) ReportError(msg string) {
	sh.errLoc = sh.Location()
	sh.banner.Set(msg)
}

func ErrorText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, profile.ErrNoProfile):
		return locales.ErrNoProfile()
	case errors.Is(err, remote.ErrNoClient):
		return locales.NotConnected()
	case errors.Is(err, remote.ErrStreamClosed):
		return locales.StreamClosed()
	}
	return err.Error()
}

func (sh *Shell) bannerView() {
	ui.Show(func() bool { return sh.banner.Get() != "" }, func() {
		ui.Row().Key("status").Style(
			s.Gap(10), s.Padding(8, 12, 8, 16), s.Align(s.Center), s.Background(theme.DangerBg),
		).Children(func() {
			ui.Text(sh.banner).Selectable().Style(theme.FontSize(12.5), s.TextColor(theme.Danger), s.Grow(1))
			widget.Button(locales.Dismiss(), widget.PlainButton, false, func() {
				sh.banner.Set("")
				sh.errLoc = ""
			})
		})
	})
}
