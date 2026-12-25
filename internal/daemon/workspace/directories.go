package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	defaultDirectoryLimit = 500
	maxDirectoryLimit     = 5000
)

func ListDirectories(ctx context.Context, req protocol.DirectoryRequest) (protocol.DirectoryList, error) {
	var list protocol.DirectoryList
	if err := ctx.Err(); err != nil {
		return list, err
	}
	if !filepath.IsAbs(req.Path) || strings.IndexFunc(req.Path, unicode.IsControl) >= 0 || strings.Contains(req.Filter, "/") || req.Offset < 0 || req.Limit < 0 {
		return list, errs.ErrInvalid
	}
	limit := req.Limit
	if limit == 0 {
		limit = defaultDirectoryLimit
	}
	limit = min(limit, maxDirectoryLimit)
	dir, err := os.OpenFile(req.Path, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return list, err
	}
	defer dir.Close()

	entries, err := dir.ReadDir(-1)
	if err != nil {
		return list, err
	}
	filter := strings.ToLower(req.Filter)
	all := make([]protocol.DirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return protocol.DirectoryList{}, err
		}
		name := entry.Name()
		if !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || !strings.Contains(strings.ToLower(name), filter) {
			continue
		}
		isDirectory := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(req.Path, name))
			if err != nil {
				continue
			}
			isDirectory = info.IsDir()
		}
		if !isDirectory && !req.IncludeFiles {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		all = append(all, protocol.DirectoryEntry{
			Name: name, IsDirectory: isDirectory, Size: info.Size(), ModificationTime: info.ModTime(),
		})
	}
	slices.SortFunc(all, func(a, b protocol.DirectoryEntry) int { return strings.Compare(a.Name, b.Name) })
	start := min(req.Offset, len(all))
	end := min(start+limit, len(all))
	list.Entries = append([]protocol.DirectoryEntry{}, all[start:end]...)
	list.Names = make([]string, 0, len(list.Entries))
	for _, entry := range list.Entries {
		if entry.IsDirectory {
			list.Names = append(list.Names, entry.Name)
		}
	}
	list.HasMore = end < len(all)
	list.Truncated = list.HasMore
	return list, nil
}
