package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	maxGitStatusEntries    = 1000
	maxGitDiffBytes        = 2 << 20
	maxUntrackedCountBytes = 256 << 10
	maxUntrackedCountFiles = 100
)

func GitStatus(ctx context.Context, req protocol.GitStatusRequest) (protocol.GitStatusResult, error) {
	var out protocol.GitStatusResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	dir, err := validateGitDir(req.Path)
	if err != nil {
		return out, err
	}
	root, ok, err := gitTopLevel(ctx, dir)
	if err != nil || !ok {
		return out, err
	}
	out.IsRepo = true
	out.Root = root
	if pref, err := runGit(ctx, dir, "rev-parse", "--show-prefix"); err == nil {
		out.Prefix = strings.TrimSpace(string(pref))
	}

	raw, err := runGit(ctx, root, "status", "--porcelain=v2", "--branch", "-z")
	if err != nil {
		return out, err
	}
	parseGitStatusV2(raw, &out)

	stagedStats := gitNumstat(ctx, root, true)
	unstagedStats := gitNumstat(ctx, root, false)
	untrackedCounted := 0
	for i := range out.Changes {
		ch := &out.Changes[i]
		if ch.Status == "?" && !ch.Staged {
			if untrackedCounted < maxUntrackedCountFiles {
				untrackedCounted++
				adds, bin := countUntrackedLines(filepath.Join(root, filepath.FromSlash(ch.Path)))
				ch.Additions = adds
				ch.Binary = bin
			}
			continue
		}
		stats := unstagedStats
		if ch.Staged {
			stats = stagedStats
		}
		if st, ok := stats[ch.Path]; ok {
			ch.Additions = st.additions
			ch.Deletions = st.deletions
			ch.Binary = st.binary
		}
	}
	return out, nil
}

func GitDiff(ctx context.Context, req protocol.GitDiffRequest) (protocol.GitDiffResult, error) {
	var out protocol.GitDiffResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	dir, err := validateGitDir(req.Path)
	if err != nil {
		return out, err
	}
	file, err := validateGitRelFile(req.File)
	if err != nil {
		return out, err
	}
	root, ok, err := gitTopLevel(ctx, dir)
	if err != nil {
		return out, err
	}
	if !ok {
		return out, errs.ErrNotFound
	}
	out.Root = root
	out.File = file
	out.Staged = req.Staged

	if file != "" && !req.Staged {
		untracked, err := isGitUntracked(ctx, root, file)
		if err != nil {
			return out, err
		}
		if untracked {
			return untrackedFileDiff(root, file)
		}
	}

	args := []string{"diff", "--no-color", "--no-ext-diff", "--unified=3"}
	if req.Staged {
		args = append(args, "--cached")
	}
	if file != "" {
		args = append(args, "--", file)
	}
	diffBytes, truncated, err := runGitCapped(ctx, root, maxGitDiffBytes, args...)
	if err != nil {
		return out, err
	}
	if truncated {
		if nl := bytes.LastIndexByte(diffBytes, '\n'); nl > 0 {
			diffBytes = diffBytes[:nl+1]
		}
	}
	out.Diff = string(diffBytes)
	out.Truncated = truncated
	out.Additions, out.Deletions, out.Binary = summarizeUnifiedDiff(out.Diff, file != "")
	return out, nil
}

func validateGitDir(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return "", errs.ErrInvalid
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", mapFileError(err)
	}
	if !info.IsDir() {
		return filepath.Dir(path), nil
	}
	return path, nil
}

func validateGitRelFile(file string) (string, error) {
	if file == "" {
		return "", nil
	}
	if strings.IndexFunc(file, unicode.IsControl) >= 0 || filepath.IsAbs(file) || strings.HasPrefix(file, "/") {
		return "", errs.ErrInvalid
	}
	cleaned := filepath.ToSlash(filepath.Clean(file))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", errs.ErrInvalid
	}
	return cleaned, nil
}

func gitTopLevel(ctx context.Context, dir string) (string, bool, error) {
	out, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", false, err
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) || errors.Is(err, exec.ErrNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", false, nil
	}
	return root, true, nil
}

func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	full := append([]string{"--no-optional-locks", "-C", dir, "-c", "core.quotepath=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func runGitCapped(ctx context.Context, dir string, capBytes int, args ...string) ([]byte, bool, error) {
	full := append([]string{"--no-optional-locks", "-C", dir, "-c", "core.quotepath=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(capBytes)+1))
	truncated := len(data) > capBytes
	if truncated {
		data = data[:capBytes]
		_, _ = io.Copy(io.Discard, stdout)
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if readErr != nil {
		return nil, false, readErr
	}
	if waitErr != nil {
		return nil, false, waitErr
	}
	return data, truncated, nil
}

func parseGitStatusV2(raw []byte, out *protocol.GitStatusResult) {
	tokens := bytes.Split(raw, []byte{0})
	var oid string
	for i := 0; i < len(tokens); i++ {
		tok := string(tokens[i])
		if tok == "" {
			continue
		}
		switch {
		case strings.HasPrefix(tok, "# branch.head "):
			head := strings.TrimPrefix(tok, "# branch.head ")
			if head != "(detached)" {
				out.Branch = head
			}
		case strings.HasPrefix(tok, "# branch.oid "):
			oid = strings.TrimPrefix(tok, "# branch.oid ")
		case strings.HasPrefix(tok, "# branch.ab "):
			fields := strings.Fields(strings.TrimPrefix(tok, "# branch.ab "))
			if len(fields) >= 2 {
				out.Ahead, _ = strconv.Atoi(strings.TrimPrefix(fields[0], "+"))
				out.Behind, _ = strconv.Atoi(strings.TrimPrefix(fields[1], "-"))
			}
		case strings.HasPrefix(tok, "1 "):
			// 1 <XY> <sub> <mH> <mI> <mW> <hH> <hI> <path>
			parts := strings.SplitN(tok, " ", 9)
			if len(parts) < 9 || len(parts[1]) < 2 {
				continue
			}
			xy, path := parts[1], parts[8]
			if xy[0] != '.' {
				appendStatusChange(out, protocol.GitFileChange{Path: path, Status: string(xy[0]), Staged: true})
			}
			if xy[1] != '.' {
				appendStatusChange(out, protocol.GitFileChange{Path: path, Status: string(xy[1]), Staged: false})
			}
		case strings.HasPrefix(tok, "2 "):
			// 2 <XY> <sub> <mH> <mI> <mW> <hH> <hI> <X><score> <path>\0<origPath>
			parts := strings.SplitN(tok, " ", 10)
			var orig string
			if i+1 < len(tokens) {
				i++
				orig = string(tokens[i])
			}
			if len(parts) < 10 || len(parts[1]) < 2 {
				continue
			}
			xy, path := parts[1], parts[9]
			if xy[0] != '.' {
				appendStatusChange(out, protocol.GitFileChange{Path: path, OldPath: orig, Status: string(xy[0]), Staged: true})
			}
			if xy[1] != '.' {
				appendStatusChange(out, protocol.GitFileChange{Path: path, Status: string(xy[1]), Staged: false})
			}
		case strings.HasPrefix(tok, "u "):
			// u <XY> <sub> <m1> <m2> <m3> <mW> <h1> <h2> <h3> <path>
			parts := strings.SplitN(tok, " ", 11)
			if len(parts) < 11 {
				continue
			}
			appendStatusChange(out, protocol.GitFileChange{Path: parts[10], Status: "U", Staged: false})
		case strings.HasPrefix(tok, "? "):
			path := strings.TrimPrefix(tok, "? ")
			appendStatusChange(out, protocol.GitFileChange{Path: path, Status: "?", Staged: false})
		}
	}
	if out.Branch == "" && oid != "" && oid != "(initial)" {
		if len(oid) > 7 {
			out.Branch = oid[:7]
		} else {
			out.Branch = oid
		}
	}
}

func appendStatusChange(out *protocol.GitStatusResult, ch protocol.GitFileChange) {
	if len(out.Changes) >= maxGitStatusEntries {
		out.Truncated = true
		return
	}
	out.Changes = append(out.Changes, ch)
}

type numstat struct {
	additions int
	deletions int
	binary    bool
}

func gitNumstat(ctx context.Context, root string, staged bool) map[string]numstat {
	args := []string{"diff", "--numstat", "-z"}
	if staged {
		args = append(args, "--cached")
	}
	raw, err := runGit(ctx, root, args...)
	if err != nil {
		return nil
	}
	out := map[string]numstat{}
	tokens := bytes.Split(raw, []byte{0})
	for i := 0; i < len(tokens); i++ {
		tok := string(tokens[i])
		if tok == "" {
			continue
		}
		parts := strings.SplitN(tok, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		st := numstat{}
		if parts[0] == "-" || parts[1] == "-" {
			st.binary = true
		} else {
			st.additions, _ = strconv.Atoi(parts[0])
			st.deletions, _ = strconv.Atoi(parts[1])
		}
		path := parts[2]
		if path == "" && i+2 < len(tokens) {
			// Rename record: "<add>\t<del>\t\0<old>\0<new>\0"
			path = string(tokens[i+2])
			i += 2
		}
		if path != "" {
			out[path] = st
		}
	}
	return out
}

func isGitUntracked(ctx context.Context, root, file string) (bool, error) {
	out, err := runGit(ctx, root, "ls-files", "--others", "--exclude-standard", "--", file)
	if err != nil {
		return false, err
	}
	return len(bytes.TrimSpace(out)) > 0, nil
}

func countUntrackedLines(absPath string) (int, bool) {
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() || info.Size() > maxUntrackedCountBytes {
		return 0, false
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return 0, false
	}
	if hasNUL(data[:min(len(data), BinaryProbeBytes)]) {
		return 0, true
	}
	if len(data) == 0 {
		return 0, false
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n, false
}

func untrackedFileDiff(root, file string) (protocol.GitDiffResult, error) {
	out := protocol.GitDiffResult{Root: root, File: file, Status: "?"}
	absPath := filepath.Join(root, filepath.FromSlash(file))
	info, err := os.Stat(absPath)
	if err != nil {
		return out, mapFileError(err)
	}
	if info.IsDir() {
		return out, ErrFileDirectory
	}
	f, err := os.Open(absPath)
	if err != nil {
		return out, mapFileError(err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxGitDiffBytes+1))
	if err != nil {
		return out, mapFileError(err)
	}
	if hasNUL(data[:min(len(data), BinaryProbeBytes)]) {
		out.Binary = true
		return out, nil
	}
	if len(data) > maxGitDiffBytes {
		out.Truncated = true
		data = data[:maxGitDiffBytes]
		if nl := bytes.LastIndexByte(data, '\n'); nl > 0 {
			data = data[:nl+1]
		}
	}
	content := string(data)
	var lines []string
	if content != "" {
		trimmed := strings.TrimSuffix(content, "\n")
		lines = strings.Split(trimmed, "\n")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", file, file)
	b.WriteString("new file mode 100644\n")
	b.WriteString("--- /dev/null\n")
	fmt.Fprintf(&b, "+++ b/%s\n", file)
	if len(lines) > 0 {
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
		for _, line := range lines {
			b.WriteByte('+')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	out.Additions = len(lines)
	out.Diff = b.String()
	return out, nil
}

func summarizeUnifiedDiff(diff string, singleFile bool) (additions, deletions int, binary bool) {
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ"):
			if singleFile {
				binary = true
			}
		case line == "GIT binary patch":
			if singleFile {
				binary = true
			}
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			additions++
		case strings.HasPrefix(line, "-"):
			deletions++
		}
	}
	return additions, deletions, binary
}
