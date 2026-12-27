package widget

import (
	"slices"
	"testing"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
)

func TestParseActiveMention(t *testing.T) {
	tests := []struct {
		name  string
		draft string
		caret int
		want  ActiveMention
		ok    bool
	}{
		{
			name:  "bare at start",
			draft: "@",
			caret: 1,
			want:  ActiveMention{Start: 0, End: 1, Query: ""},
			ok:    true,
		},
		{
			name:  "caret before at",
			draft: "@main.go",
			caret: 0,
			ok:    false,
		},
		{
			name:  "after space",
			draft: "inspect @src/main",
			caret: 17,
			want:  ActiveMention{Start: 8, End: 17, Query: "src/main"},
			ok:    true,
		},
		{
			name:  "after opening paren",
			draft: "check (@src/app)",
			caret: 15,
			want:  ActiveMention{Start: 7, End: 15, Query: "src/app"},
			ok:    true,
		},
		{
			name:  "after closing paren rejected",
			draft: "check (@src/app)",
			caret: 16,
			ok:    false,
		},
		{
			name:  "after opening bracket",
			draft: "[@pkg/api.go]",
			caret: 12,
			want:  ActiveMention{Start: 1, End: 12, Query: "pkg/api.go"},
			ok:    true,
		},
		{
			name:  "after opening brace",
			draft: "{@README.md}",
			caret: 11,
			want:  ActiveMention{Start: 1, End: 11, Query: "README.md"},
			ok:    true,
		},
		{
			name:  "after quote and backtick",
			draft: "`@go.mod`",
			caret: 8,
			want:  ActiveMention{Start: 1, End: 8, Query: "go.mod"},
			ok:    true,
		},
		{
			name:  "email rejected",
			draft: "mail user@example.com",
			caret: 21,
			ok:    false,
		},
		{
			name:  "email mid-domain rejected",
			draft: "user@example.com",
			caret: 9,
			ok:    false,
		},
		{
			name:  "slash command yields",
			draft: "/compact",
			caret: 8,
			ok:    false,
		},
		{
			name:  "slash followed directly by at yields",
			draft: "/@main",
			caret: 6,
			ok:    false,
		},
		{
			name:  "mention in slash command args allowed",
			draft: "/compact @src/main",
			caret: 18,
			want:  ActiveMention{Start: 9, End: 18, Query: "src/main"},
			ok:    true,
		},
		{
			name:  "mid-token caret extends end to token end",
			draft: "fix @src/main.go now",
			caret: 11,
			want:  ActiveMention{Start: 4, End: 16, Query: "src/ma"},
			ok:    true,
		},
		{
			name:  "whitespace after mention closes it",
			draft: "fix @src/main.go ",
			caret: 17,
			ok:    false,
		},
		{
			name:  "quoted spaces unclosed",
			draft: `open @"my dir/sub file`,
			caret: 22,
			want:  ActiveMention{Start: 5, End: 22, Query: "my dir/sub file", Quoted: true},
			ok:    true,
		},
		{
			name:  "quoted spaces mid-token caret",
			draft: `open @"my dir/file.go" please`,
			caret: 13,
			want:  ActiveMention{Start: 5, End: 22, Query: "my dir", Quoted: true},
			ok:    true,
		},
		{
			name:  "quoted closed file after quote is inactive",
			draft: `open @"my dir/file.go"`,
			caret: 22,
			ok:    false,
		},
		{
			name:  "quoted closed dir drill-down stays active",
			draft: `open @"my dir/"`,
			caret: 15,
			want:  ActiveMention{Start: 5, End: 15, Query: "my dir/", Quoted: true},
			ok:    true,
		},
		{
			name:  "quoted with embedded at does not re-trigger",
			draft: `open @"dir/icon@2x.png" and @foo`,
			caret: 32,
			want:  ActiveMention{Start: 28, End: 32, Query: "foo"},
			ok:    true,
		},
		{
			name:  "unicode rune offsets",
			draft: "检查 @src/a.go",
			caret: utf8.RuneCountInString("检查 @src/a.go"),
			want:  ActiveMention{Start: 3, End: 12, Query: "src/a.go"},
			ok:    true,
		},
		{
			name:  "balanced brackets inside path",
			draft: "edit @app/[id]/page.tsx",
			caret: 23,
			want:  ActiveMention{Start: 5, End: 23, Query: "app/[id]/page.tsx"},
			ok:    true,
		},
		{
			name:  "newline breaks unclosed quoted mention",
			draft: "edit @\"my dir\nnext",
			caret: 18,
			ok:    false,
		},
		{
			name:  "cjk colon before at",
			draft: "请看：@main.go",
			caret: utf8.RuneCountInString("请看：@main.go"),
			want:  ActiveMention{Start: 3, End: 11, Query: "main.go"},
			ok:    true,
		},
		{
			name:  "cjk fullwidth parens inside",
			draft: "（@main.go）",
			caret: utf8.RuneCountInString("（@main.go"),
			want:  ActiveMention{Start: 1, End: 9, Query: "main.go"},
			ok:    true,
		},
		{
			name:  "cjk fullwidth parens after close rejected",
			draft: "（@main.go）",
			caret: utf8.RuneCountInString("（@main.go）"),
			ok:    false,
		},
		{
			name:  "cjk ideographic comma separates mentions",
			draft: "@a.go、@b.go",
			caret: utf8.RuneCountInString("@a.go、@b.go"),
			want:  ActiveMention{Start: 6, End: 11, Query: "b.go"},
			ok:    true,
		},
		{
			name:  "cjk brackets around mention",
			draft: "【@src/app.go】",
			caret: utf8.RuneCountInString("【@src/app"),
			want:  ActiveMention{Start: 1, End: 12, Query: "src/app"},
			ok:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseActiveMention(tc.draft, tc.caret)
			if ok != tc.ok {
				t.Fatalf("ParseActiveMention(%q, %d) ok=%v, want %v (got %+v)", tc.draft, tc.caret, ok, tc.ok, got)
			}
			if ok && got != tc.want {
				t.Fatalf("ParseActiveMention(%q, %d) = %+v, want %+v", tc.draft, tc.caret, got, tc.want)
			}
		})
	}
}

func TestMentionRanges(t *testing.T) {
	draft := `Check @src/main.go, (@"my dir/file name.go"), and user@example.com plus @README.md. Also bare @ and @app/[id]/page.tsx`
	ranges := MentionRanges(draft)
	runes := []rune(draft)
	var got []string
	for _, r := range ranges {
		got = append(got, string(runes[r.Start:r.End]))
		if r.Color.A == 0 || r.Background.A == 0 || r.Radius <= 0 || r.PaddingX <= 0 {
			t.Fatalf("range %+v missing chip styling", r)
		}
	}
	want := []string{
		"@src/main.go",
		`@"my dir/file name.go"`,
		"@README.md",
		"@app/[id]/page.tsx",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("MentionRanges tokens = %q, want %q", got, want)
	}

	if r := MentionRanges("/@main.go"); len(r) != 0 {
		t.Fatalf("slash draft produced ranges: %+v", r)
	}
	if r := MentionRanges("检查 @a.go 和 @b.go"); len(r) != 2 {
		t.Fatalf("unicode ranges = %+v, want 2", r)
	} else {
		ur := []rune("检查 @a.go 和 @b.go")
		if string(ur[r[0].Start:r[0].End]) != "@a.go" || string(ur[r[1].Start:r[1].End]) != "@b.go" {
			t.Fatalf("unicode range slices mismatch: %+v", r)
		}
	}

	cjkDraft := "请看：@main.go，（@src/app.go）和【@pkg/a.go】、@README.md。"
	cjkRanges := MentionRanges(cjkDraft)
	cjkRunes := []rune(cjkDraft)
	var cjkGot []string
	for _, r := range cjkRanges {
		cjkGot = append(cjkGot, string(cjkRunes[r.Start:r.End]))
	}
	cjkWant := []string{"@main.go", "@src/app.go", "@pkg/a.go", "@README.md"}
	if !slices.Equal(cjkGot, cjkWant) {
		t.Fatalf("CJK MentionRanges = %q, want %q", cjkGot, cjkWant)
	}
}

func TestSuggestMentions(t *testing.T) {
	items := []MentionItem{
		{Path: "apps/desktop/internal/kit/widget/composer.go"},
		{Path: "apps/desktop/main.go"},
		{Path: "pkg/main/server.go"},
		{Path: "README.md"},
		{Path: "main.go"},
		{Path: "apps/desktop", IsDirectory: true},
		{Path: "apps/desktop/internal", IsDirectory: true},
		{Path: "apps", IsDirectory: true},
	}

	empty := SuggestMentions(items, "", 4)
	if len(empty) != 4 {
		t.Fatalf("empty query len = %d, want 4", len(empty))
	}
	wantShallow := []string{"apps", "main.go", "README.md", "apps/desktop"}
	var gotShallow []string
	for _, it := range empty {
		gotShallow = append(gotShallow, it.Path)
	}
	if !slices.Equal(gotShallow, wantShallow) {
		t.Fatalf("shallow order = %q, want %q", gotShallow, wantShallow)
	}

	byBase := SuggestMentions(items, "main", 10)
	if len(byBase) < 3 {
		t.Fatalf("query 'main' hits = %+v", byBase)
	}
	if byBase[0].Path != "main.go" {
		t.Fatalf("top 'main' hit = %q, want main.go (%+v)", byBase[0].Path, byBase)
	}
	if byBase[1].Path != "apps/desktop/main.go" {
		t.Fatalf("second 'main' hit = %q, want apps/desktop/main.go (%+v)", byBase[1].Path, byBase)
	}

	drill := SuggestMentions(items, "apps/desktop/", 10)
	for _, it := range drill {
		if it.Path == "apps/desktop" {
			t.Fatalf("directory drill-down should exclude exact self directory: %+v", drill)
		}
	}
	if len(drill) < 2 || drill[0].Path != "apps/desktop/internal" && drill[0].Path != "apps/desktop/main.go" {
		t.Fatalf("directory drill-down should rank immediate children first: %+v", drill)
	}

	fuzzy := SuggestMentions(items, "dkwcomp", 5)
	if len(fuzzy) == 0 || fuzzy[0].Path != "apps/desktop/internal/kit/widget/composer.go" {
		t.Fatalf("fuzzy subsequence match failed: %+v", fuzzy)
	}
}

func TestMentionReplacement(t *testing.T) {
	tests := []struct {
		item     MentionItem
		want     string
		keepOpen bool
	}{
		{
			item:     MentionItem{Path: "apps/desktop/main.go"},
			want:     "@apps/desktop/main.go ",
			keepOpen: false,
		},
		{
			item:     MentionItem{Path: "docs/my design doc.md"},
			want:     `@"docs/my design doc.md" `,
			keepOpen: false,
		},
		{
			item:     MentionItem{Path: "apps/desktop", IsDirectory: true},
			want:     "@apps/desktop/",
			keepOpen: true,
		},
		{
			item:     MentionItem{Path: "apps/desktop/", IsDirectory: true},
			want:     "@apps/desktop/",
			keepOpen: true,
		},
		{
			item:     MentionItem{Path: "my dir/sub folder", IsDirectory: true},
			want:     `@"my dir/sub folder/"`,
			keepOpen: true,
		},
	}
	for _, tc := range tests {
		got, keepOpen := MentionReplacement(tc.item)
		if got != tc.want || keepOpen != tc.keepOpen {
			t.Fatalf("MentionReplacement(%+v) = (%q, %v), want (%q, %v)", tc.item, got, keepOpen, tc.want, tc.keepOpen)
		}
	}

	src := MentionSource{Format: func(item MentionItem) string { return "custom:" + item.Path + "/" }}
	if rep, keep := src.FormatItem(MentionItem{Path: "src", IsDirectory: true}); rep != "custom:src/" || !keep {
		t.Fatalf("FormatItem custom = (%q, %v)", rep, keep)
	}
}

func TestMentionMenuUI(t *testing.T) {
	items := ui.NewSignalFunc([]MentionItem{
		{Path: "apps/desktop", IsDirectory: true},
		{Path: "apps/desktop/main.go"},
	}, slices.Equal)
	loading := ui.NewSignal(false)
	errText := ui.NewSignal("")
	index := ui.NewSignal(0)
	reveal := ui.NewSignal(0)
	var picked []MentionItem

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Padding(20)).Children(func() {
			anchor := ui.Box().Style(s.Height(44), s.Width(s.Fill))
			mentionMenu(anchor, mentionMenuSpec{
				Items:     items.Get,
				Loading:   loading.Get,
				Error:     errText.Get,
				Index:     index,
				RevealSeq: reveal,
				OnPick:    func(it MentionItem) { picked = append(picked, it) },
			})
		})
	}, 640, 420)

	if !tt.HasText("desktop/") || !tt.HasText("main.go") || !tt.HasText("apps/desktop") {
		t.Fatalf("mentionMenu missing rows: %q", tt.Texts())
	}
	if err := tt.Click("apps/desktop/main.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(picked) != 1 || picked[0].Path != "apps/desktop/main.go" {
		t.Fatalf("picked = %+v", picked)
	}

	items.Set(nil)
	loading.Set(true)
	tt.Frame()
	if !tt.HasText(locales.ProjectFilesLoading()) {
		t.Fatalf("missing loading row: %q", tt.Texts())
	}

	loading.Set(false)
	tt.Frame()
	if !tt.HasText(locales.FilesLspNoMatches()) {
		t.Fatalf("missing empty row: %q", tt.Texts())
	}

	errText.Set("machine offline")
	tt.Frame()
	if !tt.HasText("machine offline") {
		t.Fatalf("missing error row: %q", tt.Texts())
	}
	checkClean(t, tt)
}

func TestMentionTextRangesAndKeys(t *testing.T) {
	draft := ui.NewSignal("check @src/main.go and ")
	items := []MentionItem{
		{Path: "apps/desktop", IsDirectory: true},
		{Path: "apps/desktop/main.go"},
	}
	index := ui.NewSignal(0)
	reveal := ui.NewSignal(0)
	dismissed := false
	var picked []MentionItem

	tt := ui.NewTester(func() {
		in := ui.TextArea(draft).
			TextRanges(func() []ui.TextRange { return MentionRanges(draft.Get()) }).
			OnTextKey(func(k ui.TextKey) bool {
				return handleMentionKey(k, items, index, reveal, func() { dismissed = true }, func(it MentionItem) {
					picked = append(picked, it)
				})
			})
		in.Label("draft").AutoFocus()
	}, 400, 160)

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if index.Peek() != 1 {
		t.Fatalf("after Down: index=%d, want 1", index.Peek())
	}
	tt.Key(ui.Ctrl, ui.KeyN)
	tt.Frame()
	if index.Peek() != 0 {
		t.Fatalf("after Ctrl+N wrap: index=%d, want 0", index.Peek())
	}
	tt.Key(ui.Ctrl, ui.KeyP)
	tt.Frame()
	if index.Peek() != 1 {
		t.Fatalf("after Ctrl+P wrap: index=%d, want 1", index.Peek())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if len(picked) != 1 || picked[0].Path != "apps/desktop/main.go" {
		t.Fatalf("Tab pick = %+v", picked)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !dismissed {
		t.Fatalf("Escape did not dismiss")
	}
	checkClean(t, tt)
}
