package pi

import "strings"

const (
	thoughtOpenTag  = "<think>"
	thoughtCloseTag = "</think>"
)

type thoughtOpen uint8

const (
	thoughtOpenPending thoughtOpen = iota
	thoughtOpenYes
	thoughtOpenNo
)

type inlineThought struct {
	text   strings.Builder
	line   int
	fence  bool
	at     int
	closed bool
}

func splitThought(text string) (thought, answer string, ok bool) {
	var t inlineThought
	t.Write(text)
	if thought, answer, ok := t.Parts(); ok {
		return thought, answer, true
	}
	if t.OpenState() == thoughtOpenYes {
		trimmed := strings.TrimLeft(text, " \t\r\n")
		return strings.TrimSpace(trimmed[len(thoughtOpenTag):]), "", true
	}
	return "", text, false
}

func splitExplicitThought(text string) (thought, answer string, ok bool) {
	var t inlineThought
	t.Write(text)
	if t.OpenState() != thoughtOpenYes {
		return "", text, false
	}
	if thought, answer, ok := t.Parts(); ok {
		return thought, answer, true
	}
	trimmed := strings.TrimLeft(text, " \t\r\n")
	return strings.TrimSpace(trimmed[len(thoughtOpenTag):]), "", true
}

func (t *inlineThought) Text() string { return t.text.String() }

func (t *inlineThought) OpenState() thoughtOpen {
	s := strings.TrimLeft(t.text.String(), " \t\r\n")
	if s == "" {
		return thoughtOpenPending
	}
	if strings.HasPrefix(s, thoughtOpenTag) {
		return thoughtOpenYes
	}
	if len(s) < len(thoughtOpenTag) && strings.HasPrefix(thoughtOpenTag, s) {
		return thoughtOpenPending
	}
	return thoughtOpenNo
}

func (t *inlineThought) StreamThought() string {
	if t.OpenState() == thoughtOpenPending {
		return ""
	}
	s := strings.TrimLeft(t.text.String(), " \t\r\n")
	if strings.HasPrefix(s, thoughtOpenTag) {
		s = strings.TrimLeft(s[len(thoughtOpenTag):], " \t\r\n")
	}
	return s[:len(s)-tailPrefix(s, thoughtCloseTag)]
}

func tailPrefix(s, tag string) int {
	for n := min(len(s), len(tag)-1); n > 0; n-- {
		if strings.HasSuffix(s, tag[:n]) {
			return n
		}
	}
	return 0
}

func (t *inlineThought) Write(s string) {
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

func (t *inlineThought) Parts() (thought, answer string, ok bool) {
	all := t.text.String()
	if !t.closed {
		return "", all, false
	}
	thought = strings.TrimLeft(all[:t.at], " \t\r\n")
	thought = strings.TrimSpace(strings.TrimPrefix(thought, thoughtOpenTag))
	answer = strings.TrimLeft(all[t.at+len(thoughtCloseTag):], "\r\n")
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
		case strings.HasPrefix(line[i:], thoughtCloseTag):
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
