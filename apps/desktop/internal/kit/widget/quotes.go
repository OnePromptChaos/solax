package widget

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

type QuoteStore struct {
	prefix string
	seq    uint64
	rev    *ui.Signal[uint64]
	byKey  map[string][]CodeQuote
}

func NewQuoteStore(prefix string) *QuoteStore {
	return &QuoteStore{
		prefix: prefix,
		rev:    ui.NewSignal(uint64(0)),
		byKey:  map[string][]CodeQuote{},
	}
}

func (qs *QuoteStore) Rev() uint64 {
	if qs == nil {
		return 0
	}
	return qs.rev.Get()
}

func (qs *QuoteStore) Add(key string, q CodeQuote) {
	cur := qs.byKey[key]
	if slices.ContainsFunc(cur, func(existing CodeQuote) bool {
		return existing.MachineID == q.MachineID &&
			existing.FilePath == q.FilePath &&
			existing.StartLine == q.StartLine &&
			existing.EndLine == q.EndLine &&
			existing.Text == q.Text
	}) {
		return
	}
	if q.ID == "" {
		qs.seq++
		q.ID = fmt.Sprintf("%s-%d", qs.prefix, qs.seq)
	}
	qs.byKey[key] = append(slices.Clone(cur), q)
	qs.bump()
}

func (qs *QuoteStore) List(keys ...string) []CodeQuote {
	if qs == nil {
		return nil
	}
	var total int
	for _, k := range keys {
		total += len(qs.byKey[k])
	}
	if total == 0 {
		return nil
	}
	out := make([]CodeQuote, 0, total)
	for _, k := range keys {
		out = append(out, qs.byKey[k]...)
	}
	return out
}

func (qs *QuoteStore) Remove(quoteID string, keys ...string) {
	if qs == nil {
		return
	}
	changed := false
	for _, k := range keys {
		cur := qs.byKey[k]
		if len(cur) == 0 {
			continue
		}
		next := slices.DeleteFunc(slices.Clone(cur), func(q CodeQuote) bool { return q.ID == quoteID })
		if len(next) != len(cur) {
			if len(next) == 0 {
				delete(qs.byKey, k)
			} else {
				qs.byKey[k] = next
			}
			changed = true
		}
	}
	if changed {
		qs.bump()
	}
}

func (qs *QuoteStore) RemoveSent(sent []CodeQuote, keys ...string) {
	if qs == nil || len(sent) == 0 {
		return
	}
	ids := make(map[string]struct{}, len(sent))
	for _, q := range sent {
		ids[q.ID] = struct{}{}
	}
	changed := false
	for _, k := range keys {
		cur := qs.byKey[k]
		if len(cur) == 0 {
			continue
		}
		next := slices.DeleteFunc(slices.Clone(cur), func(q CodeQuote) bool {
			_, ok := ids[q.ID]
			return ok
		})
		if len(next) != len(cur) {
			if len(next) == 0 {
				delete(qs.byKey, k)
			} else {
				qs.byKey[k] = next
			}
			changed = true
		}
	}
	if changed {
		qs.bump()
	}
}

func (qs *QuoteStore) Clear() {
	if qs == nil {
		return
	}
	clear(qs.byKey)
	qs.bump()
}

func (qs *QuoteStore) bump() {
	qs.rev.Update(func(n uint64) uint64 { return n + 1 })
}

func OpenCodeQuote(q CodeQuote, openTab, open func(loc string)) {
	loc := route.FileTabAt(q.MachineID, q.FilePath, q.StartLine, 1)
	if openTab != nil {
		openTab(loc)
		return
	}
	if open != nil {
		open(loc)
	}
}

type CodeQuote struct {
	ID        string
	MachineID string
	FilePath  string
	RelPath   string
	Language  string
	StartLine int
	EndLine   int
	Text      string
}

func (q CodeQuote) DisplayPath() string {
	if p := strings.TrimSpace(q.RelPath); p != "" {
		return p
	}
	return strings.TrimSpace(q.FilePath)
}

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
		fence := text.BacktickFence(q.Text)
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
		openBtn := ui.ButtonBase().Key("quote-open-" + q.ID).Label(label).Tooltip(tip).Style(openAttrs...)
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
