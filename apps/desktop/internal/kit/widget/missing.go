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
	Back    string
	List    string
}

func Missing(c *ui.Context, m MissingSpec) {
	rt := c.Router()
	spec := PageSpec{Icon: m.Icon, Title: m.ID}
	switch {
	case !m.Loaded && m.Offline:
		Header(c, spec)
		detail := m.Error
		if detail == "" {
			detail = locales.OfflineDetail()
		}
		EmptyState(c, EmptySpec{Icon: m.Icon, Title: locales.OfflineTitle(), Detail: detail,
			Action: locales.OpenSettings(), Run: func() { rt.Push(route.Settings()) }})
	case m.Loaded && m.Gone:
		Header(c, spec)
		EmptyState(c, EmptySpec{Icon: m.Icon, Title: m.Title, Detail: locales.NotFoundDetail(m.ID),
			Action: m.Back, Run: func() { rt.Replace(m.List) }})
	default:
		spec.Sub = locales.Loading()
		Header(c, spec)
	}
}
