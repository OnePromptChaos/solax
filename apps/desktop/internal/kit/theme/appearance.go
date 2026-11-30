package theme

import (
	"github.com/egoist/mygo"

	"github.com/austiecodes/solax/apps/desktop/locales"
)

var Appearances = []string{"", "light", "dark"}

func SetAppearance(a string) {
	switch a {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func AppearanceLabel(a string) string {
	switch a {
	case "light":
		return locales.AppearanceLight()
	case "dark":
		return locales.AppearanceDark()
	}
	return locales.AppearanceSystem()
}
