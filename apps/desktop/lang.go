package main

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"github.com/austiecodes/solax/apps/desktop/internal/data/profile"
	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

func errText(err error) string {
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

const langSystem = ""

func languages() []string { return []string{langSystem, "en", "zh-Hans"} }

func languageLabel(tag string) string {
	if tag == langSystem {
		return locales.LanguageSystem()
	}
	return i18n.Autonym(tag)
}

func (d *desktop) setLanguage(tag string) {
	d.lang = tag
	if d.win != nil {
		mygo.App.SetLocale(tag)
	}
}

func (d *desktop) localeChanged() {
	mygo.App.SetMenu(d.menu())
}
