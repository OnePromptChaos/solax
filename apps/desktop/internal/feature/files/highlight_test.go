package files

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func hasTokenKind(toks []syntax.Token, line string, wantKind syntax.TokenKind, wantSubstr string) bool {
	start := 0
	for _, tok := range toks {
		end := min(tok.End, len(line))
		if tok.Kind == wantKind && end > start {
			if wantSubstr == "" || strings.Contains(line[start:end], wantSubstr) {
				return true
			}
		}
		start = max(start, end)
	}
	return false
}

func TestHighlightTokenizeLanguagesAndMultilineState(t *testing.T) {
	t.Run("Go with multiline comment and separate old/new states", func(t *testing.T) {
		raw := strings.Join([]string{
			"diff --git a/main.go b/main.go",
			"--- a/main.go",
			"+++ b/main.go",
			"@@ -1,6 +1,8 @@",
			" package main",
			"-/* old comment",
			"-still old comment",
			"-*/",
			"+/* new comment",
			"+still new comment",
			"+*/",
			"+func count() int { return 42 } // done",
			`+var msg = "hello"`,
			"+/* unclosed at end of hunk 1",
			"@@ -40,2 +42,2 @@",
			"-/* unclosed in old hunk",
			"+// clean next hunk",
			" return 7",
			"",
		}, "\n")
		files := parseUnifiedDiff(raw, "")
		if len(files) != 1 {
			t.Fatalf("len(files) = %d, want 1", len(files))
		}
		ft := tokenizeDiffFile(files[0])
		if ft.lang == nil || ft.lang.Name != "Go" {
			t.Fatalf("lang = %v, want Go", ft.lang)
		}

		// Line 1: "package main" -> keyword "package".
		if !hasTokenKind(ft.lineTokens[1], files[0].lines[1].text, syntax.TokenKeyword, "package") {
			t.Fatalf("missing Go keyword token on line 1: %+v", ft.lineTokens[1])
		}
		// Line 3: "still old comment" -> comment state carried from line 2.
		if !hasTokenKind(ft.oldTokens[3], files[0].lines[3].text, syntax.TokenComment, "still old comment") {
			t.Fatalf("missing carried old-side multiline comment token: %+v", ft.oldTokens[3])
		}
		// Line 6: "still new comment" -> comment state carried from line 5.
		if !hasTokenKind(ft.newTokens[6], files[0].lines[6].text, syntax.TokenComment, "still new comment") {
			t.Fatalf("missing carried new-side multiline comment token: %+v", ft.newTokens[6])
		}
		// Line 8: func, int, return (keyword/type), 42 (number), // done (comment).
		l8 := files[0].lines[8].text
		if !hasTokenKind(ft.newTokens[8], l8, syntax.TokenKeyword, "func") ||
			!hasTokenKind(ft.newTokens[8], l8, syntax.TokenNumber, "42") ||
			!hasTokenKind(ft.newTokens[8], l8, syntax.TokenComment, "// done") {
			t.Fatalf("expected keyword, number, and comment on Go line 8: %+v", ft.newTokens[8])
		}
		// Line 9: string literal.
		if !hasTokenKind(ft.newTokens[9], files[0].lines[9].text, syntax.TokenString, `"hello"`) {
			t.Fatalf("missing Go string token on line 9: %+v", ft.newTokens[9])
		}
		// Second hunk resets state so hunk 1's unclosed block comment does not leak.
		// Inside hunk 2, old side enters block comment while new side stays normal.
		// Line 14 ("return 7") is a context line after an unclosed old comment:
		// oldTokens should be comment, while newTokens should have keyword + number.
		l14 := files[0].lines[14].text
		if !hasTokenKind(ft.oldTokens[14], l14, syntax.TokenComment, "return 7") {
			t.Fatalf("expected old-side context line to remain in comment: %+v", ft.oldTokens[14])
		}
		if !hasTokenKind(ft.newTokens[14], l14, syntax.TokenKeyword, "return") ||
			!hasTokenKind(ft.newTokens[14], l14, syntax.TokenNumber, "7") {
			t.Fatalf("expected new-side context line to reset at hunk boundary and keep Go tokens: %+v", ft.newTokens[14])
		}
	})

	t.Run("TypeScript", func(t *testing.T) {
		raw := strings.Join([]string{
			"diff --git a/app.ts b/app.ts",
			"--- a/app.ts",
			"+++ b/app.ts",
			"@@ -1,2 +1,3 @@",
			" /* block",
			"+   note */",
			`+const label: string = "solax" // ok`,
			"+const n = 123",
			"",
		}, "\n")
		files := parseUnifiedDiff(raw, "")
		ft := tokenizeDiffFile(files[0])
		if ft.lang == nil || ft.lang.Name != "TypeScript" {
			t.Fatalf("lang = %v, want TypeScript", ft.lang)
		}
		if !hasTokenKind(ft.newTokens[2], files[0].lines[2].text, syntax.TokenComment, "note */") {
			t.Fatalf("missing TypeScript carried comment token: %+v", ft.newTokens[2])
		}
		l3 := files[0].lines[3].text
		if !hasTokenKind(ft.newTokens[3], l3, syntax.TokenKeyword, "const") ||
			!hasTokenKind(ft.newTokens[3], l3, syntax.TokenString, `"solax"`) ||
			!hasTokenKind(ft.newTokens[3], l3, syntax.TokenComment, "// ok") {
			t.Fatalf("missing TypeScript tokens on line 3: %+v", ft.newTokens[3])
		}
		if !hasTokenKind(ft.newTokens[4], files[0].lines[4].text, syntax.TokenNumber, "123") {
			t.Fatalf("missing TypeScript number token: %+v", ft.newTokens[4])
		}
	})

	t.Run("Python", func(t *testing.T) {
		raw := strings.Join([]string{
			"diff --git a/worker.py b/worker.py",
			"--- a/worker.py",
			"+++ b/worker.py",
			"@@ -1,2 +1,4 @@",
			" def run():",
			`+    """doc line 1`,
			`+    doc line 2"""`,
			`+    return 99  # answer`,
			"",
		}, "\n")
		files := parseUnifiedDiff(raw, "")
		ft := tokenizeDiffFile(files[0])
		if ft.lang == nil || ft.lang.Name != "Python" {
			t.Fatalf("lang = %v, want Python", ft.lang)
		}
		if !hasTokenKind(ft.lineTokens[1], files[0].lines[1].text, syntax.TokenKeyword, "def") {
			t.Fatalf("missing Python keyword token: %+v", ft.lineTokens[1])
		}
		if !hasTokenKind(ft.newTokens[3], files[0].lines[3].text, syntax.TokenString, "doc line 2") {
			t.Fatalf("missing Python multiline string token: %+v", ft.newTokens[3])
		}
		l4 := files[0].lines[4].text
		if !hasTokenKind(ft.newTokens[4], l4, syntax.TokenKeyword, "return") ||
			!hasTokenKind(ft.newTokens[4], l4, syntax.TokenNumber, "99") ||
			!hasTokenKind(ft.newTokens[4], l4, syntax.TokenComment, "# answer") {
			t.Fatalf("missing Python tokens on line 4: %+v", ft.newTokens[4])
		}
	})

	t.Run("JSON and oldPath fallback", func(t *testing.T) {
		f := diffFile{
			path:    "",
			oldPath: "config.json",
			lines: []diffLine{
				{kind: diffLineHunk, text: "@@ -1,3 +1,3 @@"},
				{kind: diffLineContext, oldLine: 1, newLine: 1, text: "{"},
				{kind: diffLineDel, oldLine: 2, text: `  "port": 8080,`},
				{kind: diffLineAdd, newLine: 2, text: `  "name": "solax"`},
				{kind: diffLineContext, oldLine: 3, newLine: 3, text: "}"},
			},
		}
		ft := tokenizeDiffFile(f)
		if ft.lang == nil || ft.lang.Name != "JSON" {
			t.Fatalf("lang = %v, want JSON via oldPath fallback", ft.lang)
		}
		if !hasTokenKind(ft.oldTokens[2], f.lines[2].text, syntax.TokenNumber, "8080") {
			t.Fatalf("missing JSON number token: %+v", ft.oldTokens[2])
		}
		if !hasTokenKind(ft.newTokens[3], f.lines[3].text, syntax.TokenString, `"solax"`) {
			t.Fatalf("missing JSON string token: %+v", ft.newTokens[3])
		}
	})
}

func TestInlineDiffRanges(t *testing.T) {
	cases := []struct {
		name    string
		oldText string
		newText string
		wantOld string
		wantNew string
	}{
		{
			name:    "identifier rename snaps to word boundary",
			oldText: "func computeTotal(x int) int {",
			newText: "func computeSum(x int) int {",
			wantOld: "computeTotal",
			wantNew: "computeSum",
		},
		{
			name:    "value edit keeps surrounding tokens untouched",
			oldText: "    timeout := 30 * time.Second",
			newText: "    timeout := 60 * time.Second",
			wantOld: "30",
			wantNew: "60",
		},
		{
			name:    "UTF-8 Chinese sharing lead and trail bytes never splits runes",
			oldText: "const msg = \"你好世界\"",
			newText: "const msg = \"你他世界\"",
			wantOld: "好",
			wantNew: "他",
		},
		{
			name:    "UTF-8 Chinese characters sharing trailing 0x96 byte",
			oldText: "title: 世间美好",
			newText: "title: 他间美好",
			wantOld: "世",
			wantNew: "他",
		},
		{
			name:    "mixed Chinese and English identifier rename",
			oldText: "标签hello世界",
			newText: "标签help世界",
			wantOld: "hello",
			wantNew: "help",
		},
		{
			name:    "pure insertion on new side",
			oldText: "return value",
			newText: "return value + 1",
			wantOld: "",
			wantNew: " + 1",
		},
		{
			name:    "identical lines produce no inline ranges",
			oldText: "same line",
			newText: "same line",
			wantOld: "",
			wantNew: "",
		},
		{
			name:    "completely unrelated lines skip inline highlight",
			oldText: "    return nil",
			newText: "    fmt.Println(x)",
			wantOld: "",
			wantNew: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldR, newR := inlineDiffRanges(tc.oldText, tc.newText)
			gotOld := extractInlineSlice(t, tc.oldText, oldR)
			gotNew := extractInlineSlice(t, tc.newText, newR)
			if gotOld != tc.wantOld || gotNew != tc.wantNew {
				t.Fatalf("inlineDiffRanges(%q, %q) = (%q, %q), want (%q, %q)",
					tc.oldText, tc.newText, gotOld, gotNew, tc.wantOld, tc.wantNew)
			}
		})
	}

	t.Run("long lines over cap return nil", func(t *testing.T) {
		longA := strings.Repeat("a", maxInlineDiffBytes+10) + "1"
		longB := strings.Repeat("a", maxInlineDiffBytes+10) + "2"
		oldR, newR := inlineDiffRanges(longA, longB)
		if len(oldR) != 0 || len(newR) != 0 {
			t.Fatalf("expected nil ranges past cap, got %v %v", oldR, newR)
		}
	})
}

func extractInlineSlice(t *testing.T, line string, rs []byteRange) string {
	t.Helper()
	var b strings.Builder
	for _, r := range rs {
		if r.start < 0 || r.end > len(line) || r.start > r.end {
			t.Fatalf("invalid byte range %+v for len %d", r, len(line))
		}
		if r.start < len(line) && !utf8.RuneStart(line[r.start]) {
			t.Fatalf("range start %d splits UTF-8 rune in %q", r.start, line)
		}
		if r.end < len(line) && !utf8.RuneStart(line[r.end]) {
			t.Fatalf("range end %d splits UTF-8 rune in %q", r.end, line)
		}
		part := line[r.start:r.end]
		if !utf8.ValidString(part) {
			t.Fatalf("range %+v produced invalid UTF-8 %q", r, part)
		}
		b.WriteString(part)
	}
	return b.String()
}

func TestCodeLineSpansMergeAndUTF8Safety(t *testing.T) {
	goLang := syntax.LanguageFor("sample.go")
	if goLang == nil {
		t.Fatal("Go language missing")
	}

	edTheme := syntaxThemeFor(theme.GitHub, theme.ForDark(false))
	inlineBg := diffInlineBg(theme.ForDark(false), diffLineAdd)

	t.Run("merges syntax tokens with inline range splitting a UTF-8 string", func(t *testing.T) {
		oldLine := `const greeting = "你好世界"`
		newLine := `const greeting = "你他世界"`
		toks, _ := goLang.Tokenizer.Tokenize(newLine, 0, nil)
		_, newR := inlineDiffRanges(oldLine, newLine)
		spans := codeLineSpans(newLine, toks, newR, inlineBg, edTheme)
		if len(spans) < 4 {
			t.Fatalf("expected multiple merged spans, got %d", len(spans))
		}
		var joined strings.Builder
		foundChanged := false
		for _, sp := range spans {
			if !utf8.ValidString(sp.Text) {
				t.Fatalf("span text is invalid UTF-8: %q", sp.Text)
			}
			if sp.Text == "他" {
				foundChanged = true
			}
			joined.WriteString(sp.Text)
		}
		if joined.String() != newLine {
			t.Fatalf("joined spans = %q, want %q", joined.String(), newLine)
		}
		if !foundChanged {
			t.Fatalf("expected changed Chinese rune to form its own span; got %q", spanTexts(spans))
		}
	})

	t.Run("defensively clamps mid-rune and out-of-bounds offsets", func(t *testing.T) {
		line := `fmt.Println("你好世界")`
		badToks := []syntax.Token{
			{End: 14, Kind: syntax.TokenKeyword}, // inside multi-byte '你'
			{End: 999, Kind: syntax.TokenString}, // past end of line
		}
		badInline := []byteRange{
			{start: 14, end: 17}, // both mid-rune
		}
		spans := codeLineSpans(line, badToks, badInline, inlineBg, edTheme)
		var joined strings.Builder
		for _, sp := range spans {
			if !utf8.ValidString(sp.Text) {
				t.Fatalf("span broke UTF-8 boundary: %q", sp.Text)
			}
			joined.WriteString(sp.Text)
		}
		if joined.String() != line {
			t.Fatalf("joined spans = %q, want %q", joined.String(), line)
		}
	})

	t.Run("empty line and plain text without tokens", func(t *testing.T) {
		if got := codeLineSpans("", nil, nil, inlineBg, edTheme); len(got) != 0 {
			t.Fatalf("empty line spans = %v, want empty", got)
		}
		plain := "plain text line"
		spans := codeLineSpans(plain, nil, nil, s.Color{}, edTheme)
		if len(spans) != 1 || spans[0].Text != plain {
			t.Fatalf("plain spans = %q, want [%q]", spanTexts(spans), plain)
		}
	})

	t.Run("GitHub and VSCode themes provide distinct palettes", func(t *testing.T) {
		ghLight := syntaxThemeFor(theme.GitHub, theme.ForDark(false))
		ghDark := syntaxThemeFor(theme.GitHub, theme.ForDark(true))
		vsLight := syntaxThemeFor(theme.VSCode, theme.ForDark(false))
		vsDark := syntaxThemeFor(theme.VSCode, theme.ForDark(true))
		if ghLight.TokenColor(syntax.TokenKeyword) == ghDark.TokenColor(syntax.TokenKeyword) {
			t.Fatal("GitHub light and dark keyword colors should differ")
		}
		if vsLight.TokenColor(syntax.TokenKeyword) == vsDark.TokenColor(syntax.TokenKeyword) {
			t.Fatal("VSCode light and dark keyword colors should differ")
		}
		if ghDark.TokenColor(syntax.TokenKeyword) == vsDark.TokenColor(syntax.TokenKeyword) {
			t.Fatal("GitHub dark and VSCode dark keyword colors should differ")
		}
	})
}

func spanTexts(spans []ui.Span) []string {
	out := make([]string, len(spans))
	for i, sp := range spans {
		out[i] = sp.Text
	}
	return out
}

func TestDiffViewSyntaxHighlightSmokeAndThemeSwitch(t *testing.T) {
	prevTheme := theme.Name()
	t.Cleanup(func() { theme.Set(prevTheme) })
	theme.Set(theme.GitHub)

	goDiff := strings.Join([]string{
		"diff --git a/service.go b/service.go",
		"--- a/service.go",
		"+++ b/service.go",
		"@@ -1,5 +1,6 @@",
		" package files",
		" /* multi-line",
		"    comment */",
		`-func greet() string { return "你好世界" }`,
		`+func greet() string { return "你他世界" }`,
		`+const retries = 3 // max attempts`,
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/git/diff") {
			_ = json.NewEncoder(w).Encode(protocol.GitDiffResult{
				Root:      "/repo",
				File:      "service.go",
				Additions: 2,
				Deletions: 1,
				Diff:      goDiff,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	rem, drain := newTestRemote(t, remote.Snapshot{
		Client:   client.New(srv.URL, "tok"),
		Machines: []protocol.Machine{{ID: "mch_1", Name: "cw1", State: protocol.MachineApproved, Online: true}},
		Projects: []protocol.Project{{ID: "prj_1", Name: "solax", MachineID: "mch_1", Machine: "cw1", Path: "/repo", Online: true}},
	})

	p := New(rem, nil, nil, nil)
	diffRt := ui.NewRouter(route.DiffTab("mch_1", "/repo", "service.go", false))
	tt := ui.NewTester(func() {
		theme.SyncDark(ui.Current())
		diffRt.View(func(r *ui.Route) { p.DiffView(r) })
	}, 1100, 720)
	t.Cleanup(func() {
		tt.SetDark(false)
		tt.Frame()
	})

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			drain()
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; got %q", want, tt.Texts())
	}

	// Unified mode renders syntax-highlighted Go + UTF-8 lines.
	waitText(`func greet() string { return "你好世界" }`)
	waitText(`func greet() string { return "你他世界" }`)
	waitText(`const retries = 3 // max attempts`)

	// Switch theme and dark mode while unified rows are mounted; rendered pixels update reactively.
	lightImg := tt.Image().Pix
	lightSnap := append([]byte(nil), lightImg...)
	theme.Set(theme.VSCode)
	tt.Frame()
	if !tt.HasText(`const retries = 3 // max attempts`) {
		t.Fatalf("unified text missing after theme switch: %q", tt.Texts())
	}
	if string(tt.Image().Pix) == string(lightSnap) {
		t.Fatal("expected GitHub -> VSCode theme switch to recolor diff pixels")
	}

	vsLightSnap := append([]byte(nil), tt.Image().Pix...)
	tt.SetDark(true)
	tt.Frame()
	if string(tt.Image().Pix) == string(vsLightSnap) {
		t.Fatal("expected Light -> Dark switch to recolor diff pixels")
	}

	// Switch to split mode; paired deleted/added cells render with inline ranges.
	if err := tt.Click(locales.GitDiffSplit()); err != nil {
		t.Fatal(err)
	}
	waitText(`func greet() string { return "你好世界" }`)
	waitText(`func greet() string { return "你他世界" }`)

	// Switch back to GitHub Light while split rows are mounted.
	darkSplitSnap := append([]byte(nil), tt.Image().Pix...)
	theme.Set(theme.GitHub)
	tt.SetDark(false)
	tt.Frame()
	if !tt.HasText(`const retries = 3 // max attempts`) {
		t.Fatalf("split text missing after theme switch: %q", tt.Texts())
	}
	if string(tt.Image().Pix) == string(darkSplitSnap) {
		t.Fatal("expected Dark -> Light switch to recolor split diff pixels")
	}

	// Zero MyGo reactivity warnings (Untracked, StaticEffects, OwnedWrites).
	checkFilesClean(t, tt)
}
