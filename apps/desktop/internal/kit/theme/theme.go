package theme

import (
	"math"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

type Palette struct {
	Dark bool

	backdrop    ui.Color
	Text        ui.Color
	TextMuted   ui.Color
	TextFaint   ui.Color
	RowHover    ui.Color
	RowSelected ui.Color
	RowShadow   ui.Color

	Card        ui.Color
	cardShadow  ui.Color
	floatShadow ui.Color
	Divider     ui.Color
	Chip        ui.Color
	Panel       ui.Color
	Composer    ui.Color

	Control      ui.Color
	ControlHover ui.Color

	Accent    ui.Color
	Success   ui.Color
	Attention ui.Color
	Danger    ui.Color
	DangerBg  ui.Color
	Done      ui.Color
	OnDone    ui.Color

	Overlay ui.Color
	Popover ui.Color
	Kbd     ui.Color
}

var lightPalette = Palette{
	backdrop:    ui.Hex("#eceef4"),
	Text:        ui.Hex("#1d1d1f"),
	TextMuted:   ui.Hex("#6e6e78"),
	TextFaint:   ui.Hex("#a3a3ad"),
	RowHover:    ui.RGBA(0, 0, 0, 0.04),
	RowSelected: ui.Hex("#ffffff"),
	RowShadow:   ui.RGBA(20, 20, 50, 0.08),

	Card:        ui.Hex("#ffffff"),
	cardShadow:  ui.RGBA(0, 0, 0, 0.07),
	floatShadow: ui.RGBA(20, 20, 40, 0.14),
	Divider:     ui.RGBA(0, 0, 0, 0.06),
	Chip:        ui.RGBA(0, 0, 0, 0.045),
	Panel:       ui.RGBA(0, 0, 0, 0.018),
	Composer:    ui.Hex("#ffffff"),

	Control:      ui.Hex("#ffffff"),
	ControlHover: ui.Hex("#f7f7f9"),

	Accent:    ui.Hex("#3b6cf6"),
	Success:   ui.Hex("#22863a"),
	Attention: ui.Hex("#c27b0f"),
	Danger:    ui.Hex("#d93a35"),
	DangerBg:  ui.RGBA(217, 58, 53, 0.1),
	Done:      ui.Hex("#1d1d1f"),
	OnDone:    ui.Hex("#ffffff"),

	Overlay: ui.RGBA(10, 10, 30, 0.12),
	Popover: ui.Hex("#ffffff"),
	Kbd:     ui.RGBA(0, 0, 0, 0.04),
}

var darkPalette = Palette{
	Dark:        true,
	backdrop:    ui.Hex("#141418"),
	Text:        ui.Hex("#ececf0"),
	TextMuted:   ui.Hex("#a9a9b4"),
	TextFaint:   ui.Hex("#83838f"),
	RowHover:    ui.RGBA(255, 255, 255, 0.05),
	RowSelected: ui.RGBA(255, 255, 255, 0.10),
	RowShadow:   ui.RGBA(0, 0, 0, 0.25),

	Card:        ui.Hex("#232328"),
	cardShadow:  ui.RGBA(0, 0, 0, 0.35),
	floatShadow: ui.RGBA(0, 0, 0, 0.45),
	Divider:     ui.RGBA(255, 255, 255, 0.07),
	Chip:        ui.RGBA(255, 255, 255, 0.07),
	Panel:       ui.RGBA(255, 255, 255, 0.025),
	Composer:    ui.RGBA(255, 255, 255, 0.045),

	Control:      ui.Hex("#404047"),
	ControlHover: ui.Hex("#4a4a52"),

	Accent:    ui.Hex("#6b93ff"),
	Success:   ui.Hex("#4fd17a"),
	Attention: ui.Hex("#f0a33a"),
	Danger:    ui.Hex("#ff6961"),
	DangerBg:  ui.RGBA(255, 105, 97, 0.14),
	Done:      ui.Hex("#ececf0"),
	OnDone:    ui.Hex("#161618"),

	Overlay: ui.RGBA(0, 0, 0, 0.35),
	Popover: ui.Hex("#232327"),
	Kbd:     ui.RGBA(255, 255, 255, 0.06),
}

var graphiteLight = Palette{
	backdrop:    ui.Hex("#f5f5f5"),
	Text:        ui.Hex("#0d0d0d"),
	TextMuted:   ui.Hex("#6b6b6b"),
	TextFaint:   ui.Hex("#a1a1a1"),
	RowHover:    ui.RGBA(0, 0, 0, 0.04),
	RowSelected: ui.RGBA(0, 0, 0, 0.065),
	RowShadow:   ui.RGBA(0, 0, 0, 0.06),

	Card:        ui.Hex("#ffffff"),
	cardShadow:  ui.RGBA(0, 0, 0, 0.06),
	floatShadow: ui.RGBA(0, 0, 0, 0.12),
	Divider:     ui.RGBA(0, 0, 0, 0.08),
	Chip:        ui.RGBA(0, 0, 0, 0.045),
	Panel:       ui.RGBA(0, 0, 0, 0.015),
	Composer:    ui.Hex("#ffffff"),

	Control:      ui.Hex("#ffffff"),
	ControlHover: ui.Hex("#f5f5f5"),

	Accent:    ui.Hex("#2f6fed"),
	Success:   ui.Hex("#1f883d"),
	Attention: ui.Hex("#bf7a0f"),
	Danger:    ui.Hex("#d1242f"),
	DangerBg:  ui.RGBA(209, 36, 47, 0.08),
	Done:      ui.Hex("#0d0d0d"),
	OnDone:    ui.Hex("#ffffff"),

	Overlay: ui.RGBA(0, 0, 0, 0.12),
	Popover: ui.Hex("#ffffff"),
	Kbd:     ui.RGBA(0, 0, 0, 0.05),
}

var graphiteDark = Palette{
	Dark:        true,
	backdrop:    ui.Hex("#1f1f1f"),
	Text:        ui.Hex("#ececec"),
	TextMuted:   ui.Hex("#a3a3a3"),
	TextFaint:   ui.Hex("#6f6f6f"),
	RowHover:    ui.RGBA(255, 255, 255, 0.045),
	RowSelected: ui.RGBA(255, 255, 255, 0.08),
	RowShadow:   ui.RGBA(0, 0, 0, 0.25),

	Card:        ui.Hex("#181818"),
	cardShadow:  ui.RGBA(0, 0, 0, 0.35),
	floatShadow: ui.RGBA(0, 0, 0, 0.5),
	Divider:     ui.RGBA(255, 255, 255, 0.075),
	Chip:        ui.RGBA(255, 255, 255, 0.065),
	Panel:       ui.RGBA(255, 255, 255, 0.02),
	Composer:    ui.Hex("#212121"),

	Control:      ui.Hex("#2e2e2e"),
	ControlHover: ui.Hex("#373737"),

	Accent:    ui.Hex("#5a95ff"),
	Success:   ui.Hex("#4ac26b"),
	Attention: ui.Hex("#e3a33a"),
	Danger:    ui.Hex("#ff6b6b"),
	DangerBg:  ui.RGBA(255, 107, 107, 0.12),
	Done:      ui.Hex("#ececec"),
	OnDone:    ui.Hex("#181818"),

	Overlay: ui.RGBA(0, 0, 0, 0.45),
	Popover: ui.Hex("#222222"),
	Kbd:     ui.RGBA(255, 255, 255, 0.07),
}

type look struct {
	pal        *Palette
	base, glow ui.LinearGradient
	plain      bool
}

const Default = "graphite"

var Names = []string{"graphite", "paper", "mist", "meadow", "dusk", "tide", "apricot", "aurora", "dune", "petal", "plain"}

var currentTheme atomic.Pointer[string]

func Valid(name string) bool {
	_, ok := looks[name]
	return ok
}

func Set(name string) {
	if !Valid(name) {
		name = Default
	}
	currentTheme.Store(&name)
}

func lookOf(c *ui.Context) *look {
	name := Default
	if p := currentTheme.Load(); p != nil {
		name = *p
	}
	l := looks[name]
	if c.Theme().Dark {
		return l[1]
	}
	return l[0]
}

func For(c *ui.Context) *Palette { return lookOf(c).pal }

func Backdrop(c *ui.Context, row ui.Element) {
	l := lookOf(c)
	if l.plain {
		bg := l.pal.backdrop
		if c.Vibrancy() {
			bg = bg.Alpha(0.82)
		}
		c.Root().Background(bg)
		return
	}
	base := l.base
	if c.Vibrancy() {
		stops := make([]ui.GradientStop, len(base.Stops))
		for i, st := range base.Stops {
			stops[i] = ui.GradientStop{Color: st.Color.Alpha(0.95), At: st.At}
		}
		base.Stops = stops
	}
	c.Root().LinearGradient(base)
	row.LinearGradient(l.glow)
}

type tone struct{ hue, tint, accent float32 }

type wash struct {
	light, dark         []string
	lightGlow, darkGlow ui.Color
	tone                tone
}

var washes = map[string]wash{
	"petal": {
		light: []string{"#ebe0f3", "#f3e7f1", "#f7eee4", "#f6efcf"}, lightGlow: ui.RGBA(247, 220, 241, 0.75),
		dark: []string{"#240f1d", "#26111a", "#271610"}, darkGlow: ui.RGBA(142, 58, 110, 0.3),
		tone: tone{350, 1, 350},
	},
	"mist": {
		light: []string{"#e3e9f4", "#ebeff6", "#f1f2f3", "#f2f1ec"}, lightGlow: ui.RGBA(210, 225, 248, 0.75),
		dark: []string{"#0c1628", "#0d1827", "#111b23"}, darkGlow: ui.RGBA(46, 91, 166, 0.3),
		tone: tone{255, 1, 255},
	},
	"meadow": {
		light: []string{"#e2eee5", "#ebf2e7", "#f3f2e2", "#f5f0d6"}, lightGlow: ui.RGBA(214, 240, 222, 0.75),
		dark: []string{"#081c0d", "#101d0c", "#1b1c0b"}, darkGlow: ui.RGBA(6, 113, 50, 0.3),
		tone: tone{140, 1, 140},
	},
	"dusk": {
		light: []string{"#e4dbf3", "#efdeee", "#f6e3dc", "#f7e6cf"}, lightGlow: ui.RGBA(246, 206, 222, 0.8),
		dark: []string{"#190f2e", "#260f24", "#2d140b"}, darkGlow: ui.RGBA(125, 65, 138, 0.3),
		tone: tone{315, 1, 315},
	},
	"tide": {
		light: []string{"#dbebef", "#e3eff1", "#ecf3f0", "#f2f2e8"}, lightGlow: ui.RGBA(194, 232, 238, 0.75),
		dark: []string{"#001b22", "#001e1f", "#0b1e1b"}, darkGlow: ui.RGBA(0, 112, 128, 0.3),
		tone: tone{205, 1, 205},
	},
	"apricot": {
		light: []string{"#f5e1d6", "#f8e7dc", "#f8eedf", "#f6f0da"}, lightGlow: ui.RGBA(252, 212, 194, 0.78),
		dark: []string{"#2a1207", "#291507", "#25190a"}, darkGlow: ui.RGBA(151, 62, 22, 0.3),
		tone: tone{50, 1, 50},
	},
	"aurora": {
		light: []string{"#dbefe8", "#e1ebf2", "#e8e4f4", "#f0e6f1"}, lightGlow: ui.RGBA(198, 238, 224, 0.75),
		dark: []string{"#001f13", "#06192b", "#1e122a"}, darkGlow: ui.RGBA(0, 115, 75, 0.3),
		tone: tone{170, 1, 170},
	},
	"dune": {
		light: []string{"#ede4d8", "#f1e9de", "#f4eee4", "#f3efe8"}, lightGlow: ui.RGBA(242, 222, 194, 0.7),
		dark: []string{"#22190b", "#211a0e", "#201b12"}, darkGlow: ui.RGBA(135, 79, 0, 0.3),
		tone: tone{80, 0.7, 80},
	},
	"paper": {
		light: []string{"#f6f6f7", "#f7f7f8", "#f8f8f8"}, lightGlow: ui.RGBA(255, 255, 255, 0),
		dark: []string{"#141416", "#151517", "#161618"}, darkGlow: ui.RGBA(90, 120, 200, 0.1),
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
				stops[j] = ui.GradientStop{Color: ui.Hex(h), At: float32(j) / float32(len(hexes)-1)}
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

func toneColors(t tone, dark bool) (bg, fg, accent ui.Color) {
	tint := func(l, c float32) ui.Color { return ui.Oklch(l, c*t.tint, t.hue) }
	if dark {
		return tint(0.255, 0.02), tint(0.92, 0.015), ui.Oklch(0.74, 0.13, t.accent)
	}
	paper := 0.978 + 0.022*max(0, 1-t.tint/0.5)
	return tint(paper, 0.012), tint(0.28, 0.03), ui.Oklch(0.55, 0.13, t.accent)
}

func tinted(bg, fg, accent ui.Color) *Palette {
	p := lightPalette
	if l, _, _ := oklch(bg); l < 0.5 {
		p = darkPalette
	}
	white := ui.Hex("#ffffff")
	p.Card = bg
	p.Text, p.TextMuted, p.TextFaint = fg, fg.Mix(bg, 0.38), fg.Mix(bg, 0.56)
	p.Done, p.OnDone = fg, bg
	p.Accent = accent
	if p.Dark {
		p.Popover = bg.Mix(white, 0.04)
	} else {
		p.RowSelected = bg.Mix(white, 0.5)
		p.Popover = bg.Mix(white, 0.6)
	}
	return &p
}

func oklch(c ui.Color) (l, ch, h float32) {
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

func UI(c *ui.Context, pal *Palette) *ui.Theme {
	t := *c.Theme()
	t.Background = pal.Card
	t.Text = pal.Text
	t.TextMuted = pal.TextMuted
	t.Accent = pal.Accent
	t.AccentText = ui.Hex("#ffffff")
	t.Selection = pal.Accent.Alpha(0.25)
	t.Border = pal.Divider
	t.Surface = pal.Control
	t.SurfaceHover = pal.ControlHover
	t.SurfacePressed = pal.ControlHover.Mix(pal.Text, 0.06)
	t.Success = pal.Success
	t.Warning = pal.Attention
	t.Danger = pal.Danger
	return &t
}

func Floating(e ui.Element, pal *Palette) ui.Element {
	return e.Border(1, pal.Text.Alpha(0.1)).Shadow(0, 1, 3, 0, pal.cardShadow).Shadow(0, 16, 48, 0, pal.floatShadow)
}
