package protocol

import (
	"encoding/base64"
	"fmt"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

const (
	MaxPromptImages     = 8
	MaxPromptImageBytes = 5 << 20
)

func AllowedImageMIME(mime string) bool {
	return ImageExt(mime) != ""
}

func ImageExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}

func DecodedImageBytes(img acp.ContentBlockImage) ([]byte, error) {
	mime := strings.TrimSpace(string(img.MIMEType))
	if !AllowedImageMIME(mime) {
		return nil, fmt.Errorf("protocol: unsupported image MIME type %q", mime)
	}
	if img.Data == "" {
		return nil, fmt.Errorf("protocol: empty image data")
	}
	if strings.ContainsAny(img.Data, " \t\r\n") {
		return nil, fmt.Errorf("protocol: invalid image base64: whitespace not allowed")
	}
	raw, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return nil, fmt.Errorf("protocol: invalid image base64: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("protocol: empty image data")
	}
	return raw, nil
}

func ImagePromptLabel(text string, imageCount int) string {
	if s := strings.TrimSpace(text); s != "" {
		return s
	}
	if imageCount == 1 {
		return "[image]"
	}
	if imageCount > 1 {
		return fmt.Sprintf("[%d images]", imageCount)
	}
	return ""
}
