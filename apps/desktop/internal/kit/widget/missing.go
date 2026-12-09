package widget

import (
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type MissingSpec struct {
	Icon    *ui.SVG
	ID      string
	Loaded  bool
	Offline bool
	Gone    bool
	Error   string
	Title   string
	Open    func(loc string)
}

func Missing(spec func() MissingSpec) {
	inPanel := InPanel()
	ui.Dynamic(func() {
		m := spec()
		WithPanelIf(inPanel, func() {
			ps := PageSpec{Icon: m.Icon, Title: m.ID}
			switch {
			case !m.Loaded && m.Offline:
				Header(ps)
				detail := m.Error
				if detail == "" {
					detail = locales.OfflineDetail()
				}
				EmptyState(EmptySpec{
					Icon: m.Icon, Title: locales.OfflineTitle(), Detail: detail,
					Action: locales.OpenSettings(), Run: func() { m.Open(route.Settings()) },
				})
			case m.Loaded && m.Gone:
				Header(ps)
				EmptyState(EmptySpec{Icon: m.Icon, Title: m.Title, Detail: locales.NotFoundDetail(m.ID)})
			default:
				ps.Sub = locales.Loading()
				Header(ps)
			}
		})
	})
}
