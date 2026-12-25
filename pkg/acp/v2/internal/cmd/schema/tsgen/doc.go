package tsgen

import (
	"fmt"
	"regexp"
	"strings"
)

func doc(name, sdk string, generated ...string) string {
	sdk, experimental := stability(sdk)
	var paragraphs []string
	led := false
	if sdk != "" {
		var first string
		first, led = leadWithName(name, sdk)
		paragraphs = append(paragraphs, first)
	}
	var extra []string
	for _, p := range generated {
		if p != "" {
			extra = append(extra, p)
		}
	}
	if !led && len(extra) > 0 && strings.HasPrefix(extra[0], name+" ") {
		paragraphs = append([]string{extra[0]}, paragraphs...)
		extra = extra[1:]
	}
	paragraphs = append(paragraphs, extra...)
	if experimental {
		paragraphs = append(paragraphs, ExperimentalNote)
	}
	text, definitions := linkDefinitions(strings.Join(paragraphs, "\n\n"))
	if definitions != "" {
		text += "\n\n" + definitions
	}
	return comment(text)
}

func fieldDoc(sdk string) string {
	sdk, experimental := stability(sdk)
	if experimental {
		sdk = strings.TrimSpace(sdk + "\n\n" + ExperimentalNote)
	}
	return sdk
}

const ExperimentalNote = "Experimental: not part of the spec yet; it may change or be removed."

func stability(sdk string) (string, bool) {
	found := false
	var kept []string
	for _, p := range paragraphs(sdk) {
		switch {
		case p == "**UNSTABLE**", p == "@experimental",
			strings.Contains(p, "not part of the spec yet") && strings.Contains(p, "may be removed or changed"):
			found = true
		default:
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n"), found
}

func paragraphs(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var leadingWords = map[string]struct {
	lower string
	noun  bool
}{
	"A": {lower: "a"}, "An": {lower: "an"}, "The": {lower: "the"}, "Unique": {lower: "a unique"},
	"Marker": {"a marker", true}, "Notification": {"a notification", true},
	"Request": {"a request", true}, "Response": {"a response", true},
}

var nounFollowers = map[string]bool{
	"about": true, "for": true, "from": true, "of": true, "returned": true,
	"sent": true, "that": true, "to": true, "used": true, "when": true, "with": true,
}

var finiteVerbs = regexp.MustCompile(`\b(is|are|was|were|has|have|had|can|may|must|will|should|does|do)\b`)

func leadWithName(name, sdk string) (string, bool) {
	word, rest, ok := strings.Cut(sdk, " ")
	opening, known := leadingWords[word]
	if !ok || !known {
		return sdk, false
	}
	if next, _, _ := strings.Cut(rest, " "); opening.noun && !nounFollowers[next] {
		return sdk, false
	}
	sentence, _, _ := strings.Cut(sdk, ". ")
	sentence, _, _ = strings.Cut(sentence, "\n\n")
	if finiteVerbs.MatchString(sentence) {
		return sdk, false
	}
	return name + " is " + opening.lower + " " + rest, true
}

func metaDoc(sdk string) string {
	var kept []string
	for _, p := range paragraphs(sdk) {
		if strings.Contains(p, "[Extensibility](") && strings.HasPrefix(p, "See protocol docs") {
			continue
		}
		var sentences []string
		for _, s := range strings.SplitAfter(strings.Join(strings.Fields(p), " "), ". ") {
			if s = strings.TrimSpace(s); s != "" && !strings.Contains(s, "_meta property") && !strings.Contains(s, "MUST NOT make assumptions") {
				sentences = append(sentences, s)
			}
		}
		if len(sentences) > 0 {
			kept = append(kept, strings.Join(sentences, " "))
		}
	}
	return fieldDoc(strings.Join(kept, "\n\n"))
}

var markdownLink = regexp.MustCompile(`\[([^\]\[]+)\]\((https?://[^)\s]+)\)`)

func linkDefinitions(text string) (string, string) {
	var definitions []string
	seen := map[string]bool{}
	text = markdownLink.ReplaceAllStringFunc(text, func(m string) string {
		parts := markdownLink.FindStringSubmatch(m)
		label, url := parts[1], parts[2]
		if !seen[label] {
			seen[label] = true
			definitions = append(definitions, fmt.Sprintf("[%s]: %s", label, url))
		}
		return "[" + label + "]"
	})
	return text, strings.Join(definitions, "\n")
}

var rustLink = regexp.MustCompile("\\[`([A-Za-z_][A-Za-z0-9_]*)(?:::([A-Za-z_][A-Za-z0-9_]*))?`\\]")

func (g *generator) polishComments(src []byte) []byte {
	lines := strings.Split(string(src), "\n")
	inList := false
	for i, line := range lines {
		indent, text, ok := strings.Cut(line, "//")
		if !ok || strings.TrimSpace(indent) != "" {
			inList = false
			continue
		}
		text = rustLink.ReplaceAllStringFunc(text, g.goDocLink)
		text = unescapeBrackets.Replace(text)
		switch {
		case strings.HasPrefix(text, " - ") || strings.HasPrefix(text, " * "):
			text, inList = "   -"+text[2:], true
		case inList && strings.TrimSpace(text) != "" && !strings.HasPrefix(text, "\t"):
			text = "    " + text
		default:
			inList = false
		}
		lines[i] = indent + "//" + text
	}
	return []byte(strings.Join(lines, "\n"))
}

var unescapeBrackets = strings.NewReplacer(`\[`, "[", `\]`, "]")

func (g *generator) goDocLink(m string) string {
	parts := rustLink.FindStringSubmatch(m)
	typ, member := g.declaredAs(Name(parts[1])), parts[2]
	if member == "" {
		if typ != "" {
			return "[" + typ + "]"
		}
		return Name(parts[1])
	}
	if variant := g.declaredAs(Name(parts[1]) + Name(member)); variant != "" {
		return "[" + variant + "]"
	}
	if typ != "" && g.hasField(parts[1], member) {
		return "[" + typ + "." + Name(member) + "]"
	}
	return Name(parts[1]) + "." + Name(member)
}

func (g *generator) declaredAs(name string) string {
	if a := g.absorbed[name]; a != nil {
		return a.variant
	}
	if !g.names[name] {
		return ""
	}
	return name
}

func (g *generator) hasField(ts, member string) bool {
	d, ok := g.defs[ts]
	if !ok {
		return false
	}
	t, err := g.expand(d, map[string]bool{})
	if err != nil {
		return false
	}
	for _, f := range t.Fields {
		if Name(f.Name) == Name(member) {
			return true
		}
	}
	return false
}
