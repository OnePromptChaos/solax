package theme

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Palette struct {
	Dark bool

	backdrop    s.Color
	Rail        s.Color
	StatusBg    s.Color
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

	Control      s.Color
	ControlHover s.Color

	Accent    s.Color
	Success   s.Color
	Attention s.Color
	Danger    s.Color
	DangerBg  s.Color
	Done      s.Color
	OnDone    s.Color

	Overlay s.Color
	Popover s.Color
	Kbd     s.Color
}

var lightPalette = Palette{
	backdrop:    s.Hex("#eceef4"),
	Rail:        s.Hex("#e4e7ef"),
	StatusBg:    s.Hex("#e4e7ef"),
	Text:        s.Hex("#1d1d1f"),
	TextMuted:   s.Hex("#6e6e78"),
	TextFaint:   s.Hex("#a3a3ad"),
	RowHover:    s.RGBA(0, 0, 0, 0.04),
	RowSelected: s.Hex("#ffffff"),
	RowShadow:   s.RGBA(20, 20, 50, 0.08),

	Card:        s.Hex("#ffffff"),
	cardShadow:  s.RGBA(0, 0, 0, 0.07),
	floatShadow: s.RGBA(20, 20, 40, 0.14),
	Divider:     s.RGBA(0, 0, 0, 0.06),
	Chip:        s.RGBA(0, 0, 0, 0.045),
	Panel:       s.RGBA(0, 0, 0, 0.018),
	Composer:    s.Hex("#ffffff"),

	Control:      s.Hex("#ffffff"),
	ControlHover: s.Hex("#f7f7f9"),

	Accent:    s.Hex("#3b6cf6"),
	Success:   s.Hex("#22863a"),
	Attention: s.Hex("#c27b0f"),
	Danger:    s.Hex("#d93a35"),
	DangerBg:  s.RGBA(217, 58, 53, 0.1),
	Done:      s.Hex("#1d1d1f"),
	OnDone:    s.Hex("#ffffff"),

	Overlay: s.RGBA(10, 10, 30, 0.12),
	Popover: s.Hex("#ffffff"),
	Kbd:     s.RGBA(0, 0, 0, 0.04),
}

var darkPalette = Palette{
	Dark:        true,
	backdrop:    s.Hex("#141418"),
	Rail:        s.Hex("#101014"),
	StatusBg:    s.Hex("#101014"),
	Text:        s.Hex("#ececf0"),
	TextMuted:   s.Hex("#a9a9b4"),
	TextFaint:   s.Hex("#83838f"),
	RowHover:    s.RGBA(255, 255, 255, 0.05),
	RowSelected: s.RGBA(255, 255, 255, 0.10),
	RowShadow:   s.RGBA(0, 0, 0, 0.25),

	Card:        s.Hex("#232328"),
	cardShadow:  s.RGBA(0, 0, 0, 0.35),
	floatShadow: s.RGBA(0, 0, 0, 0.45),
	Divider:     s.RGBA(255, 255, 255, 0.07),
	Chip:        s.RGBA(255, 255, 255, 0.07),
	Panel:       s.RGBA(255, 255, 255, 0.025),
	Composer:    s.RGBA(255, 255, 255, 0.045),

	Control:      s.Hex("#404047"),
	ControlHover: s.Hex("#4a4a52"),

	Accent:    s.Hex("#6b93ff"),
	Success:   s.Hex("#4fd17a"),
	Attention: s.Hex("#f0a33a"),
	Danger:    s.Hex("#ff6961"),
	DangerBg:  s.RGBA(255, 105, 97, 0.14),
	Done:      s.Hex("#ececf0"),
	OnDone:    s.Hex("#161618"),

	Overlay: s.RGBA(0, 0, 0, 0.35),
	Popover: s.Hex("#232327"),
	Kbd:     s.RGBA(255, 255, 255, 0.06),
}

var graphiteLight = Palette{
	backdrop:    s.Hex("#efefef"),
	Rail:        s.Hex("#efefef"),
	StatusBg:    s.Hex("#efefef"),
	Text:        s.Hex("#0d0d0d"),
	TextMuted:   s.Hex("#6b6b6b"),
	TextFaint:   s.Hex("#a1a1a1"),
	RowHover:    s.RGBA(0, 0, 0, 0.04),
	RowSelected: s.RGBA(0, 0, 0, 0.065),
	RowShadow:   s.RGBA(0, 0, 0, 0.06),

	Card:        s.Hex("#ffffff"),
	cardShadow:  s.RGBA(0, 0, 0, 0.05),
	floatShadow: s.RGBA(0, 0, 0, 0.12),
	Divider:     s.RGBA(0, 0, 0, 0.065),
	Chip:        s.RGBA(0, 0, 0, 0.045),
	Panel:       s.RGBA(0, 0, 0, 0.015),
	Composer:    s.Hex("#ffffff"),

	Control:      s.Hex("#ffffff"),
	ControlHover: s.Hex("#f5f5f5"),

	Accent:    s.Hex("#2f6fed"),
	Success:   s.Hex("#1f883d"),
	Attention: s.Hex("#bf7a0f"),
	Danger:    s.Hex("#d1242f"),
	DangerBg:  s.RGBA(209, 36, 47, 0.08),
	Done:      s.Hex("#0d0d0d"),
	OnDone:    s.Hex("#ffffff"),

	Overlay: s.RGBA(0, 0, 0, 0.12),
	Popover: s.Hex("#ffffff"),
	Kbd:     s.RGBA(0, 0, 0, 0.05),
}

var graphiteDark = Palette{
	Dark:        true,
	backdrop:    s.Hex("#121214"),
	Rail:        s.Hex("#121214"),
	StatusBg:    s.Hex("#121214"),
	Text:        s.Hex("#ececec"),
	TextMuted:   s.Hex("#a3a3a3"),
	TextFaint:   s.Hex("#6f6f6f"),
	RowHover:    s.RGBA(255, 255, 255, 0.045),
	RowSelected: s.RGBA(255, 255, 255, 0.085),
	RowShadow:   s.RGBA(0, 0, 0, 0.25),

	Card:        s.Hex("#1a1a1d"),
	cardShadow:  s.RGBA(0, 0, 0, 0.28),
	floatShadow: s.RGBA(0, 0, 0, 0.5),
	Divider:     s.RGBA(255, 255, 255, 0.06),
	Chip:        s.RGBA(255, 255, 255, 0.065),
	Panel:       s.RGBA(255, 255, 255, 0.025),
	Composer:    s.Hex("#222226"),

	Control:      s.Hex("#2e2e2e"),
	ControlHover: s.Hex("#373737"),

	Accent:    s.Hex("#5a95ff"),
	Success:   s.Hex("#4ac26b"),
	Attention: s.Hex("#e3a33a"),
	Danger:    s.Hex("#ff6b6b"),
	DangerBg:  s.RGBA(255, 107, 107, 0.12),
	Done:      s.Hex("#ececec"),
	OnDone:    s.Hex("#181818"),

	Overlay: s.RGBA(0, 0, 0, 0.45),
	Popover: s.Hex("#222222"),
	Kbd:     s.RGBA(255, 255, 255, 0.07),
}

type look struct {
	pal        *Palette
	base, glow ui.LinearGradient
	plain      bool
}

const Default = "graphite"

var Names = []string{"graphite", "paper", "mist", "meadow", "dusk", "tide", "apricot", "aurora", "dune", "petal", "plain"}

var (
	currentTheme = ui.NewSignal(Default)
	darkMode     = ui.NewSignal(false)
)

func Valid(name string) bool {
	_, ok := looks[name]
	return ok
}

func Set(name string) {
	if !Valid(name) {
		name = Default
	}
	currentTheme.Set(name)
}

func Name() string { return currentTheme.Get() }

// SyncDark keeps the palette's light/dark mode in sync with the window theme.
func SyncDark(c *ui.Context) {
	ui.Watch(func() bool { return c.Theme().Dark }, func(dark, _ bool) {
		darkMode.Set(dark)
	})
}

func lookByName(name string, dark bool) *look {
	l, ok := looks[name]
	if !ok {
		l = looks[Default]
	}
	if dark {
		return l[1]
	}
	return l[0]
}

func lookOf(c *ui.Context) *look {
	return lookByName(currentTheme.Get(), c.Theme().Dark)
}

// For returns the active palette and subscribes the current binding to theme and dark-mode changes.
func For() *Palette { return lookByName(currentTheme.Get(), darkMode.Get()).pal }

// ForDark returns the active palette for the given dark mode and subscribes to theme changes.
func ForDark(dark bool) *Palette { return lookByName(currentTheme.Get(), dark).pal }

// Peek returns the active palette for a painter's theme without tracking signals (safe inside Draw).
func Peek(t *ui.Theme) *Palette {
	dark := t != nil && t.Dark
	return lookByName(currentTheme.Peek(), dark).pal
}

// Reactive color accessors for direct use in style attributes (e.g. s.TextColor(theme.Text)).
func Rail() s.Color         { return For().Rail }
func StatusBg() s.Color     { return For().StatusBg }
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
func OnDone() s.Color       { return For().OnDone }
func Overlay() s.Color      { return For().Overlay }
func Popover() s.Color      { return For().Popover }
func Kbd() s.Color          { return For().Kbd }

func Backdrop(row ui.Element) {
	c := ui.Current()
	vib := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		l := lookOf(c)
		if l.plain {
			bg := l.pal.backdrop
			if vib.Get() {
				bg = bg.Alpha(0.82)
			}
			return s.Background(bg)
		}
		base := l.base
		if vib.Get() {
			stops := make([]ui.GradientStop, len(base.Stops))
			for i, st := range base.Stops {
				stops[i] = ui.GradientStop{Color: st.Color.Alpha(0.95), At: st.At}
			}
			base.Stops = stops
		}
		return ui.GradientFill(base)
	}))
	row.Style(s.Dynamic(func() s.Attr {
		l := lookOf(c)
		if l.plain {
			return s.Attr{}
		}
		return ui.GradientFill(l.glow)
	}))
}

type tone struct{ hue, tint, accent float32 }

type wash struct {
	light, dark         []string
	lightGlow, darkGlow s.Color
	tone                tone
}

var washes = map[string]wash{
	"petal": {
		light: []string{"#ebe0f3", "#f3e7f1", "#f7eee4", "#f6efcf"}, lightGlow: s.RGBA(247, 220, 241, 0.75),
		dark: []string{"#240f1d", "#26111a", "#271610"}, darkGlow: s.RGBA(142, 58, 110, 0.3),
		tone: tone{350, 1, 350},
	},
	"mist": {
		light: []string{"#e3e9f4", "#ebeff6", "#f1f2f3", "#f2f1ec"}, lightGlow: s.RGBA(210, 225, 248, 0.75),
		dark: []string{"#0c1628", "#0d1827", "#111b23"}, darkGlow: s.RGBA(46, 91, 166, 0.3),
		tone: tone{255, 1, 255},
	},
	"meadow": {
		light: []string{"#e2eee5", "#ebf2e7", "#f3f2e2", "#f5f0d6"}, lightGlow: s.RGBA(214, 240, 222, 0.75),
		dark: []string{"#081c0d", "#101d0c", "#1b1c0b"}, darkGlow: s.RGBA(6, 113, 50, 0.3),
		tone: tone{140, 1, 140},
	},
	"dusk": {
		light: []string{"#e4dbf3", "#efdeee", "#f6e3dc", "#f7e6cf"}, lightGlow: s.RGBA(246, 206, 222, 0.8),
		dark: []string{"#190f2e", "#260f24", "#2d140b"}, darkGlow: s.RGBA(125, 65, 138, 0.3),
		tone: tone{315, 1, 315},
	},
	"tide": {
		light: []string{"#dbebef", "#e3eff1", "#ecf3f0", "#f2f2e8"}, lightGlow: s.RGBA(194, 232, 238, 0.75),
		dark: []string{"#001b22", "#001e1f", "#0b1e1b"}, darkGlow: s.RGBA(0, 112, 128, 0.3),
		tone: tone{205, 1, 205},
	},
	"apricot": {
		light: []string{"#f5e1d6", "#f8e7dc", "#f8eedf", "#f6f0da"}, lightGlow: s.RGBA(252, 212, 194, 0.78),
		dark: []string{"#2a1207", "#291507", "#25190a"}, darkGlow: s.RGBA(151, 62, 22, 0.3),
		tone: tone{50, 1, 50},
	},
	"aurora": {
		light: []string{"#dbefe8", "#e1ebf2", "#e8e4f4", "#f0e6f1"}, lightGlow: s.RGBA(198, 238, 224, 0.75),
		dark: []string{"#001f13", "#06192b", "#1e122a"}, darkGlow: s.RGBA(0, 115, 75, 0.3),
		tone: tone{170, 1, 170},
	},
	"dune": {
		light: []string{"#ede4d8", "#f1e9de", "#f4eee4", "#f3efe8"}, lightGlow: s.RGBA(242, 222, 194, 0.7),
		dark: []string{"#22190b", "#211a0e", "#201b12"}, darkGlow: s.RGBA(135, 79, 0, 0.3),
		tone: tone{80, 0.7, 80},
	},
	"paper": {
		light: []string{"#f6f6f7", "#f7f7f8", "#f8f8f8"}, lightGlow: s.RGBA(255, 255, 255, 0),
		dark: []string{"#141416", "#151517", "#161618"}, darkGlow: s.RGBA(90, 120, 200, 0.1),
		tone: tone{260, 0, 262},
	},
}

var solid = map[string][2]*Palette{
	"graphite": {&graphiteLight, &graphiteDark},
	"plain":    {&lightPalette, &darkPalette},
}

var looks = func() map[string][2]*look {
	m := map[string][2]*look{}
	for name, pals := range solid {
		m[name] = [2]*look{{pal: pals[0], plain: true}, {pal: pals[1], plain: true}}
	}
	for name, w := range washes {
		var both [2]*look
		for i, dark := range []bool{false, true} {
			hexes, glow := w.light, w.lightGlow
			if dark {
				hexes, glow = w.dark, w.darkGlow
			}
			stops := make([]ui.GradientStop, len(hexes))
			for j, h := range hexes {
				stops[j] = ui.GradientStop{Color: s.Hex(h), At: float32(j) / float32(len(hexes)-1)}
			}
			both[i] = &look{
				pal:  tinted(toneColors(w.tone, dark)),
				base: ui.LinearGradient{Angle: 180, Oklab: true, Stops: stops},
				glow: ui.LinearGradient{Angle: 225, Oklab: true, Stops: []ui.GradientStop{{Color: glow, At: 0}, {Color: glow.Alpha(0), At: 0.5}}},
			}
		}
		m[name] = both
	}
	return m
}()

func toneColors(t tone, dark bool) (bg, fg, accent s.Color) {
	tint := func(l, c float32) s.Color { return s.Oklch(l, c*t.tint, t.hue) }
	if dark {
		return tint(0.255, 0.02), tint(0.92, 0.015), s.Oklch(0.74, 0.13, t.accent)
	}
	paper := 0.978 + 0.022*max(0, 1-t.tint/0.5)
	return tint(paper, 0.012), tint(0.28, 0.03), s.Oklch(0.55, 0.13, t.accent)
}

func tinted(bg, fg, accent s.Color) *Palette {
	p := lightPalette
	if l, _, _ := oklch(bg); l < 0.5 {
		p = darkPalette
	}
	white := s.Hex("#ffffff")
	p.Card = bg
	p.Text, p.TextMuted, p.TextFaint = fg, fg.Mix(bg, 0.38), fg.Mix(bg, 0.56)
	p.Done, p.OnDone = fg, bg
	p.Accent = accent
	if p.Dark {
		p.Rail = bg.Mix(s.Hex("#000000"), 0.22)
		p.StatusBg = bg.Mix(s.Hex("#000000"), 0.26)
		p.Popover = bg.Mix(white, 0.04)
	} else {
		p.Rail = bg.Mix(fg, 0.035)
		p.StatusBg = bg.Mix(fg, 0.035)
		p.RowSelected = bg.Mix(white, 0.5)
		p.Popover = bg.Mix(white, 0.6)
	}
	return &p
}

func oklch(c s.Color) (l, ch, h float32) {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	r, g, b := lin(c.R), lin(c.G), lin(c.B)
	lc := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	mc := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	sc := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	L := 0.2104542553*lc + 0.7936177850*mc - 0.0040720468*sc
	A := 1.9779984951*lc - 2.4285922050*mc + 0.4505937099*sc
	B := 0.0259040371*lc + 0.7827717662*mc - 0.8086757660*sc
	hue := math.Mod(math.Atan2(B, A)*180/math.Pi+360, 360)
	return float32(L), float32(math.Hypot(A, B)), float32(hue)
}

func UI(base *ui.Theme, pal *Palette) *ui.Theme {
	t := *base
	t.Background = pal.Card
	t.Text = pal.Text
	t.TextMuted = pal.TextMuted
	t.Accent = pal.Accent
	t.AccentText = s.Hex("#ffffff")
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
	t.InverseText = pal.OnDone
	return &t
}

func PaneCard() s.Attr {
	return s.Dynamic(func() s.Attr {
		pal := For()
		return s.Of(
			s.Radius(10),
			s.Background(pal.Card),
			s.BorderWidth(1),
			s.BorderColor(pal.Divider),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: pal.cardShadow}),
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
