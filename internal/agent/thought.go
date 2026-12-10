package agent

import "strings"

const (
	thoughtOpen  = "<think>"
	thoughtClose = "</think>"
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
	return t.Parts()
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
