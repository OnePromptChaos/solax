package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Palette struct {
	Dark bool

	backdrop    s.Color
	Chrome      s.Color
	ActiveTab   s.Color
	Text        s.Color
	TextMuted   s.Color
	TextFaint   s.Color
	RowHover    s.Color
	RowSelected s.Color
	RowShadow   s.Color

	Card        s.Color
	cardShadow  s.Color
	floatShadow s.Color
	Divider     s.Color
	Chip        s.Color
	Panel       s.Color
	Composer    s.Color

	Primary      s.Color
	OnPrimary    s.Color
	Control      s.Color
	ControlHover s.Color

	Accent    s.Color
	Success   s.Color
	Attention s.Color
	Danger    s.Color
	DangerBg  s.Color
	Done      s.Color
	OnSolid   s.Color

	Overlay s.Color
	Popover s.Color
	Kbd     s.Color
}

var githubLight = Palette{
	backdrop:    s.Hex("#f6f8fa"),
	Chrome:      s.Hex("#ffffff"),
	ActiveTab:   s.Hex("#ddf4ff"),
	Text:        s.Hex("#1f2328"),
	TextMuted:   s.Hex("#59636e"),
	TextFaint:   s.Hex("#6e7781"),
	RowHover:    s.Hex("#eff2f5"),
	RowSelected: s.Hex("#ddf4ff"),
	RowShadow:   s.RGBA(31, 35, 40, 0.06),

	Card:        s.Hex("#ffffff"),
	cardShadow:  s.RGBA(31, 35, 40, 0.08),
	floatShadow: s.RGBA(31, 35, 40, 0.14),
	Divider:     s.Hex("#d1d9e0"),
	Chip:        s.Hex("#eff2f5"),
	Panel:       s.Hex("#f6f8fa"),
	Composer:    s.Hex("#ffffff"),

	Primary:      s.Hex("#1f2328"),
	OnPrimary:    s.Hex("#ffffff"),
	Control:      s.Hex("#f6f8fa"),
	ControlHover: s.Hex("#eff2f5"),

	Accent:    s.Hex("#0969da"),
	Success:   s.Hex("#1a7f37"),
	Attention: s.Hex("#9a6700"),
	Danger:    s.Hex("#cf222e"),
	DangerBg:  s.Hex("#ffebe9"),
	Done:      s.Hex("#1f2328"),
	OnSolid:   s.Hex("#ffffff"),

	Overlay: s.RGBA(31, 35, 40, 0.2),
	Popover: s.Hex("#ffffff"),
	Kbd:     s.Hex("#eff2f5"),
}

var githubDark = Palette{
	Dark:        true,
	backdrop:    s.Hex("#010409"),
	Chrome:      s.Hex("#0d1117"),
	ActiveTab:   s.Hex("#1b3351"),
	Text:        s.Hex("#f0f6fc"),
	TextMuted:   s.Hex("#b1bac4"),
	TextFaint:   s.Hex("#9198a1"),
	RowHover:    s.Hex("#212830"),
	RowSelected: s.Hex("#1b3351"),
	RowShadow:   s.RGBA(0, 0, 0, 0.25),

	Card:        s.Hex("#0d1117"),
	cardShadow:  s.RGBA(0, 0, 0, 0.35),
	floatShadow: s.RGBA(0, 0, 0, 0.45),
	Divider:     s.Hex("#3d444d"),
	Chip:        s.Hex("#212830"),
	Panel:       s.Hex("#151b23"),
	Composer:    s.Hex("#151b23"),

	Primary:      s.Hex("#f0f6fc"),
	OnPrimary:    s.Hex("#0d1117"),
	Control:      s.Hex("#212830"),
	ControlHover: s.Hex("#2a313c"),

	Accent:    s.Hex("#58a6ff"),
	Success:   s.Hex("#3fb950"),
	Attention: s.Hex("#d29922"),
	Danger:    s.Hex("#ff7b72"),
	DangerBg:  s.Hex("#3c171d"),
	Done:      s.Hex("#f0f6fc"),
	OnSolid:   s.Hex("#0d1117"),

	Overlay: s.RGBA(1, 4, 9, 0.55),
	Popover: s.Hex("#151b23"),
	Kbd:     s.Hex("#262c36"),
}

var vscodeLight = Palette{
	backdrop:    s.Hex("#fafafd"),
	Chrome:      s.Hex("#fafafd"),
	ActiveTab:   s.Hex("#ffffff"),
	Text:        s.Hex("#202020"),
	TextMuted:   s.Hex("#606060"),
	TextFaint:   s.Hex("#707070"),
	RowHover:    s.Hex("#00000014"),
	RowSelected: s.Hex("#00000025"),
	RowShadow:   s.RGBA(0, 0, 0, 0.06),

	Card:        s.Hex("#ffffff"),
	cardShadow:  s.RGBA(0, 0, 0, 0.05),
	floatShadow: s.RGBA(0, 0, 0, 0.12),
	Divider:     s.Hex("#e4e5e6"),
	Chip:        s.Hex("#ececec"),
	Panel:       s.Hex("#fafafd"),
	Composer:    s.Hex("#f7f7fa"),

	Primary:      s.Hex("#0069cc"),
	OnPrimary:    s.Hex("#ffffff"),
	Control:      s.Hex("#ffffff"),
	ControlHover: s.Hex("#f2f3f4"),

	Accent:    s.Hex("#0069cc"),
	Success:   s.Hex("#587c0c"),
	Attention: s.Hex("#667309"),
	Danger:    s.Hex("#ad0707"),
	DangerBg:  s.Hex("#fdeded"),
	Done:      s.Hex("#202020"),
	OnSolid:   s.Hex("#ffffff"),

	Overlay: s.RGBA(0, 0, 0, 0.16),
	Popover: s.Hex("#fafafd"),
	Kbd:     s.Hex("#eaeaea"),
}

var vscodeDark = Palette{
	Dark:        true,
	backdrop:    s.Hex("#191a1b"),
	Chrome:      s.Hex("#191a1b"),
	ActiveTab:   s.Hex("#121314"),
	Text:        s.Hex("#bfbfbf"),
	TextMuted:   s.Hex("#a8a9aa"),
	TextFaint:   s.Hex("#8c8c8c"),
	RowHover:    s.Hex("#ffffff14"),
	RowSelected: s.Hex("#ffffff22"),
	RowShadow:   s.RGBA(0, 0, 0, 0.25),

	Card:        s.Hex("#121314"),
	cardShadow:  s.RGBA(0, 0, 0, 0.28),
	floatShadow: s.RGBA(0, 0, 0, 0.5),
	Divider:     s.Hex("#2a2b2c"),
	Chip:        s.Hex("#242526"),
	Panel:       s.Hex("#191a1b"),
	Composer:    s.Hex("#202122"),

	Primary:      s.Hex("#297aa0"),
	OnPrimary:    s.Hex("#ffffff"),
	Control:      s.Hex("#191a1b"),
	ControlHover: s.Hex("#242526"),

	Accent:    s.Hex("#48a0c7"),
	Success:   s.Hex("#73c991"),
	Attention: s.Hex("#e5ba7d"),
	Danger:    s.Hex("#f48771"),
	DangerBg:  s.Hex("#3a1d1d"),
	Done:      s.Hex("#bfbfbf"),
	OnSolid:   s.Hex("#121314"),

	Overlay: s.RGBA(0, 0, 0, 0.5),
	Popover: s.Hex("#202122"),
	Kbd:     s.Hex("#262626"),
}

const (
	GitHub  = "github"
	VSCode  = "vscode"
	Default = GitHub
)

var Names = []string{GitHub, VSCode}

var palettes = map[string]struct{ light, dark *Palette }{
	GitHub: {&githubLight, &githubDark},
	VSCode: {&vscodeLight, &vscodeDark},
}

var (
	currentTheme = ui.NewSignal(Default)
	darkMode     = ui.NewSignal(false)
)

func Label(name string) string {
	if name == VSCode {
		return "VS Code Default"
	}
	return "GitHub"
}

func Valid(name string) bool {
	_, ok := palettes[name]
	return ok
}

func Set(name string) {
	if !Valid(name) {
		name = Default
	}
	currentTheme.Set(name)
}

func Name() string { return currentTheme.Get() }

func SyncDark(c *ui.Context) {
	ui.Watch(func() bool { return c.Theme().Dark }, func(dark, _ bool) {
		darkMode.Set(dark)
	})
}

func palette(name string, dark bool) *Palette {
	pair, ok := palettes[name]
	if !ok {
		pair = palettes[Default]
	}
	if dark {
		return pair.dark
	}
	return pair.light
}

func For() *Palette { return ForDark(darkMode.Get()) }

func ForDark(dark bool) *Palette { return palette(currentTheme.Get(), dark) }

func Peek(t *ui.Theme) *Palette {
	return palette(currentTheme.Peek(), t != nil && t.Dark)
}

func Chrome() s.Color       { return For().Chrome }
func Backdrop() s.Color     { return For().backdrop }
func Text() s.Color         { return For().Text }
func TextMuted() s.Color    { return For().TextMuted }
func TextFaint() s.Color    { return For().TextFaint }
func RowHover() s.Color     { return For().RowHover }
func RowSelected() s.Color  { return For().RowSelected }
func RowShadow() s.Color    { return For().RowShadow }
func Card() s.Color         { return For().Card }
func Divider() s.Color      { return For().Divider }
func Chip() s.Color         { return For().Chip }
func Panel() s.Color        { return For().Panel }
func Composer() s.Color     { return For().Composer }
func Control() s.Color      { return For().Control }
func ControlHover() s.Color { return For().ControlHover }
func Accent() s.Color       { return For().Accent }
func Success() s.Color      { return For().Success }
func Attention() s.Color    { return For().Attention }
func Danger() s.Color       { return For().Danger }
func DangerBg() s.Color     { return For().DangerBg }
func Done() s.Color         { return For().Done }
func Overlay() s.Color      { return For().Overlay }
func Popover() s.Color      { return For().Popover }
func Kbd() s.Color          { return For().Kbd }

func UI(base *ui.Theme, pal *Palette) *ui.Theme {
	t := *base
	t.FontSize = float32(BaseFontSize())
	t.Background = pal.Card
	t.Text = pal.Text
	t.TextMuted = pal.TextMuted
	t.Accent = pal.Accent
	t.AccentText = pal.OnSolid
	t.AccentHover = pal.Accent.Mix(pal.Text, 0.12)
	t.AccentPressed = pal.Accent.Mix(pal.Text, 0.24)
	t.InactiveAccent = pal.TextMuted
	t.Focus = pal.Accent.Alpha(0.55)
	t.Selection = pal.Accent.Alpha(0.25)
	t.Border = pal.Divider
	t.BorderStrong = pal.Text.Alpha(0.1)
	t.Surface = pal.Control
	t.SurfaceHover = pal.ControlHover
	t.SurfacePressed = pal.ControlHover.Mix(pal.Text, 0.06)
	t.Success = pal.Success
	t.Warning = pal.Attention
	t.Danger = pal.Danger
	t.Inverse = pal.Done
	t.InverseText = pal.OnSolid
	return &t
}

func PaneCard(fill func() s.Color) s.Attr {
	scale := ui.Current().Scale()
	return s.Dynamic(func() s.Attr {
		pal := For()
		return s.Of(
			s.Radius(6),
			s.Background(fill()),
			s.BorderWidth(1/scale.Get()),
			s.BorderColor(pal.Text.Alpha(0.11)),
		)
	})
}

func Floating() s.Attr {
	return s.Dynamic(func() s.Attr {
		pal := For()
		return s.Of(
			s.BorderWidth(1),
			s.BorderColor(pal.Text.Alpha(0.1)),
			s.Shadow(
				s.BoxShadow{Y: 1, Blur: 3, Color: pal.cardShadow},
				s.BoxShadow{Y: 16, Blur: 48, Color: pal.floatShadow},
			),
		)
	})
}
