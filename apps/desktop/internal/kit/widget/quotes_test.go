package widget

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
)

func TestCodeQuoteDisplayAndLabel(t *testing.T) {
	tests := []struct {
		name        string
		q           CodeQuote
		wantDisplay string
		wantLabel   string
	}{
		{
			name:        "rel path range",
			q:           CodeQuote{FilePath: "/repo/apps/desktop/main.go", RelPath: "apps/desktop/main.go", StartLine: 12, EndLine: 28},
			wantDisplay: "apps/desktop/main.go",
			wantLabel:   "main.go:12-28",
		},
		{
			name:        "fallback file path single line",
			q:           CodeQuote{FilePath: "/repo/pkg/client/lsp.go", StartLine: 42, EndLine: 42},
			wantDisplay: "/repo/pkg/client/lsp.go",
			wantLabel:   "lsp.go:42",
		},
		{
			name:        "no line numbers",
			q:           CodeQuote{RelPath: "README.md"},
			wantDisplay: "README.md",
			wantLabel:   "README.md",
		},
		{
			name:        "windows separator",
			q:           CodeQuote{RelPath: `src\app\index.ts`, StartLine: 3, EndLine: 5},
			wantDisplay: `src\app\index.ts`,
			wantLabel:   "index.ts:3-5",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.q.DisplayPath(); got != tc.wantDisplay {
				t.Fatalf("DisplayPath() = %q, want %q", got, tc.wantDisplay)
			}
			if got := tc.q.Label(); got != tc.wantLabel {
				t.Fatalf("Label() = %q, want %q", got, tc.wantLabel)
			}
		})
	}
}

func TestFormatCodeQuotes(t *testing.T) {
	if got := FormatCodeQuotes(nil, "  hello  "); got != "hello" {
		t.Fatalf("empty quotes = %q, want hello", got)
	}

	single := FormatCodeQuotes([]CodeQuote{{
		FilePath:  "/repo/main.go",
		RelPath:   "main.go",
		Language:  "go",
		StartLine: 10,
		EndLine:   12,
		Text:      "func main() {\n\tprintln(1)\n}",
	}}, "Explain this")
	wantSingle := "`main.go:10-12`\n```go\nfunc main() {\n\tprintln(1)\n}\n```\n\nExplain this"
	if single != wantSingle {
		t.Fatalf("single quote =\n%s\nwant:\n%s", single, wantSingle)
	}

	// Code containing triple backticks gets a four-backtick fence.
	backticks := FormatCodeQuotes([]CodeQuote{
		{
			RelPath:   "doc.md",
			Language:  "md",
			StartLine: 5,
			EndLine:   5,
			Text:      "```go\nfmt.Println()\n```",
		},
		{
			FilePath:  "/repo/util.go",
			Language:  "go",
			StartLine: 1,
			EndLine:   2,
			Text:      "package util\n",
		},
	}, "")
	wantMulti := "`doc.md:5`\n````md\n```go\nfmt.Println()\n```\n````\n\n`/repo/util.go:1-2`\n```go\npackage util\n```"
	if backticks != wantMulti {
		t.Fatalf("multi/backtick quote =\n%s\nwant:\n%s", backticks, wantMulti)
	}
}

func TestComposerWithCodeQuotes(t *testing.T) {
	draft := ui.NewSignal("")
	quotes := ui.NewSignalFunc([]CodeQuote{
		{
			ID:        "q1",
			MachineID: "mch_1",
			FilePath:  "/repo/main.go",
			RelPath:   "main.go",
			Language:  "go",
			StartLine: 12,
			EndLine:   28,
			Text:      "func main() {}",
		},
	}, slices.Equal)

	var sent []string
	var opened []CodeQuote
	var removed []string

	tt := ui.NewTester(func() {
		Composer{
			Key:         "c",
			Placeholder: "Write",
			Draft:       draft,
			Focus:       true,
			Quotes:      quotes.Get,
			OnOpenQuote: func(q CodeQuote) { opened = append(opened, q) },
			OnRemoveQuote: func(id string) {
				removed = append(removed, id)
				quotes.Set(slices.DeleteFunc(slices.Clone(quotes.Peek()), func(q CodeQuote) bool {
					return q.ID == id
				}))
			},
			Send: func(body string) { sent = append(sent, body) },
		}.View()
	}, 800, 320)

	if !tt.HasText("main.go:12-28") {
		t.Fatalf("missing quote chip in composer: %q", tt.Texts())
	}

	// Clicking chip opens quote location without triggering remove.
	if err := tt.Click("main.go:12-28"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0].ID != "q1" || len(removed) != 0 {
		t.Fatalf("opened=%+v removed=%v", opened, removed)
	}

	// Send is enabled even with empty draft when a quote is attached.
	if a, ok := tt.AccessNamed(locales.Send()); !ok || a.Disabled {
		t.Fatalf("send button should be enabled with quote attached: %+v", a)
	}
	if err := tt.Click(locales.Send()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sent) != 1 || sent[0] != "" {
		t.Fatalf("send with quotes only: sent=%q, want [\"\"]", sent)
	}

	// Removing the chip disables send when draft is empty.
	if err := tt.Click(locales.Close() + " main.go:12-28"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(removed) != 1 || removed[0] != "q1" || tt.HasText("main.go:12-28") {
		t.Fatalf("remove failed: removed=%v texts=%q", removed, tt.Texts())
	}
	if a, ok := tt.AccessNamed(locales.Send()); !ok || !a.Disabled {
		t.Fatalf("send button should disable once last quote is removed: %+v", a)
	}
	// Pressing Enter with empty draft and no quotes does not send.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(sent) != 1 {
		t.Fatalf("unexpected send with empty draft and no quotes: %q", sent)
	}
	if !strings.Contains(quoteTooltip(CodeQuote{RelPath: "a.go", StartLine: 1, Text: "line1\nline2\nline3\nline4\nline5"}), "…") {
		t.Fatal("expected ellipsis in multi-line quote tooltip")
	}
	checkClean(t, tt)
}
