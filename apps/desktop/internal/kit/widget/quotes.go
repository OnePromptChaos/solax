package widget

import (
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

// CodeQuote represents a selected code reference attached to a composer draft.
type CodeQuote struct {
	ID        string
	MachineID string
	FilePath  string
	RelPath   string
	Language  string
	StartLine int // 1-based inclusive
	EndLine   int // 1-based inclusive
	Text      string
}

// DisplayPath returns RelPath when non-empty, or FilePath otherwise.
func (q CodeQuote) DisplayPath() string {
	if p := strings.TrimSpace(q.RelPath); p != "" {
		return p
	}
	return strings.TrimSpace(q.FilePath)
}

// Label returns a short chip label with the file basename and optional line range.
func (q CodeQuote) Label() string {
	disp := q.DisplayPath()
	name := disp
	if disp != "" {
		norm := strings.ReplaceAll(disp, "\\", "/")
		base := path.Base(norm)
		if base != "" && base != "." && base != "/" {
			name = base
		}
	}
	return formatLineSuffix(name, q.StartLine, q.EndLine)
}

func quoteHeader(q CodeQuote) string {
	return formatLineSuffix(q.DisplayPath(), q.StartLine, q.EndLine)
}

func formatLineSuffix(base string, startLine, endLine int) string {
	if startLine <= 0 {
		return base
	}
	if endLine > startLine {
		if base == "" {
			return fmt.Sprintf("L%d-L%d", startLine, endLine)
		}
		return fmt.Sprintf("%s:%d-%d", base, startLine, endLine)
	}
	if base == "" {
		return fmt.Sprintf("L%d", startLine)
	}
	return fmt.Sprintf("%s:%d", base, startLine)
}

// FormatCodeQuotes renders attached code quotes as fenced Markdown blocks before body.
func FormatCodeQuotes(quotes []CodeQuote, body string) string {
	trimmed := strings.TrimSpace(body)
	if len(quotes) == 0 {
		return trimmed
	}
	var b strings.Builder
	for i, q := range quotes {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if header := quoteHeader(q); header != "" {
			b.WriteByte('`')
			b.WriteString(header)
			b.WriteString("`\n")
		}
		fence := backtickFence(q.Text)
		b.WriteString(fence)
		b.WriteString(strings.TrimSpace(q.Language))
		b.WriteByte('\n')
		if q.Text != "" {
			b.WriteString(q.Text)
			if !strings.HasSuffix(q.Text, "\n") {
				b.WriteByte('\n')
			}
		}
		b.WriteString(fence)
	}
	if trimmed != "" {
		b.WriteString("\n\n")
		b.WriteString(trimmed)
	}
	return b.String()
}

func backtickFence(text string) string {
	longest := 0
	run := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	n := max(3, longest+1)
	return strings.Repeat("`", n)
}

func quoteTooltip(q CodeQuote) string {
	header := quoteHeader(q)
	preview := quotePreview(q.Text, 4)
	switch {
	case header == "":
		return preview
	case preview == "":
		return header
	default:
		return header + "\n" + preview
	}
}

func quotePreview(text string, maxLines int) string {
	if text == "" || maxLines <= 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
	truncated := len(lines) > maxLines
	if truncated {
		lines = lines[:maxLines]
	}
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		if utf8.RuneCountInString(line) > 100 {
			runes := []rune(line)
			line = string(runes[:100]) + "…"
		}
		lines[i] = line
	}
	out := strings.Join(lines, "\n")
	if truncated {
		out += "\n…"
	}
	return out
}

// CodeQuoteStrip renders a wrapping row of attached code reference chips inside a composer.
func CodeQuoteStrip(quotes func() []CodeQuote, onOpen func(CodeQuote), onRemove func(id string)) {
	if quotes == nil {
		return
	}
	hasQuotes := ui.NewMemo(func() bool { return len(quotes()) > 0 })
	ui.Show(hasQuotes.Get, func() {
		ui.Row().Key("code-quotes").Style(
			s.Padding(10, 14, 0, 14), s.Gap(6), s.Wrap(true), s.Align(s.Center),
		).Children(func() {
			ui.Dynamic(func() {
				for _, q := range quotes() {
					item := q
					codeQuoteChip(item, onOpen, onRemove)
				}
			})
		})
	})
}

func codeQuoteChip(q CodeQuote, onOpen func(CodeQuote), onRemove func(id string)) {
	label := q.Label()
	tip := quoteTooltip(q)
	ui.Row().Key("quote-"+q.ID).Style(
		s.Height(24), s.Radius(6), s.BorderWidth(1), s.Align(s.Center),
		s.Overflow(s.Clip), s.MaxWidth(280),
		s.Background(theme.Chip), s.BorderColor(theme.Divider),
	).Children(func() {
		openAttrs := []s.Attr{
			s.Height(s.Fill), s.Padding(0, 6, 0, 7), s.Gap(5), s.Align(s.Center),
			s.MinWidth(0), s.Shrink(1), s.Background(s.Transparent),
		}
		if onRemove != nil {
			openAttrs = append(openAttrs, s.Padding(0, 4, 0, 7))
		}
		if onOpen != nil {
			openAttrs = append(openAttrs,
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					pal := theme.For()
					return s.Of(s.Hover(s.Background(pal.RowHover)), s.Pressed(s.Background(pal.RowSelected)))
				}),
			)
		}
		openBtn := ui.ButtonBase().Key("quote-open-"+q.ID).Label(label).Tooltip(tip).Style(openAttrs...)
		if onOpen != nil {
			openBtn.OnClick(func() { onOpen(q) })
		}
		openBtn.Children(func() {
			ui.Icon(icon.Doc).Style(s.Width(11), s.Height(11), s.TextColor(theme.TextMuted), s.NoShrink(true))
			ui.Text(label).Style(
				s.Font("monospace"), theme.FontSize(11.5), s.TextColor(theme.Text),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		})

		if onRemove != nil {
			ui.ButtonBase().Key("quote-remove-"+q.ID).
				Label(locales.Close()+" "+label).
				Tooltip(locales.Close()).
				Style(
					s.Width(18), s.Height(18), s.Margin(0, 3, 0, 0), s.Radius(4),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Background(s.Transparent), s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Of(
							s.TextColor(pal.TextFaint),
							s.Hover(s.Background(pal.RowHover), s.TextColor(pal.Text)),
							s.Pressed(s.Background(pal.RowSelected), s.TextColor(pal.Text)),
						)
					}),
				).
				OnClick(func() { onRemove(q.ID) }).
				Children(func() {
					ui.Icon(icon.Close).Style(s.Width(9), s.Height(9))
				})
		}
	})
}
