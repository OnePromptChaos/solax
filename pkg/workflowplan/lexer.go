package workflowplan

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokIdent
	tokString
	tokTemplate
	tokNumber
	tokPunct
)

type token struct {
	kind tokKind
	val  string
	raw  string
	line int
}

func tokenize(src string) []token {
	var out []token
	i, n, line := 0, len(src), 1

	canStartRegex := func() bool {
		if len(out) == 0 {
			return true
		}
		prev := out[len(out)-1]
		if prev.kind == tokIdent {
			switch prev.val {
			case "return", "throw", "case", "typeof", "void", "delete", "in", "of", "new", "await", "yield":
				return true
			}
			return false
		}
		if prev.kind == tokPunct {
			switch prev.val {
			case ")", "]", "++", "--":
				return false
			default:
				return true
			}
		}
		return false
	}

	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '\n' {
			line++
			i++
			continue
		}
		// Line comment.
		if c == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment.
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		// Regex literal heuristic so quotes inside regexes do not desync lexing.
		if c == '/' && canStartRegex() {
			start, startLine := i, line
			i++
			inClass := false
			closed := false
			for i < n && src[i] != '\n' {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					i += 2
					continue
				}
				if ch == '[' {
					inClass = true
				} else if ch == ']' {
					inClass = false
				} else if ch == '/' && !inClass {
					i++
					for i < n && isIdentPart(src[i]) {
						i++
					}
					closed = true
					break
				}
				i++
			}
			if closed {
				out = append(out, token{kind: tokString, val: src[start:i], raw: src[start:i], line: startLine})
				continue
			}
			i = start
		}
		// Quoted string.
		if c == '"' || c == '\'' {
			start, startLine, quote := i, line, c
			i++
			var b strings.Builder
			for i < n && src[i] != quote {
				if src[i] == '\\' && i+1 < n {
					i++
					switch src[i] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					case '\n':
						line++
					default:
						b.WriteByte(src[i])
					}
					i++
					continue
				}
				if src[i] == '\n' {
					line++
				}
				b.WriteByte(src[i])
				i++
			}
			if i < n && src[i] == quote {
				i++
			}
			out = append(out, token{kind: tokString, val: b.String(), raw: src[start:i], line: startLine})
			continue
		}
		// Template literal with nested ${ ... } support.
		if c == '`' {
			start, startLine := i, line
			val, end, endLine := scanTemplate(src, i, line)
			i, line = end, endLine
			out = append(out, token{kind: tokTemplate, val: val, raw: src[start:i], line: startLine})
			continue
		}
		// Number literal.
		if c >= '0' && c <= '9' {
			start, startLine := i, line
			i++
			for i < n {
				ch := src[i]
				if (ch >= '0' && ch <= '9') || ch == '_' || ch == '.' || ch == 'x' || ch == 'X' ||
					(ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
					i++
					continue
				}
				if (ch == 'e' || ch == 'E') && i+1 < n {
					i++
					if src[i] == '+' || src[i] == '-' {
						i++
					}
					continue
				}
				break
			}
			raw := src[start:i]
			out = append(out, token{kind: tokNumber, val: strings.ReplaceAll(raw, "_", ""), raw: raw, line: startLine})
			continue
		}
		// Identifier.
		if isIdentStart(src[i:]) {
			start, startLine := i, line
			_, sz := utf8.DecodeRuneInString(src[i:])
			i += sz
			for i < n {
				r, rsz := utf8.DecodeRuneInString(src[i:])
				if r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) {
					i += rsz
				} else {
					break
				}
			}
			w := src[start:i]
			out = append(out, token{kind: tokIdent, val: w, raw: w, line: startLine})
			continue
		}
		// Multi-character punctuation.
		if i+3 <= n {
			s3 := src[i : i+3]
			if s3 == "===" || s3 == "!==" || s3 == "..." {
				out = append(out, token{kind: tokPunct, val: s3, raw: s3, line: line})
				i += 3
				continue
			}
		}
		if i+2 <= n {
			s2 := src[i : i+2]
			switch s2 {
			case "=>", "??", "?.", "&&", "||", "<=", ">=", "==", "!=", "++", "--", "+=", "-=":
				out = append(out, token{kind: tokPunct, val: s2, raw: s2, line: line})
				i += 2
				continue
			}
		}
		s1 := src[i : i+1]
		out = append(out, token{kind: tokPunct, val: s1, raw: s1, line: line})
		i++
	}
	out = append(out, token{kind: tokEOF, line: line})
	return out
}

func scanTemplate(src string, start, line int) (val string, end, endLine int) {
	n := len(src)
	i := start + 1 // skip opening `
	var b strings.Builder
	for i < n {
		c := src[i]
		if c == '\\' && i+1 < n {
			i++
			switch src[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '\n':
				line++
			default:
				b.WriteByte(src[i])
			}
			i++
			continue
		}
		if c == '`' {
			return b.String(), i + 1, line
		}
		if c == '$' && i+1 < n && src[i+1] == '{' {
			b.WriteString("${")
			i += 2
			depth := 1
			for i < n && depth > 0 {
				ch := src[i]
				if ch == '\n' {
					line++
				}
				switch ch {
				case '{':
					depth++
					b.WriteByte(ch)
					i++
				case '}':
					depth--
					b.WriteByte(ch)
					i++
				case '"', '\'':
					q := ch
					b.WriteByte(ch)
					i++
					for i < n && src[i] != q {
						if src[i] == '\\' && i+1 < n {
							b.WriteByte(src[i])
							b.WriteByte(src[i+1])
							if src[i+1] == '\n' {
								line++
							}
							i += 2
							continue
						}
						if src[i] == '\n' {
							line++
						}
						b.WriteByte(src[i])
						i++
					}
					if i < n {
						b.WriteByte(src[i])
						i++
					}
				case '`':
					nested, nextI, nextLine := scanTemplate(src, i, line)
					b.WriteByte('`')
					b.WriteString(nested)
					b.WriteByte('`')
					i, line = nextI, nextLine
				default:
					b.WriteByte(ch)
					i++
				}
			}
			continue
		}
		if c == '\n' {
			line++
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), i, line
}

func isIdentStart(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

func isIdentPart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// extractTemplateExprs returns the raw expressions inside ${...} interpolations of a template literal value.
func extractTemplateExprs(tmpl string) []string {
	var out []string
	for i := 0; i+1 < len(tmpl); i++ {
		if tmpl[i] == '$' && tmpl[i+1] == '{' {
			start := i + 2
			depth := 1
			j := start
			for j < len(tmpl) && depth > 0 {
				switch tmpl[j] {
				case '{':
					depth++
				case '}':
					depth--
				case '"', '\'':
					q := tmpl[j]
					j++
					for j < len(tmpl) && tmpl[j] != q {
						if tmpl[j] == '\\' {
							j++
						}
						j++
					}
				}
				j++
			}
			if depth == 0 {
				out = append(out, strings.TrimSpace(tmpl[start:j-1]))
				i = j - 1
			}
		}
	}
	return out
}

func parseInt64(tok token) (int64, bool) {
	if tok.kind != tokNumber {
		return 0, false
	}
	if n, err := strconv.ParseInt(tok.val, 0, 64); err == nil {
		return n, true
	}
	if f, err := strconv.ParseFloat(tok.val, 64); err == nil {
		return int64(f), true
	}
	return 0, false
}
