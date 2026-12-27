package protocol_test

import (
	"bytes"
	"encoding/base64"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestImageConstants(t *testing.T) {
	if protocol.MaxPromptImages != 8 {
		t.Fatalf("MaxPromptImages = %d, want 8", protocol.MaxPromptImages)
	}
	if protocol.MaxPromptImageBytes != 5<<20 {
		t.Fatalf("MaxPromptImageBytes = %d, want %d", protocol.MaxPromptImageBytes, 5<<20)
	}
}

func TestAllowedImageMIMEAndExt(t *testing.T) {
	for _, tc := range []struct {
		mime    string
		allowed bool
		ext     string
	}{
		{"image/png", true, ".png"},
		{"IMAGE/PNG", true, ".png"},
		{"  Image/Png \t", true, ".png"},
		{"image/jpeg", true, ".jpg"},
		{" Image/JPEG ", true, ".jpg"},
		{"image/gif", true, ".gif"},
		{"image/webp", true, ".webp"},
		{"image/jpg", false, ""},
		{"image/svg+xml", false, ""},
		{"image/tiff", false, ""},
		{"image/heic", false, ""},
		{"image/png; charset=binary", false, ""},
		{"image/ png", false, ""},
		{"text/plain", false, ""},
		{"", false, ""},
		{"   ", false, ""},
	} {
		if got := protocol.AllowedImageMIME(tc.mime); got != tc.allowed {
			t.Errorf("AllowedImageMIME(%q) = %v, want %v", tc.mime, got, tc.allowed)
		}
		if got := protocol.ImageExt(tc.mime); got != tc.ext {
			t.Errorf("ImageExt(%q) = %q, want %q", tc.mime, got, tc.ext)
		}
	}
}

func TestDecodedImageBytes(t *testing.T) {
	want := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	encoded := base64.StdEncoding.EncodeToString(want)

	for _, mime := range []acp.MediaType{"image/png", " IMAGE/JPEG ", "image/gif", "image/webp"} {
		got, err := protocol.DecodedImageBytes(acp.ContentBlockImage{MIMEType: mime, Data: encoded})
		if err != nil {
			t.Fatalf("DecodedImageBytes(%q) error = %v", mime, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("DecodedImageBytes(%q) = %x, want %x", mime, got, want)
		}
	}

	for _, tc := range []struct {
		name string
		img  acp.ContentBlockImage
	}{
		{"empty mime", acp.ContentBlockImage{MIMEType: "", Data: encoded}},
		{"unsupported mime", acp.ContentBlockImage{MIMEType: "image/svg+xml", Data: encoded}},
		{"non-image mime", acp.ContentBlockImage{MIMEType: "text/plain", Data: encoded}},
		{"empty data", acp.ContentBlockImage{MIMEType: "image/png", Data: ""}},
		{"newline only data", acp.ContentBlockImage{MIMEType: "image/png", Data: "\r\n"}},
		{"whitespace wrapped base64", acp.ContentBlockImage{MIMEType: "image/png", Data: encoded[:4] + "\r\n" + encoded[4:]}},
		{"space in base64", acp.ContentBlockImage{MIMEType: "image/png", Data: " " + encoded}},
		{"invalid base64", acp.ContentBlockImage{MIMEType: "image/png", Data: "not-base64!!!"}},
		{"unpadded base64", acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJ"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := protocol.DecodedImageBytes(tc.img); err == nil {
				t.Fatalf("DecodedImageBytes(%+v) = %x, want error", tc.img, got)
			}
		})
	}
}

func TestImagePromptLabel(t *testing.T) {
	for _, tc := range []struct {
		text  string
		count int
		want  string
	}{
		{"describe this", 1, "describe this"},
		{"  describe this \n", 2, "describe this"},
		{"hello", 0, "hello"},
		{"", 1, "[image]"},
		{"   \t\n", 1, "[image]"},
		{"", 3, "[3 images]"},
		{"", 0, ""},
		{"", -1, ""},
	} {
		if got := protocol.ImagePromptLabel(tc.text, tc.count); got != tc.want {
			t.Errorf("ImagePromptLabel(%q, %d) = %q, want %q", tc.text, tc.count, got, tc.want)
		}
	}
}
