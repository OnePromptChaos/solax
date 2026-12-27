package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	MaxFileStatBytes  int64 = 50 << 20
	MaxTextRangeBytes int64 = 1 << 20
	DefaultTextRange  int64 = 512 << 10
	MaxImageBytes     int64 = 5 << 20
	BinaryProbeBytes        = 8 << 10
)

var (
	ErrFilePermission = errors.New("file permission denied")
	ErrFileDirectory  = errors.New("path is a directory")
)

func ReadFile(ctx context.Context, req protocol.FileReadRequest) (protocol.FileReadResult, error) {
	var result protocol.FileReadResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if !validAbsPath(req.Path) || req.Offset < 0 || req.Length < 0 {
		return result, errs.ErrInvalid
	}
	info, err := os.Stat(req.Path)
	if err != nil {
		return result, mapFileError(err)
	}
	result = protocol.FileReadResult{
		AbsolutePath: req.Path, Size: info.Size(), ModificationTime: info.ModTime(), Permissions: info.Mode().String(),
	}
	if info.IsDir() {
		return result, ErrFileDirectory
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}

	ext := strings.ToLower(filepath.Ext(req.Path))
	if mimeType, ok := imageMimeTypes[ext]; ok {
		result.Kind, result.MimeType = "image", mimeType
		if info.Size() > MaxFileStatBytes || info.Size() > MaxImageBytes {
			result.TooLarge = true
			return result, nil
		}
		data, err := os.ReadFile(req.Path)
		if err != nil {
			return result, mapFileError(err)
		}
		result.Content = base64.StdEncoding.EncodeToString(data)
		return result, nil
	}
	if info.Size() > MaxFileStatBytes {
		result.Kind = fileKindFromMetadata(ext)
		result.MimeType = mime.TypeByExtension(ext)
		result.TooLarge = true
		return result, nil
	}

	file, err := os.Open(req.Path)
	if err != nil {
		return result, mapFileError(err)
	}
	defer file.Close()
	probe := make([]byte, min(info.Size(), BinaryProbeBytes))
	if _, err := io.ReadFull(file, probe); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return result, mapFileError(err)
	}
	if hasNUL(probe) {
		result.Kind = "binary"
		result.MimeType = mime.TypeByExtension(ext)
		return result, nil
	}
	result.Kind = "text"
	result.MimeType = mime.TypeByExtension(ext)
	return readTextRange(ctx, file, &result, req.Offset, req.Length)
}

func readTextRange(ctx context.Context, file *os.File, result *protocol.FileReadResult, offset, length int64) (protocol.FileReadResult, error) {
	if err := ctx.Err(); err != nil {
		return *result, err
	}
	if length == 0 {
		length = DefaultTextRange
	}
	length = min(length, MaxTextRangeBytes)
	if offset >= result.Size {
		result.NextOffset = 0
		return *result, nil
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return *result, mapFileError(err)
	}
	data, err := io.ReadAll(io.LimitReader(file, length))
	if err != nil {
		return *result, mapFileError(err)
	}
	data, invalid := trimTextRange(data)
	if invalid {
		result.Kind = "binary"
		result.Content = ""
		result.NextOffset = 0
		return *result, nil
	}
	result.Content = string(data)
	end := offset + int64(len(data))
	if end < result.Size {
		result.NextOffset = end
		result.Truncated = true
	} else {
		result.NextOffset = 0
	}
	return *result, nil
}

func trimTextRange(data []byte) ([]byte, bool) {
	for offset := 0; offset < len(data); {
		_, size := utf8.DecodeRune(data[offset:])
		if size == 1 && data[offset] >= utf8.RuneSelf {
			if !utf8.FullRune(data[offset:]) {
				return data[:offset], false
			}
			return nil, true
		}
		offset += size
	}
	return data, false
}

func fileKindFromMetadata(ext string) string {
	if strings.HasPrefix(mime.TypeByExtension(ext), "text/") || textExtensions[ext] {
		return "text"
	}
	return "binary"
}

var imageMimeTypes = map[string]string{
	".gif":  "image/gif",
	".jpeg": "image/jpeg",
	".jpg":  "image/jpeg",
	".png":  "image/png",
	".svg":  "image/svg+xml",
	".webp": "image/webp",
}

var textExtensions = map[string]bool{
	".c": true, ".cfg": true, ".cpp": true, ".css": true, ".go": true, ".h": true, ".html": true,
	".ini": true, ".java": true, ".js": true, ".json": true, ".md": true, ".py": true, ".rs": true,
	".sh": true, ".sql": true, ".toml": true, ".ts": true, ".txt": true, ".yaml": true, ".yml": true,
}

func validAbsPath(path string) bool {
	return filepath.IsAbs(path) && strings.IndexFunc(path, unicode.IsControl) < 0
}

func hasNUL(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0
}

func mapFileError(err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return errs.ErrNotFound
	case errors.Is(err, os.ErrPermission):
		return ErrFilePermission
	default:
		return err
	}
}
