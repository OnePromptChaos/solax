package agent

import "strings"

const (
	thoughtOpen  = "<think>"
	thoughtClose = "</think>"
)

// ThoughtOpen reports whether the buffered text begins with an opening
// <think> tag, may still complete one, or definitely does not.
type ThoughtOpen uint8

const (
	ThoughtOpenPending ThoughtOpen = iota
	ThoughtOpenYes
	ThoughtOpenNo
)

type InlineThought struct {
	text   strings.Builder
	line   int
	fence  bool
	at     int
	closed bool
}

func SplitThought(text string) (thought, answer string, ok bool) {
	var t InlineThought
	t.Write(text)
	if thought, answer, ok := t.Parts(); ok {
		return thought, answer, true
	}
	if t.OpenState() == ThoughtOpenYes {
		trimmed := strings.TrimLeft(text, " \t\r\n")
		return strings.TrimSpace(trimmed[len(thoughtOpen):]), "", true
	}
	return "", text, false
}

// SplitExplicitThought splits text only when it begins with an explicit
// <think> tag. An unclosed <think> block returns the text after <think> as
// thought with an empty answer.
func SplitExplicitThought(text string) (thought, answer string, ok bool) {
	var t InlineThought
	t.Write(text)
	if t.OpenState() != ThoughtOpenYes {
		return "", text, false
	}
	if thought, answer, ok := t.Parts(); ok {
		return thought, answer, true
	}
	trimmed := strings.TrimLeft(text, " \t\r\n")
	return strings.TrimSpace(trimmed[len(thoughtOpen):]), "", true
}

func (t *InlineThought) Text() string { return t.text.String() }

func (t *InlineThought) OpenState() ThoughtOpen {
	s := strings.TrimLeft(t.text.String(), " \t\r\n")
	if s == "" {
		return ThoughtOpenPending
	}
	if strings.HasPrefix(s, thoughtOpen) {
		return ThoughtOpenYes
	}
	if len(s) < len(thoughtOpen) && strings.HasPrefix(thoughtOpen, s) {
		return ThoughtOpenPending
	}
	return ThoughtOpenNo
}

// StreamThought returns the prefix of an unclosed thought that is safe to
// stream as a thought chunk. It strips a leading <think> tag and holds back
// any trailing prefix of </think>.
func (t *InlineThought) StreamThought() string {
	if t.OpenState() == ThoughtOpenPending {
		return ""
	}
	s := strings.TrimLeft(t.text.String(), " \t\r\n")
	if strings.HasPrefix(s, thoughtOpen) {
		s = strings.TrimLeft(s[len(thoughtOpen):], " \t\r\n")
	}
	return s[:len(s)-tailPrefix(s, thoughtClose)]
}

func tailPrefix(s, tag string) int {
	for n := min(len(s), len(tag)-1); n > 0; n-- {
		if strings.HasSuffix(s, tag[:n]) {
			return n
		}
	}
	return 0
}

func (t *InlineThought) Write(s string) {
	t.text.WriteString(s)
	if t.closed {
		return
	}
	all := t.text.String()
	for {
		rest := all[t.line:]
		nl := strings.IndexByte(rest, '\n')
		line := rest
		if nl >= 0 {
			line = rest[:nl]
		}
		if isFence(line) {
			if nl < 0 {
				return
			}
			t.fence = !t.fence
		} else if !t.fence {
			if i := closeAt(line); i >= 0 {
				t.at, t.closed = t.line+i, true
				return
			}
		}
		if nl < 0 {
			return
		}
		t.line += nl + 1
	}
}

func (t *InlineThought) Parts() (thought, answer string, ok bool) {
	all := t.text.String()
	if !t.closed {
		return "", all, false
	}
	thought = strings.TrimLeft(all[:t.at], " \t\r\n")
	thought = strings.TrimSpace(strings.TrimPrefix(thought, thoughtOpen))
	answer = strings.TrimLeft(all[t.at+len(thoughtClose):], "\r\n")
	return thought, answer, true
}

func isFence(line string) bool {
	l := strings.TrimLeft(line, " ")
	return strings.HasPrefix(l, "```") || strings.HasPrefix(l, "~~~")
}

func closeAt(line string) int {
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '`':
			n := backticks(line, i)
			j := i + n
			for j < len(line) {
				if line[j] != '`' {
					j++
					continue
				}
				m := backticks(line, j)
				if m == n {
					break
				}
				j += m
			}
			if j >= len(line) {
				return -1
			}
			i = j + n - 1
		case strings.HasPrefix(line[i:], thoughtClose):
			return i
		}
	}
	return -1
}

func backticks(s string, i int) int {
	n := 0
	for i+n < len(s) && s[i+n] == '`' {
		n++
	}
	return n
}
