package widget

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type PendingSpec struct {
	Inputs   func() []protocol.PendingInput
	CanSteer func() bool
	ShowFrom bool
	Steer    func(id string)
	Cancel   func(id string)
}

func PendingTray(spec PendingSpec) {
	inputs := ui.NewMemoFunc(func() []protocol.PendingInput {
		if spec.Inputs == nil {
			return nil
		}
		return spec.Inputs()
	}, func(a, b []protocol.PendingInput) bool {
		return slices.Equal(a, b)
	})
	canSteer := func() bool { return spec.CanSteer != nil && spec.CanSteer() }

	ui.Show(func() bool { return len(inputs.Get()) > 0 }, func() {
		ui.Row().Key("staging-tray").Style(
			s.Justify(s.Center), s.Padding(0, Gutter, 8, Gutter), s.NoShrink(true),
		).Children(func() {
			ui.ScrollView().Key("staging-scroll").Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(ReadW), s.MaxHeight(168),
				s.Radius(14), s.BorderWidth(1), s.BorderColor(theme.Divider),
				s.Background(theme.Panel),
			).Children(func() {
				ui.Column().Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(func() {
					ui.Dynamic(func() {
						for _, in := range inputs.Get() {
							pendingRow(in, canSteer, spec)
						}
					})
				})
			})
		})
	})
}

func pendingPreview(in protocol.PendingInput) (preview, tooltip, imageBadge string) {
	preview = strings.Join(strings.Fields(in.Text), " ")
	if preview == "" {
		label := protocol.ImagePromptLabel(in.Text, in.ImageCount)
		return label, label, ""
	}
	tooltip = in.Text
	if in.ImageCount > 0 {
		imageBadge = protocol.ImagePromptLabel("", in.ImageCount)
		tooltip = in.Text + "\n" + imageBadge
	}
	return preview, tooltip, imageBadge
}

func pendingRow(in protocol.PendingInput, canSteer func() bool, spec PendingSpec) {
	steering := in.State == protocol.InputSteering || in.Mode == protocol.ModeSteer
	queued := in.State == protocol.InputQueued
	preview, tooltip, imageBadge := pendingPreview(in)
	ui.Row().Key(in.ID).Style(
		s.Padding(8, 10, 8, 12), s.Gap(8), s.Align(s.Center), s.MinHeight(36),
	).Children(func() {
		if steering {
			StatusIcon("running", false, 11)
			Chip(locales.StagedSteering(), MarkAccent)
		} else {
			ui.Icon(icon.Clock).Style(s.Width(12), s.Height(12), s.TextColor(theme.TextMuted), s.NoShrink(true))
			Chip(locales.StagedQueued(), MarkQuiet)
		}
		if spec.ShowFrom && in.Author == "delegate" {
			Chip(locales.ParentSession(), MarkQuiet)
		}
		if imageBadge != "" {
			Chip(imageBadge, MarkQuiet)
		}
		ui.Text(preview).Tooltip(tooltip).Style(
			theme.FontSize(13), s.TextColor(theme.Text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		if queued && spec.Steer != nil && in.Mode != protocol.ModeSteer {
			id := in.ID
			ui.Show(canSteer, func() {
				ui.ButtonBase().Key("steer").Label(locales.StagedSteerNow()).Style(
					s.Height(24), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.NoShrink(true),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Of(
							faceAttr(pal, pal.Control),
							s.TextColor(pal.Text),
							s.Hover(s.Background(pal.ControlHover)),
							s.Pressed(s.Background(pal.Control.Mix(pal.Card, 0.2))),
						)
					}),
				).Children(func() {
					ui.Text(locales.StagedSteerNow()).Style(theme.FontSize(12), s.FontWeight(500), s.SingleLine(true))
				}).OnClick(func() { spec.Steer(id) })
			})
		}
		if queued && spec.Cancel != nil {
			id := in.ID
			ui.ButtonBase().Key("cancel").Label(locales.StagedCancel()).Tooltip(locales.StagedCancel()).Style(
				s.Width(24), s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(
						s.TextColor(pal.TextMuted),
						s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
					)
				}),
			).Children(func() {
				ui.Icon(icon.Close).Style(s.Width(11), s.Height(11))
			}).OnClick(func() { spec.Cancel(id) })
		}
	})
}
