package agent

import (
	"strings"
	"testing"
)

func TestSplitThought(t *testing.T) {
	tests := []struct {
		name, in, thought, answer string
		ok                        bool
	}{
		{"no tag", "Just an answer.", "", "Just an answer.", false},
		{"close only", "The user asks X.\nLet me check.</think>\n\nAnswer.", "The user asks X.\nLet me check.", "Answer.", true},
		{"open and close", "\n<think>\nPlan.\n</think>\nAnswer.", "Plan.", "Answer.", true},
		{"close on own line", "Plan.\n</think>\n\n## Result\nDone.", "Plan.", "## Result\nDone.", true},
		{"empty thought", "</think>\n\nAnswer.", "", "Answer.", true},
		{"no answer yet", "Plan.</think>", "Plan.", "", true},
		{"inline code", "Use `</think>` as the tag.", "", "Use `</think>` as the tag.", false},
		{"double backticks", "Use ``a`</think>`` here.", "", "Use ``a`</think>`` here.", false},
		{"open span ends with line", "Note `</think>\nnext line", "", "Note `</think>\nnext line", false},
		{"after inline code", "Read `a.go`, then</think>Done.", "Read `a.go`, then", "Done.", true},
		{"fenced block", "```\n</think>\n```\nText.", "", "```\n</think>\n```\nText.", false},
		{"after fenced block", "```go\nx := 1\n```\nPlan.</think>\nDone.", "```go\nx := 1\n```\nPlan.", "Done.", true},
		{"first close wins", "A</think>B</think>C", "A", "B</think>C", true},
		{"unclosed open", " \n<think>\nPlan still running", "Plan still running", "", true},
		{"unclosed empty open", "<think>", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th, ans, ok := SplitThought(tt.in)
			if th != tt.thought || ans != tt.answer || ok != tt.ok {
				t.Fatalf("SplitThought(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.in, th, ans, ok, tt.thought, tt.answer, tt.ok)
			}
		})
	}
}

func TestSplitExplicitThought(t *testing.T) {
	tests := []struct {
		name, in, thought, answer string
		ok                        bool
	}{
		{"close only ignored", "Plan.</think>\nDone.", "", "Plan.</think>\nDone.", false},
		{"open and close", "\n<think>\nPlan.\n</think>\nDone.", "Plan.", "Done.", true},
		{"unclosed open", "<think>\nStill thinking", "Still thinking", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			th, ans, ok := SplitExplicitThought(tt.in)
			if th != tt.thought || ans != tt.answer || ok != tt.ok {
				t.Fatalf("SplitExplicitThought(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.in, th, ans, ok, tt.thought, tt.answer, tt.ok)
			}
		})
	}
}

func TestInlineThoughtOpenStateAndStreamThought(t *testing.T) {
	text := " \n<think>\nPlan <check> it.</think>\n\nHi"
	for size := 1; size <= len(text); size++ {
		var it InlineThought
		var prev string
		for i := 0; i < len(text); i += size {
			it.Write(text[i:min(i+size, len(text))])
			if _, _, closed := it.Parts(); closed {
				continue
			}
			got := it.StreamThought()
			if strings.Contains(got, "<think>") || strings.Contains(got, "</think>") {
				t.Fatalf("chunk size %d: leaked tag in StreamThought() = %q", size, got)
			}
			if !strings.HasPrefix(got, prev) {
				t.Fatalf("chunk size %d: StreamThought() %q does not extend %q", size, got, prev)
			}
			prev = got
		}
		th, ans, ok := it.Parts()
		if !ok || th != "Plan <check> it." || ans != "Hi" {
			t.Fatalf("chunk size %d: Parts() = (%q, %q, %v)", size, th, ans, ok)
		}
		if !strings.HasPrefix(th, prev) || (size == 1 && prev != th) {
			t.Fatalf("chunk size %d: streamed thought = %q, want prefix of %q", size, prev, th)
		}
	}
}

func TestInlineThoughtStreams(t *testing.T) {
	text := "The user asks.\n```\n</think>\n```\nCheck `x`.</think>\n\nThe answer."
	for size := 1; size <= len(text); size++ {
		var it InlineThought
		for i := 0; i < len(text); i += size {
			it.Write(text[i:min(i+size, len(text))])
		}
		th, ans, ok := it.Parts()
		if !ok || th != "The user asks.\n```\n</think>\n```\nCheck `x`." || ans != "The answer." {
			t.Fatalf("chunk size %d: Parts() = (%q, %q, %v)", size, th, ans, ok)
		}
	}
}

func TestInlineThoughtAnswerGrows(t *testing.T) {
	var it InlineThought
	var prev string
	for _, s := range []string{"Plan.</th", "ink>", "\n", "\n", "Hel", "lo"} {
		it.Write(s)
		_, ans, ok := it.Parts()
		if !ok {
			continue
		}
		if !strings.HasPrefix(ans, prev) {
			t.Fatalf("after %q: answer %q does not extend %q", s, ans, prev)
		}
		prev = ans
	}
	if prev != "Hello" {
		t.Fatalf("answer = %q, want %q", prev, "Hello")
	}
}
