package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Solax", "GIT_AUTHOR_EMAIL=solax@example.com",
		"GIT_COMMITTER_NAME=Solax", "GIT_COMMITTER_EMAIL=solax@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestGitStatusAndDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	nonRepo := t.TempDir()
	res, err := GitStatus(context.Background(), protocol.GitStatusRequest{Path: nonRepo})
	if err != nil || res.IsRepo {
		t.Fatalf("non-repo status = %+v, %v; want IsRepo=false", res, err)
	}

	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "keep.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", ".")
	runGitTest(t, repo, "commit", "-m", "initial")

	// Staged modification on keep.txt, unstaged modification on app.go, plus untracked new file.
	if err := os.WriteFile(filepath.Join(repo, "keep.txt"), []byte("one\nTWO\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "keep.txt")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("# Notes\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := GitStatus(context.Background(), protocol.GitStatusRequest{Path: repo})
	if err != nil || !st.IsRepo || st.Branch != "main" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if len(st.Changes) != 3 {
		t.Fatalf("changes = %+v, want 3", st.Changes)
	}
	byKey := map[string]protocol.GitFileChange{}
	for _, ch := range st.Changes {
		key := ch.Path
		if ch.Staged {
			key = "staged:" + key
		}
		byKey[key] = ch
	}
	if ch := byKey["staged:keep.txt"]; ch.Status != "M" || ch.Additions != 2 || ch.Deletions != 1 {
		t.Fatalf("staged keep.txt = %+v", ch)
	}
	if ch := byKey["app.go"]; ch.Status != "M" || ch.Additions != 1 || ch.Deletions != 1 {
		t.Fatalf("unstaged app.go = %+v", ch)
	}
	if ch := byKey["notes.md"]; ch.Status != "?" || ch.Additions != 2 {
		t.Fatalf("untracked notes.md = %+v", ch)
	}

	diffUnstaged, err := GitDiff(context.Background(), protocol.GitDiffRequest{Path: repo, File: "app.go"})
	if err != nil || diffUnstaged.Additions != 1 || diffUnstaged.Deletions != 1 || !strings.Contains(diffUnstaged.Diff, `println("hi")`) {
		t.Fatalf("unstaged diff = %+v, %v", diffUnstaged, err)
	}
	diffStaged, err := GitDiff(context.Background(), protocol.GitDiffRequest{Path: repo, File: "keep.txt", Staged: true})
	if err != nil || !diffStaged.Staged || diffStaged.Additions != 2 || diffStaged.Deletions != 1 || !strings.Contains(diffStaged.Diff, "+TWO") {
		t.Fatalf("staged diff = %+v, %v", diffStaged, err)
	}
	diffUntracked, err := GitDiff(context.Background(), protocol.GitDiffRequest{Path: repo, File: "notes.md"})
	if err != nil || diffUntracked.Status != "?" || diffUntracked.Additions != 2 || !strings.Contains(diffUntracked.Diff, "+# Notes") {
		t.Fatalf("untracked diff = %+v, %v", diffUntracked, err)
	}
	if _, err := GitDiff(context.Background(), protocol.GitDiffRequest{Path: repo, File: "../escape"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("escape path err = %v, want ErrInvalid", err)
	}
}
