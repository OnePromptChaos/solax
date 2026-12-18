//go:build ignore

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type skipError string

func (e skipError) Error() string { return string(e) }

type span struct {
	start, end int
}

type stripper func(src []byte) (out []byte, removed, kept int, err error)

type result struct {
	path    string
	removed int
	kept    int
	changed bool
	skipped string
	err     error
}

var strippers = map[string]stripper{
	".go":   stripGo,
	".sql":  stripSQL,
	".js":   stripJS,
	".mjs":  stripJS,
	".cjs":  stripJS,
	".toml": stripTOML,
}

var generated = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)
var sqlcQuery = regexp.MustCompile(`^--\s*name:\s+\w+\s+:\w+\s*$`)

var skipDirs = map[string]bool{
	"node_modules": true,
	"testdata":     true,
	"vendor":       true,
}

func main() {
	write := flag.Bool("write", false, "write the changes; without it, only report")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintln(out, "usage: go run tools/stripcomments/main.go [-write] [path ...]")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Removes comments from .go, .sql, .js, .mjs, .cjs and .toml files under each path.")
		fmt.Fprintln(out, "Go directives and sqlc query annotations are kept. Generated and")
		fmt.Fprintln(out, "cgo files are skipped. Without a path, the current directory is used.")
		flag.PrintDefaults()
	}
	flag.Parse()

	roots := flag.Args()
	if len(roots) == 0 {
		roots = []string{"."}
	}

	var results []result
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			fail(err)
		}
		if info.IsDir() {
			results = append(results, walk(root, *write)...)
		} else if r, ok := process(root, *write); ok {
			results = append(results, r)
		}
	}
	os.Exit(report(results, *write))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func walk(root string, write bool) []result {
	var results []result
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if r, ok := process(path, write); ok {
			results = append(results, r)
		}
		return nil
	})
	if err != nil {
		fail(err)
	}
	return results
}

func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || skipDirs[name]
}

func process(path string, write bool) (result, bool) {
	fn := strippers[strings.ToLower(filepath.Ext(path))]
	if fn == nil {
		return result{}, false
	}
	r := result{path: path}
	src, err := os.ReadFile(path)
	if err != nil {
		r.err = err
		return r, true
	}
	out, removed, kept, err := fn(src)
	if err != nil {
		var s skipError
		if errors.As(err, &s) {
			r.skipped = string(s)
		} else {
			r.err = err
		}
		return r, true
	}
	r.removed, r.kept = removed, kept
	r.changed = !bytes.Equal(src, out)
	if write && r.changed {
		if err := os.WriteFile(path, out, 0o644); err != nil {
			r.err = err
		}
	}
	return r, true
}

func report(results []result, write bool) int {
	scanned, changed, removed, kept, failed := 0, 0, 0, 0, 0
	for _, r := range results {
		scanned++
		removed += r.removed
		kept += r.kept
		switch {
		case r.err != nil:
			failed++
			fmt.Fprintf(os.Stderr, "error: %s: %v\n", r.path, r.err)
		case r.skipped != "":
			fmt.Printf("skip    %s (%s)\n", r.path, r.skipped)
		case r.changed:
			changed++
			fmt.Printf("strip   %s: %d removed, %d kept\n", r.path, r.removed, r.kept)
		}
	}
	fmt.Printf("\n%d files scanned, %d changed, %d comments removed, %d directives kept\n",
		scanned, changed, removed, kept)
	if !write {
		fmt.Println("dry run: nothing written; use -write to apply")
	}
	return min(failed, 1)
}

func stripGo(src []byte) ([]byte, int, int, error) {
	if generated.Match(src) {
		return nil, 0, 0, skipError("generated file")
	}
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return nil, 0, 0, err
	}
	for _, imp := range f.Imports {
		if imp.Path.Value == `"C"` {
			return nil, 0, 0, skipError("cgo file")
		}
	}

	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	var s scanner.Scanner
	var scanErr error
	s.Init(file, src, func(pos token.Position, msg string) {
		if scanErr == nil {
			scanErr = fmt.Errorf("%s: %s", pos, msg)
		}
	}, scanner.ScanComments)

	var dels []span
	removed, kept := 0, 0
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		if isDirective(lit) {
			kept++
			continue
		}
		start := file.Offset(pos)
		end := commentEnd(src, start)
		dels = append(dels, commentSpan(src, start, end))
		removed++
	}
	if scanErr != nil {
		return nil, 0, 0, scanErr
	}
	out, err := format.Source(deleteAll(src, dels))
	if err != nil {
		return nil, 0, 0, err
	}
	return out, removed, kept, nil
}

func isDirective(lit string) bool {
	if !strings.HasPrefix(lit, "//") {
		return false
	}
	body := lit[2:]
	if strings.HasPrefix(body, " +build") {
		return true
	}
	if strings.HasPrefix(body, "line ") || strings.HasPrefix(body, "extern ") || strings.HasPrefix(body, "export ") {
		return true
	}
	colon := strings.Index(body, ":")
	if colon <= 0 || colon+1 >= len(body) {
		return false
	}
	for i := 0; i <= colon+1; i++ {
		if i == colon {
			continue
		}
		b := body[i]
		if !('a' <= b && b <= 'z' || '0' <= b && b <= '9') {
			return false
		}
	}
	return true
}

func stripSQL(src []byte) ([]byte, int, int, error) {
	if bytes.HasPrefix(src, []byte("-- Code generated by sqlschema. DO NOT EDIT.")) {
		return nil, 0, 0, skipError("generated file")
	}
	var dels []span
	removed, kept := 0, 0
	for i := 0; i < len(src); {
		switch c := src[i]; c {
		case '\'', '"', '`':
			i = skipQuoted(src, i, c)
		case '[':
			if j := bytes.IndexByte(src[i+1:], ']'); j >= 0 {
				i = i + j + 2
			} else {
				i = len(src)
			}
		case '-':
			if i+1 < len(src) && src[i+1] == '-' {
				end := commentEnd(src, i)
				if sqlcQuery.Match(src[i:end]) {
					kept++
				} else {
					dels = append(dels, commentSpan(src, i, end))
					removed++
				}
				i = end
			} else {
				i++
			}
		case '/':
			if i+1 < len(src) && src[i+1] == '*' {
				end := blockEnd(src, i)
				dels = append(dels, commentSpan(src, i, end))
				removed++
				i = end
			} else {
				i++
			}
		default:
			i++
		}
	}
	return tidyText(deleteAll(src, dels)), removed, kept, nil
}

func skipQuoted(src []byte, i int, quote byte) int {
	for i++; i < len(src); i++ {
		if src[i] != quote {
			continue
		}
		if i+1 < len(src) && src[i+1] == quote {
			i++
			continue
		}
		return i + 1
	}
	return len(src)
}

func blockEnd(src []byte, i int) int {
	depth := 0
	for ; i < len(src); i++ {
		switch {
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '*':
			depth++
			i++
		case src[i] == '*' && i+1 < len(src) && src[i+1] == '/':
			i++
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(src)
}

func stripJS(src []byte) ([]byte, int, int, error) {
	var dels []span
	removed := 0
	prev := ""
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f':
			i++
		case c == '\'' || c == '"':
			i = skipJSString(src, i, c)
			prev = "str"
		case c == '`':
			i = skipJSTemplate(src, i)
			prev = "str"
		case c == '/' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '*'):
			end := commentEnd(src, i)
			dels = append(dels, commentSpan(src, i, end))
			removed++
			i = end
		case c == '/' && jsRegexAllowed(prev):
			i = skipJSRegex(src, i)
			prev = "re"
		case isJSIdent(c):
			j := i
			for j < len(src) && isJSIdent(src[j]) {
				j++
			}
			prev = string(src[i:j])
			i = j
		default:
			prev = string(c)
			i++
		}
	}
	return tidyText(deleteAll(src, dels)), removed, 0, nil
}

var jsRegexKeywords = map[string]bool{
	"await": true, "case": true, "delete": true, "do": true, "else": true,
	"in": true, "instanceof": true, "new": true, "of": true, "return": true,
	"throw": true, "typeof": true, "void": true, "yield": true,
}

func jsRegexAllowed(prev string) bool {
	if prev == "" {
		return true
	}
	if prev == "str" || prev == "re" {
		return false
	}
	last := prev[len(prev)-1]
	if last == ')' || last == ']' {
		return false
	}
	if isJSIdent(last) {
		return jsRegexKeywords[prev]
	}
	return true
}

func isJSIdent(c byte) bool {
	return c >= 0x80 || c == '_' || c == '$' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

func skipJSString(src []byte, i int, quote byte) int {
	for i++; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case quote:
			return i + 1
		case '\n':
			return i
		}
	}
	return len(src)
}

func skipJSRegex(src []byte, i int) int {
	inClass := false
	for i++; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				i++
				for i < len(src) && isJSIdent(src[i]) {
					i++
				}
				return i
			}
		case '\n':
			return i
		}
	}
	return len(src)
}

func skipJSTemplate(src []byte, i int) int {
	for i++; i < len(src); {
		switch src[i] {
		case '\\':
			i += 2
		case '`':
			return i + 1
		case '$':
			if i+1 < len(src) && src[i+1] == '{' {
				i = skipJSTemplateExpr(src, i+2)
			} else {
				i++
			}
		default:
			i++
		}
	}
	return len(src)
}

func skipJSTemplateExpr(src []byte, i int) int {
	for depth := 1; i < len(src) && depth > 0; {
		switch c := src[i]; c {
		case '{':
			depth++
			i++
		case '}':
			depth--
			i++
		case '\'', '"':
			i = skipJSString(src, i, c)
		case '`':
			i = skipJSTemplate(src, i)
		case '/':
			if i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '*') {
				i = commentEnd(src, i)
			} else {
				i++
			}
		default:
			i++
		}
	}
	return i
}

func stripTOML(src []byte) ([]byte, int, int, error) {
	var dels []span
	removed := 0
	for i := 0; i < len(src); {
		switch c := src[i]; c {
		case '\'':
			if bytes.HasPrefix(src[i:], []byte("'''")) {
				i = skipMultiline(src, i+3, c, false)
			} else {
				i = skipUntil(src, i+1, c)
			}
		case '"':
			if bytes.HasPrefix(src[i:], []byte("\"\"\"")) {
				i = skipMultiline(src, i+3, c, true)
			} else {
				i = skipTOMLBasic(src, i+1)
			}
		case '#':
			end := commentEnd(src, i)
			dels = append(dels, commentSpan(src, i, end))
			removed++
			i = end
		default:
			i++
		}
	}
	return tidyText(deleteAll(src, dels)), removed, 0, nil
}

func skipUntil(src []byte, i int, close byte) int {
	if j := bytes.IndexByte(src[i:], close); j >= 0 {
		return i + j + 1
	}
	return len(src)
}

func skipTOMLBasic(src []byte, i int) int {
	for ; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		case '\n':
			return i
		}
	}
	return len(src)
}

func skipMultiline(src []byte, i int, close byte, escapes bool) int {
	for ; i < len(src); i++ {
		c := src[i]
		if escapes && c == '\\' {
			i++
			continue
		}
		if c != close {
			continue
		}
		n := 0
		for i+n < len(src) && src[i+n] == close {
			n++
		}
		if n >= 3 {
			if n > 5 {
				n = 3
			}
			return i + n
		}
		i += n - 1
	}
	return len(src)
}

func commentEnd(src []byte, start int) int {
	if start+1 < len(src) && src[start+1] == '*' {
		if i := bytes.Index(src[start+2:], []byte("*/")); i >= 0 {
			return start + 2 + i + 2
		}
		return len(src)
	}
	if i := bytes.IndexByte(src[start:], '\n'); i >= 0 {
		return start + i
	}
	return len(src)
}

func commentSpan(src []byte, start, end int) span {
	lineStart := bytes.LastIndexByte(src[:start], '\n') + 1
	lineEnd := len(src)
	if i := bytes.IndexByte(src[end:], '\n'); i >= 0 {
		lineEnd = end + i
	}
	if isBlank(src[lineStart:start]) && isBlank(src[end:lineEnd]) {
		if lineEnd < len(src) {
			lineEnd++
		}
		return span{lineStart, lineEnd}
	}
	for start > lineStart && isSpace(src[start-1]) {
		start--
	}
	return span{start, end}
}

func deleteAll(src []byte, dels []span) []byte {
	out := make([]byte, 0, len(src))
	last := 0
	for _, d := range dels {
		out = append(out, src[last:d.start]...)
		last = d.end
	}
	return append(out, src[last:]...)
}

func tidyText(src []byte) []byte {
	lines := bytes.Split(src, []byte("\n"))
	out := make([][]byte, 0, len(lines))
	for _, line := range lines {
		line = bytes.TrimRight(line, " \t\r")
		if len(line) == 0 {
			if n := len(out); n > 0 && len(out[n-1]) > 0 {
				out = append(out, line)
			}
			continue
		}
		out = append(out, line)
	}
	for len(out) > 0 && len(out[len(out)-1]) == 0 {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return []byte("")
	}
	return append(bytes.Join(out, []byte("\n")), '\n')
}

func isBlank(b []byte) bool {
	for _, c := range b {
		if !isSpace(c) {
			return false
		}
	}
	return true
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r'
}
