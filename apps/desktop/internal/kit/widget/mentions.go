package widget

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
)

const defaultMentionLimit = 50

type MentionItem struct {
	Path        string
	IsDirectory bool
}

type MentionSource struct {
	Items  func(query string) (items []MentionItem, loading bool, errText string)
	Format func(item MentionItem) string
}

func (ms MentionSource) FormatItem(item MentionItem) (replacement string, keepOpen bool) {
	if ms.Format != nil {
		rep := ms.Format(item)
		trimmed := strings.TrimSuffix(rep, `"`)
		return rep, item.IsDirectory && strings.HasSuffix(trimmed, "/")
	}
	return MentionReplacement(item)
}

type ActiveMention struct {
	Start  int
	End    int
	Query  string
	Quoted bool
}

func ParseActiveMention(draft string, caret int) (ActiveMention, bool) {
	runes := []rune(draft)
	if caret < 0 || caret > len(runes) || isSlashDraft(draft) {
		return ActiveMention{}, false
	}
	for i := 0; i < caret; {
		if runes[i] != '@' || (i > 0 && !isMentionBoundary(runes[i-1])) {
			i++
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '"' {
			j := i + 2
			for j < len(runes) && runes[j] != '"' && runes[j] != '\n' && runes[j] != '\r' {
				j++
			}
			closed := j < len(runes) && runes[j] == '"'
			tokenEnd := j
			if closed {
				tokenEnd = j + 1
			}
			if caret == i+1 {
				return ActiveMention{Start: i, End: tokenEnd, Query: "", Quoted: true}, true
			}
			if caret >= i+2 && caret <= j {
				return ActiveMention{Start: i, End: tokenEnd, Query: string(runes[i+2 : caret]), Quoted: true}, true
			}
			if closed && caret == tokenEnd && j > i+2 && runes[j-1] == '/' {
				return ActiveMention{Start: i, End: tokenEnd, Query: string(runes[i+2 : j]), Quoted: true}, true
			}
			i = tokenEnd
			continue
		}
		j := scanUnquotedMentionEnd(runes, i+1)
		if caret >= i+1 && caret <= j {
			return ActiveMention{Start: i, End: j, Query: string(runes[i+1 : caret]), Quoted: false}, true
		}
		i = j
	}
	return ActiveMention{}, false
}

func MentionRanges(draft string) []ui.TextRange {
	if draft == "" || isSlashDraft(draft) {
		return nil
	}
	runes := []rune(draft)
	var ranges []ui.TextRange
	var pal *theme.Palette
	var chipBg s.Color

	addRange := func(start, end int) {
		if pal == nil {
			pal = theme.For()
			if pal.Dark {
				chipBg = pal.Accent.Alpha(0.18)
			} else {
				chipBg = pal.Accent.Alpha(0.12)
			}
		}
		ranges = append(ranges, ui.TextRange{
			Start:      start,
			End:        end,
			Color:      pal.Accent,
			Weight:     500,
			Background: chipBg,
			Radius:     5,
			PaddingX:   3,
		})
	}

	for i := 0; i < len(runes); {
		if runes[i] != '@' || (i > 0 && !isMentionBoundary(runes[i-1])) {
			i++
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '"' {
			j := i + 2
			for j < len(runes) && runes[j] != '"' && runes[j] != '\n' && runes[j] != '\r' {
				j++
			}
			if j < len(runes) && runes[j] == '"' {
				if hasMentionPathChar(runes[i+2 : j]) {
					addRange(i, j+1)
				}
				i = j + 1
				continue
			}
			i = j
			continue
		}
		j := scanUnquotedMentionEnd(runes, i+1)
		end := trimTrailingMentionPunct(runes, i+1, j)
		if hasMentionPathChar(runes[i+1 : end]) {
			addRange(i, end)
		}
		i = max(j, i+1)
	}
	return ranges
}

func SuggestMentions(items []MentionItem, query string, limit int) []MentionItem {
	if len(items) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = defaultMentionLimit
	}
	q := strings.TrimPrefix(query, "./")
	if strings.TrimSpace(q) == "" {
		q = ""
	}
	if q == "" {
		type shallowEntry struct {
			item  MentionItem
			depth int
			lower string
		}
		list := make([]shallowEntry, 0, len(items))
		for _, it := range items {
			norm := normalizeMentionPath(it.Path)
			if norm == "" {
				continue
			}
			list = append(list, shallowEntry{
				item:  it,
				depth: mentionDepth(norm),
				lower: strings.ToLower(norm),
			})
		}
		slices.SortFunc(list, func(a, b shallowEntry) int {
			if c := cmp.Compare(a.depth, b.depth); c != 0 {
				return c
			}
			if c := cmp.Compare(a.lower, b.lower); c != 0 {
				return c
			}
			return cmp.Compare(a.item.Path, b.item.Path)
		})
		if len(list) > limit {
			list = list[:limit]
		}
		out := make([]MentionItem, len(list))
		for i, e := range list {
			out[i] = e.item
		}
		return out
	}

	ql := strings.ToLower(strings.ReplaceAll(q, "\\", "/"))
	dirDrill := strings.HasSuffix(ql, "/")

	type scoredEntry struct {
		item  MentionItem
		score int
		depth int
		lower string
	}
	hits := make([]scoredEntry, 0, min(len(items), limit))
	for _, it := range items {
		norm := normalizeMentionPath(it.Path)
		if norm == "" {
			continue
		}
		pl := strings.ToLower(norm)
		if dirDrill && it.IsDirectory && pl+"/" == ql {
			continue
		}
		base := path.Base(norm)
		bl := strings.ToLower(base)

		best := -1
		matched := false

		if ps := text.FuzzyScoreSubstring(ql, pl); ps >= 0 || strings.Contains(pl, ql) {
			best = ps
			matched = true
		}
		if bs := text.FuzzyScoreSubstring(ql, bl); bs >= 0 || strings.Contains(bl, ql) {
			boosted := bs + 120
			if bl == ql {
				boosted += 120
			} else if strings.HasPrefix(bl, ql) {
				boosted += 40
			}
			if !matched || boosted > best {
				best = boosted
			}
			matched = true
		}
		if dirDrill && strings.HasPrefix(pl, ql) {
			rest := pl[len(ql):]
			dirScore := 400 - len(pl)
			if !strings.Contains(rest, "/") {
				dirScore += 200
			}
			if !matched || dirScore > best {
				best = dirScore
			}
			matched = true
		}
		if !matched {
			continue
		}
		hits = append(hits, scoredEntry{
			item:  it,
			score: best,
			depth: mentionDepth(norm),
			lower: pl,
		})
	}
	if len(hits) == 0 {
		return nil
	}
	slices.SortFunc(hits, func(a, b scoredEntry) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		if c := cmp.Compare(a.depth, b.depth); c != 0 {
			return c
		}
		if c := cmp.Compare(len(a.lower), len(b.lower)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.lower, b.lower); c != 0 {
			return c
		}
		return cmp.Compare(a.item.Path, b.item.Path)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]MentionItem, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

func MentionReplacement(item MentionItem) (replacement string, keepOpen bool) {
	p := strings.ReplaceAll(item.Path, "\\", "/")
	if item.IsDirectory {
		p = strings.TrimRight(p, "/") + "/"
		if strings.ContainsFunc(p, unicode.IsSpace) {
			return `@"` + p + `"`, true
		}
		return "@" + p, true
	}
	if strings.ContainsFunc(p, unicode.IsSpace) {
		return `@"` + p + `" `, false
	}
	return "@" + p + " ", false
}

type mentionMenuSpec struct {
	Items     func() []MentionItem
	Loading   func() bool
	Error     func() string
	Index     *ui.Signal[int]
	RevealSeq *ui.Signal[int]
	OnPick    func(MentionItem)
}

func mentionMenu(anchor ui.Element, spec mentionMenuSpec) {
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 8, MatchWidth: true}, func(panel ui.Element) {
		panel.Key("mention-menu").KeepFocus().Label(locales.ProjectFiles()).Style(
			s.MaxWidth(ReadW), s.MaxHeight(260), s.Radius(14),
			s.Background(theme.Popover), s.Overflow(s.Clip),
			theme.Floating(),
		)
		ui.ScrollView().Key("list").Style(s.MaxHeight(248), s.Padding(6)).Children(func() {
			ui.Dynamic(func() {
				var items []MentionItem
				if spec.Items != nil {
					items = spec.Items()
				}
				loading := spec.Loading != nil && spec.Loading()
				errText := ""
				if spec.Error != nil {
					errText = strings.TrimSpace(spec.Error())
				}

				if errText != "" && len(items) == 0 {
					ui.Row().Key("mention-error").Style(
						s.MinHeight(32), s.Padding(6, 10), s.Gap(8), s.Align(s.Center),
					).Children(func() {
						ui.Text(errText).Style(theme.FontSize(12.5), s.TextColor(theme.Danger), s.MinWidth(0))
					})
					return
				}
				if len(items) == 0 && loading {
					ui.Row().Key("mention-loading").Style(
						s.MinHeight(32), s.Padding(6, 10), s.Gap(8), s.Align(s.Center),
					).Children(func() {
						StatusIcon("running", false, 12)
						ui.Text(locales.ProjectFilesLoading()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
					})
					return
				}
				if len(items) == 0 {
					ui.Row().Key("mention-empty").Style(
						s.MinHeight(32), s.Padding(6, 10), s.Align(s.Center),
					).Children(func() {
						ui.Text(locales.FilesLspNoMatches()).Style(theme.FontSize(12.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
					})
					return
				}
				if errText != "" {
					ui.Row().Key("mention-error-banner").Style(
						s.Padding(4, 10), s.Align(s.Center),
					).Children(func() {
						ui.Text(errText).Style(theme.FontSize(11.5), s.TextColor(theme.Danger), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
					})
				}

				for i, item := range items {
					idx, it := i, item
					base, dir := splitMentionPath(it.Path, it.IsDirectory)
					attrs := []s.Attr{
						s.MinHeight(32), s.Padding(5, 10), s.Gap(8), s.Align(s.Center), s.Radius(8),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							pal := theme.For()
							if spec.Index != nil && spec.Index.Get() == idx {
								return s.Background(pal.RowSelected)
							}
							return s.Hover(s.Background(pal.RowHover))
						}),
					}
					row := ui.Row().Key(it.Path).Label(it.Path).Style(attrs...)
					if spec.OnPick != nil {
						row.OnClick(func() { spec.OnPick(it) })
					}
					if spec.Index != nil && spec.RevealSeq != nil {
						ui.Effect(func() {
							_ = spec.RevealSeq.Get()
							if spec.Index.Get() == idx {
								row.ScrollIntoView(ui.ScrollIntoViewOptions{})
							}
						})
					}
					row.Children(func() {
						ic := icon.Doc
						if it.IsDirectory {
							ic = icon.Folder
						}
						ui.Icon(ic).Style(s.Width(13), s.Height(13), s.TextColor(theme.TextMuted), s.NoShrink(true))
						ui.Text(base).Style(theme.FontSize(13), s.FontWeight(550), s.TextColor(theme.Text), s.SingleLine(true), s.NoShrink(true))
						if dir != "" {
							ui.Text(dir).Style(theme.FontSize(12), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
						} else {
							ui.Spacer()
						}
						if it.IsDirectory {
							ui.Icon(icon.Chevron).Style(s.Width(8), s.Height(8), s.TextColor(theme.TextFaint), s.NoShrink(true))
						}
					})
				}

				if loading {
					ui.Row().Key("mention-loading-more").Style(
						s.Padding(4, 10), s.Gap(6), s.Align(s.Center),
					).Children(func() {
						StatusIcon("running", false, 11)
						ui.Text(locales.Loading()).Style(theme.FontSize(11.5), s.TextColor(theme.TextMuted), s.SingleLine(true))
					})
				}
			})
		})
	})
}

func handleMentionKey(
	k ui.TextKey,
	items []MentionItem,
	index *ui.Signal[int],
	revealSeq *ui.Signal[int],
	dismiss func(),
	pick func(MentionItem),
) bool {
	if k.Mods == 0 && k.Key == ui.KeyEscape {
		if dismiss != nil {
			dismiss()
		}
		return true
	}
	n := len(items)
	if n == 0 {
		return false
	}
	if (k.Mods == 0 && k.Key == ui.KeyDown) || (k.Mods == ui.Ctrl && k.Key == ui.KeyN) {
		index.Set((clampMentionIndex(index.Peek(), n) + 1) % n)
		revealSeq.Update(func(v int) int { return v + 1 })
		return true
	}
	if (k.Mods == 0 && k.Key == ui.KeyUp) || (k.Mods == ui.Ctrl && k.Key == ui.KeyP) {
		index.Set((clampMentionIndex(index.Peek(), n) - 1 + n) % n)
		revealSeq.Update(func(v int) int { return v + 1 })
		return true
	}
	if k.Mods == 0 && (k.Key == ui.KeyTab || k.Key == ui.KeyEnter) {
		chosen := items[clampMentionIndex(index.Peek(), n)]
		if pick != nil {
			pick(chosen)
		}
		return true
	}
	return false
}

func clampMentionIndex(idx, count int) int {
	if count <= 0 {
		return -1
	}
	if idx < 0 || idx >= count {
		return 0
	}
	return idx
}

func isSlashDraft(draft string) bool {
	trimmed := strings.TrimLeft(draft, " \t")
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	return !strings.ContainsFunc(trimmed, unicode.IsSpace)
}

func isMentionBoundary(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '(', '[', '{', '"', '\'', '`',
		'：', '，', '、', '。', '；', '！', '？',
		'（', '【', '「', '『', '《', '〈', '〔', '［', '｛', '“', '‘':
		return true
	}
	return false
}

func scanUnquotedMentionEnd(runes []rune, start int) int {
	paren, bracket, brace := 0, 0, 0
	j := start
	for j < len(runes) {
		r := runes[j]
		if unicode.IsSpace(r) {
			break
		}
		switch r {
		case '"', '\'', '`', ',', ';',
			'）', '】', '」', '』', '》', '〉', '〕', '］', '｝', '”', '’',
			'，', '、', '。', '；', '：', '！', '？':
			return j
		case '(':
			paren++
		case ')':
			if paren == 0 {
				return j
			}
			paren--
		case '[':
			bracket++
		case ']':
			if bracket == 0 {
				return j
			}
			bracket--
		case '{':
			brace++
		case '}':
			if brace == 0 {
				return j
			}
			brace--
		}
		j++
	}
	return j
}

func trimTrailingMentionPunct(runes []rune, start, end int) int {
	for end > start {
		switch runes[end-1] {
		case '.', '?', '!', ':':
			end--
		default:
			return end
		}
	}
	return end
}

func hasMentionPathChar(runes []rune) bool {
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' || r == '_' {
			return true
		}
	}
	return false
}

func normalizeMentionPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	return p
}

func mentionDepth(norm string) int {
	return strings.Count(norm, "/")
}

func splitMentionPath(p string, isDir bool) (base, dir string) {
	norm := normalizeMentionPath(p)
	if norm == "" {
		return p, ""
	}
	base = path.Base(norm)
	dir = path.Dir(norm)
	if dir == "." {
		dir = ""
	}
	if isDir {
		base += "/"
	}
	return base, dir
}
