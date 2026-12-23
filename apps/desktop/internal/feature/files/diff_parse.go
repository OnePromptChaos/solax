package files

import (
	"strconv"
	"strings"
)

type diffLineKind int

const (
	diffLineMeta diffLineKind = iota
	diffLineHunk
	diffLineContext
	diffLineAdd
	diffLineDel
)

type diffLine struct {
	kind    diffLineKind
	oldLine int
	newLine int
	text    string
}

type diffFile struct {
	path      string
	oldPath   string
	binary    bool
	deleted   bool
	additions int
	deletions int
	lines     []diffLine
}

type splitDiffCell struct {
	kind diffLineKind
	line int
	text string
	has  bool
}

type splitDiffRow struct {
	hunk  bool
	meta  bool
	text  string
	left  splitDiffCell
	right splitDiffCell
}

func parseUnifiedDiff(raw, fallbackFile string) []diffFile {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	lines := strings.Split(raw, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	var out []diffFile
	var cur *diffFile
	oldNum, newNum := 0, 0
	inHunk := false

	ensureFile := func() *diffFile {
		if cur == nil {
			out = append(out, diffFile{path: fallbackFile})
			cur = &out[len(out)-1]
		}
		return cur
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			oldP, newP := parseDiffGitPaths(line)
			out = append(out, diffFile{path: newP, oldPath: oldP})
			cur = &out[len(out)-1]
			oldNum, newNum, inHunk = 0, 0, false
			continue
		}
		f := ensureFile()
		switch {
		case strings.HasPrefix(line, "--- "):
			p := strings.TrimPrefix(line, "--- ")
			if p != "/dev/null" {
				p = strings.TrimPrefix(p, "a/")
				if f.oldPath == "" {
					f.oldPath = p
				}
			}
			inHunk = false
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimPrefix(line, "+++ ")
			if p != "/dev/null" {
				p = strings.TrimPrefix(p, "b/")
				f.path = p
			} else {
				f.deleted = true
				if f.path == "" {
					f.path = f.oldPath
				}
			}
			inHunk = false
		case strings.HasPrefix(line, "@@ "):
			o, n := parseHunkHeader(line)
			oldNum, newNum, inHunk = o, n, true
			f.lines = append(f.lines, diffLine{kind: diffLineHunk, text: line})
		case strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch":
			f.binary = true
			if strings.HasSuffix(line, " and /dev/null differ") {
				f.deleted = true
			}
			f.lines = append(f.lines, diffLine{kind: diffLineMeta, text: line})
		case inHunk && strings.HasPrefix(line, "+"):
			f.additions++
			f.lines = append(f.lines, diffLine{kind: diffLineAdd, newLine: newNum, text: line[1:]})
			newNum++
		case inHunk && strings.HasPrefix(line, "-"):
			f.deletions++
			f.lines = append(f.lines, diffLine{kind: diffLineDel, oldLine: oldNum, text: line[1:]})
			oldNum++
		case inHunk && strings.HasPrefix(line, " "):
			f.lines = append(f.lines, diffLine{kind: diffLineContext, oldLine: oldNum, newLine: newNum, text: line[1:]})
			oldNum++
			newNum++
		case inHunk && strings.HasPrefix(line, "\\"):
			f.lines = append(f.lines, diffLine{kind: diffLineMeta, text: line})
		case !inHunk:
			if strings.HasPrefix(line, "rename from ") {
				f.oldPath = strings.TrimPrefix(line, "rename from ")
			} else if strings.HasPrefix(line, "rename to ") {
				f.path = strings.TrimPrefix(line, "rename to ")
			} else if strings.HasPrefix(line, "deleted file mode ") {
				f.deleted = true
			}
		}
	}
	return out
}

func firstNonDeletedDiffFile(files []diffFile) string {
	for _, f := range files {
		if !f.deleted && f.path != "" {
			return f.path
		}
	}
	return ""
}

func parseDiffGitPaths(line string) (oldPath, newPath string) {
	rest := strings.TrimPrefix(line, "diff --git ")
	if idx := strings.Index(rest, " b/"); idx >= 0 {
		oldPath = strings.TrimPrefix(rest[:idx], "a/")
		newPath = rest[idx+3:]
		return oldPath, newPath
	}
	fields := strings.Fields(rest)
	if len(fields) >= 2 {
		return strings.TrimPrefix(fields[0], "a/"), strings.TrimPrefix(fields[1], "b/")
	}
	return "", ""
}

func parseHunkHeader(line string) (oldStart, newStart int) {
	// Format: @@ -oldStart[,oldLen] +newStart[,newLen] @@ ...
	rest := strings.TrimPrefix(line, "@@ ")
	end := strings.Index(rest, " @@")
	if end >= 0 {
		rest = rest[:end]
	}
	for _, field := range strings.Fields(rest) {
		switch {
		case strings.HasPrefix(field, "-"):
			oldStart = parseRangeStart(field[1:])
		case strings.HasPrefix(field, "+"):
			newStart = parseRangeStart(field[1:])
		}
	}
	return oldStart, newStart
}

func parseRangeStart(spec string) int {
	if comma := strings.IndexByte(spec, ','); comma >= 0 {
		spec = spec[:comma]
	}
	n, _ := strconv.Atoi(spec)
	return n
}

func buildSplitRows(lines []diffLine) []splitDiffRow {
	var out []splitDiffRow
	for i := 0; i < len(lines); {
		l := lines[i]
		switch l.kind {
		case diffLineHunk:
			out = append(out, splitDiffRow{hunk: true, text: l.text})
			i++
		case diffLineMeta:
			out = append(out, splitDiffRow{meta: true, text: l.text})
			i++
		case diffLineContext:
			out = append(out, splitDiffRow{
				left:  splitDiffCell{kind: diffLineContext, line: l.oldLine, text: l.text, has: true},
				right: splitDiffCell{kind: diffLineContext, line: l.newLine, text: l.text, has: true},
			})
			i++
		case diffLineDel, diffLineAdd:
			var dels, adds []diffLine
			for i < len(lines) && lines[i].kind == diffLineDel {
				dels = append(dels, lines[i])
				i++
			}
			for i < len(lines) && lines[i].kind == diffLineAdd {
				adds = append(adds, lines[i])
				i++
			}
			n := max(len(dels), len(adds))
			for k := 0; k < n; k++ {
				var row splitDiffRow
				if k < len(dels) {
					row.left = splitDiffCell{kind: diffLineDel, line: dels[k].oldLine, text: dels[k].text, has: true}
				}
				if k < len(adds) {
					row.right = splitDiffCell{kind: diffLineAdd, line: adds[k].newLine, text: adds[k].text, has: true}
				}
				out = append(out, row)
			}
		default:
			i++
		}
	}
	return out
}
