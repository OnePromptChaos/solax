package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestListDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Beta", "alpha", "alphabet"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "alpha"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "README.md"), filepath.Join(root, "file-link")); err != nil {
		t.Fatal(err)
	}

	names := func(entries []protocol.DirectoryEntry) []string {
		out := make([]string, len(entries))
		for i, e := range entries {
			out[i] = e.Name
		}
		return out
	}
	list, err := ListDirectories(context.Background(), protocol.DirectoryRequest{Path: root, Filter: "ALP"})
	if err != nil || list.HasMore || !slices.Equal(names(list.Entries), []string{"alpha", "alphabet"}) || !list.Entries[0].IsDirectory {
		t.Fatalf("list = %+v, err %v", list, err)
	}
	list, err = ListDirectories(context.Background(), protocol.DirectoryRequest{Path: root})
	if err != nil || !slices.Equal(names(list.Entries), []string{"Beta", "alpha", "alphabet", "linked"}) {
		t.Fatalf("all = %+v, err %v", list, err)
	}
	list, err = ListDirectories(context.Background(), protocol.DirectoryRequest{Path: root, IncludeFiles: true, Limit: 2, Offset: 1})
	if err != nil || !list.HasMore || len(list.Entries) != 2 || list.Entries[0].Name != "README.md" || list.Entries[1].Name != "alpha" {
		t.Fatalf("paged files = %+v, err %v", list, err)
	}
}

func TestListDirectoriesRejectsInvalidRequests(t *testing.T) {
	for _, req := range []protocol.DirectoryRequest{
		{Path: "relative"},
		{Path: "/tmp", Filter: "nested/name"},
		{Path: "/tmp\n"},
	} {
		if _, err := ListDirectories(context.Background(), req); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("request %+v: err %v", req, err)
		}
	}
}

func TestListDirectoriesHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ListDirectories(ctx, protocol.DirectoryRequest{Path: t.TempDir()})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestListDirectoriesDefaultLimit(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 501; i++ {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("dir-%03d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	list, err := ListDirectories(context.Background(), protocol.DirectoryRequest{Path: root})
	if err != nil || len(list.Entries) != 500 || !list.HasMore {
		t.Fatalf("first page = entries %d, has_more %v, err %v", len(list.Entries), list.HasMore, err)
	}
	list, err = ListDirectories(context.Background(), protocol.DirectoryRequest{Path: root, Offset: 500})
	if err != nil || len(list.Entries) != 1 || list.HasMore {
		t.Fatalf("last page = %+v, err %v", list, err)
	}
}
