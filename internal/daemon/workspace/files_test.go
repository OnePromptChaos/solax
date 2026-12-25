package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestReadFileTextRangeAndRuneBoundary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "notes.txt")
	content := strings.Repeat("界", 300)
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: path, Length: 4})
	if err != nil || got.Kind != "text" || got.Content != "界" || !got.Truncated || got.NextOffset != 3 || !utf8.ValidString(got.Content) {
		t.Fatalf("range = %+v, err %v", got, err)
	}
	got, err = ReadFile(context.Background(), protocol.FileReadRequest{Path: path, Offset: got.NextOffset, Length: 3})
	if err != nil || got.Content != "界" || got.NextOffset != 6 || !got.Truncated {
		t.Fatalf("second range = %+v, err %v", got, err)
	}
}

func TestReadFileTextLengthCap(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "large.txt")
	content := bytes.Repeat([]byte("a"), int(MaxTextRangeBytes)+128)
	if err := os.WriteFile(path, content, 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: path, Length: MaxTextRangeBytes * 2})
	if err != nil || len(got.Content) != int(MaxTextRangeBytes) || !got.Truncated || got.NextOffset != MaxTextRangeBytes {
		t.Fatalf("capped range = %+v, err %v", got, err)
	}
}

func TestReadFileBinaryDetection(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "data.bin")
	if err := os.WriteFile(path, append([]byte("header"), 0, 1, 2), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: path})
	if err != nil || got.Kind != "binary" || got.Content != "" || got.NextOffset != 0 {
		t.Fatalf("binary = %+v, err %v", got, err)
	}
}

func TestReadFileInvalidUTF8AfterProbeIsBinary(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "mixed.txt")
	content := append(bytes.Repeat([]byte("a"), BinaryProbeBytes+1), 0xff)
	content = append(content, bytes.Repeat([]byte("b"), 128)...)
	if err := os.WriteFile(path, content, 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: path})
	if err != nil || got.Kind != "binary" || got.Content != "" || got.NextOffset != 0 || got.Truncated {
		t.Fatalf("invalid UTF-8 = %+v, err %v", got, err)
	}
}

func TestReadFileImageAndTooLargeMetadata(t *testing.T) {
	root := t.TempDir()
	imagePath := filepath.Join(root, "pixel.png")
	image := []byte{0x89, 'P', 'N', 'G', 0, 1, 2}
	if err := os.WriteFile(imagePath, image, 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: imagePath})
	if err != nil || got.Kind != "image" || got.MimeType != "image/png" || got.Content != base64.StdEncoding.EncodeToString(image) || len(got.Content) > int(MaxImageBytes) || got.TooLarge {
		t.Fatalf("image = %+v, err %v", got, err)
	}

	largePath := filepath.Join(root, "large.txt")
	file, err := os.Create(largePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(MaxFileStatBytes + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = ReadFile(context.Background(), protocol.FileReadRequest{Path: largePath})
	if err != nil || got.Kind != "text" || !got.TooLarge || got.Content != "" {
		t.Fatalf("large metadata = %+v, err %v", got, err)
	}
}

func TestReadFileImageLimitAndErrors(t *testing.T) {
	root := t.TempDir()
	largeImage := filepath.Join(root, "large.png")
	file, err := os.Create(largeImage)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(MaxImageBytes + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: largeImage})
	if err != nil || got.Kind != "image" || !got.TooLarge || got.Content != "" {
		t.Fatalf("large image = %+v, err %v", got, err)
	}

	if _, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: root}); !errors.Is(err, ErrFileDirectory) {
		t.Fatalf("directory error = %v", err)
	}
	if _, err := ReadFile(context.Background(), protocol.FileReadRequest{Path: filepath.Join(root, "missing")}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("missing error = %v", err)
	}
}
