package shell

import (
	"errors"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

func (s *Shell) ReportError(msg string) {
	s.banner, s.errLoc = msg, s.router.Location()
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

func (s *Shell) bannerView(c *ui.Context, pal *theme.Palette) {
	if s.banner == "" {
		return
	}
	ui.Row(c.Key("status")).Gap(10).Padding(8, 12, 8, 16).AlignItems(ui.Center).Background(pal.DangerBg).Children(func() {
		ui.Text(c, s.banner).FontSize(12.5).TextColor(pal.Danger).Grow(1).Selectable()
		if widget.Button(c, "dismiss", locales.Dismiss(), widget.PlainButton, false) {
			s.banner, s.errLoc = "", ""
		}
	})
}
