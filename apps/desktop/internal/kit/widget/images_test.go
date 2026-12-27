package widget

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func makeTestPNG(t *testing.T, w, h int, opaque bool, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(0x12345678)
	for y := range h {
		row := img.Pix[y*img.Stride:]
		for x := range w {
			i := x * 4
			if noisy {
				state ^= state << 13
				state ^= state >> 17
				state ^= state << 5
				row[i] = byte(state)
				row[i+1] = byte(state >> 8)
				row[i+2] = byte(state >> 16)
			} else {
				row[i] = byte((x * 255) / max(w, 1))
				row[i+1] = byte((y * 255) / max(h, 1))
				row[i+2] = 160
			}
			if opaque {
				row[i+3] = 255
			} else if (x+y)%2 == 0 {
				row[i+3] = 128
			} else {
				row[i+3] = 255
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeAnimatedGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	f1 := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	f2 := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	for i := range f2.Pix {
		f2.Pix[i] = 1
	}
	var buf bytes.Buffer
	err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{f1, f2},
		Delay: []int{10, 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeSyntheticWebP(w, h, payloadBytes int) []byte {
	if payloadBytes < 32 {
		payloadBytes = 32
	}
	raw := make([]byte, payloadBytes)
	copy(raw[0:4], "RIFF")
	binary.LittleEndian.PutUint32(raw[4:8], uint32(payloadBytes-8))
	copy(raw[8:12], "WEBP")
	copy(raw[12:16], "VP8X")
	binary.LittleEndian.PutUint32(raw[16:20], 10)
	wm := uint32(max(w-1, 0))
	hm := uint32(max(h-1, 0))
	raw[24] = byte(wm)
	raw[25] = byte(wm >> 8)
	raw[26] = byte(wm >> 16)
	raw[27] = byte(hm)
	raw[28] = byte(hm >> 8)
	raw[29] = byte(hm >> 16)
	return raw
}

func TestImageStoreAddBytesAndFile(t *testing.T) {
	store := NewImageStore()
	pngData := makeTestPNG(t, 64, 48, true, false)

	if err := store.AddBytes("t1", "shot.png", "image/png", pngData); err != nil {
		t.Fatalf("AddBytes: %v", err)
	}
	if !store.Has("t1") || store.Count("t1") != 1 || store.Has("t2") {
		t.Fatalf("counts unexpected: t1=%d t2=%d", store.Count("t1"), store.Count("t2"))
	}
	list := store.List("t1")
	if len(list) != 1 || list[0].Name != "shot.png" || list[0].MIMEType != "image/png" || list[0].Width != 64 || list[0].Height != 48 || list[0].Thumb == nil || list[0].Base64 == "" {
		t.Fatalf("pending image = %+v", list)
	}
	blocks := store.Blocks("t1")
	if len(blocks) != 1 || blocks[0].MIMEType != "image/png" || blocks[0].Data != list[0].Base64 {
		t.Fatalf("blocks = %+v", blocks)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "diagram.png")
	if err := os.WriteFile(path, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.AddFile("t1", path); err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if store.Count("t1") != 2 {
		t.Fatalf("count after AddFile = %d, want 2", store.Count("t1"))
	}

	first := store.List("t1")[:1]
	store.RemoveSent("t1", first)
	if store.Count("t1") != 1 || store.List("t1")[0].Name != "diagram.png" {
		t.Fatalf("after RemoveSent: %+v", store.List("t1"))
	}

	store.Remove("t1", store.List("t1")[0].ID)
	if store.Has("t1") {
		t.Fatalf("expected empty after Remove")
	}

	if err := store.AddBytes("t1", "", "image/png", pngData); err != nil {
		t.Fatal(err)
	}
	store.Clear("t1")
	if store.Has("t1") {
		t.Fatalf("expected empty after Clear")
	}

	if err := store.AddBytes("k1", "a.png", "image/png", pngData); err != nil {
		t.Fatal(err)
	}
	if err := store.AddBytes("k2", "b.png", "image/png", pngData); err != nil {
		t.Fatal(err)
	}
	revBefore := store.Rev()
	store.ClearAll()
	if store.Has("k1") || store.Has("k2") {
		t.Fatalf("expected all keys cleared after ClearAll")
	}
	if store.Rev() <= revBefore {
		t.Fatalf("expected ClearAll to bump Rev: before=%d after=%d", revBefore, store.Rev())
	}
	revAfter := store.Rev()
	store.ClearAll()
	if store.Rev() != revAfter {
		t.Fatalf("expected empty ClearAll not to bump Rev")
	}
	var nilStore *ImageStore
	nilStore.ClearAll()
}

func makeSyntheticPNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var ihdr [17]byte
	copy(ihdr[0:4], "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:8], w)
	binary.BigEndian.PutUint32(ihdr[8:12], h)
	ihdr[12] = 8
	ihdr[13] = 2
	var lenBytes [4]byte
	binary.BigEndian.PutUint32(lenBytes[:], 13)
	buf.Write(lenBytes[:])
	buf.Write(ihdr[:])
	var crcBytes [4]byte
	binary.BigEndian.PutUint32(crcBytes[:], crc32.ChecksumIEEE(ihdr[:]))
	buf.Write(crcBytes[:])
	return buf.Bytes()
}

func TestImageStoreCapsAndNormalization(t *testing.T) {
	t.Run("count cap", func(t *testing.T) {
		store := NewImageStore()
		small := makeTestPNG(t, 16, 16, true, false)
		for range protocol.MaxPromptImages {
			if err := store.AddBytes("k", "", "image/png", small); err != nil {
				t.Fatalf("unexpected error before cap: %v", err)
			}
		}
		if err := store.AddBytes("k", "", "image/png", small); err == nil {
			t.Fatalf("expected error exceeding %d images", protocol.MaxPromptImages)
		}
		if store.Count("k") != protocol.MaxPromptImages {
			t.Fatalf("count = %d, want %d", store.Count("k"), protocol.MaxPromptImages)
		}
	})

	t.Run("total size cap", func(t *testing.T) {
		store := NewImageStore()
		bigA := makeSyntheticWebP(100, 100, 3<<20)
		bigB := makeSyntheticWebP(100, 100, (2<<20)+1024)
		if err := store.AddBytes("k", "a.webp", "image/webp", bigA); err != nil {
			t.Fatalf("first webp failed: %v", err)
		}
		if list := store.List("k"); len(list) != 1 || list[0].Width != 100 || list[0].Height != 100 || list[0].Thumb != nil {
			t.Fatalf("webp metadata unexpected: %+v", list)
		}
		if err := store.AddBytes("k", "b.webp", "image/webp", bigB); err == nil {
			t.Fatalf("expected total size cap error (>5 MiB)")
		}
		if store.Count("k") != 1 {
			t.Fatalf("store mutated after size cap error: count=%d", store.Count("k"))
		}
	})

	t.Run("oversized opaque image downscales and jpeg compresses", func(t *testing.T) {
		store := NewImageStore()
		large := makeTestPNG(t, 2600, 1300, true, true)
		if err := store.AddBytes("k", "retina.png", "image/png", large); err != nil {
			t.Fatalf("AddBytes oversized opaque: %v", err)
		}
		list := store.List("k")
		if len(list) != 1 {
			t.Fatalf("count = %d, want 1", len(list))
		}
		got := list[0]
		if got.MIMEType != "image/jpeg" {
			t.Fatalf("MIMEType = %q, want image/jpeg", got.MIMEType)
		}
		if got.Width != maxImageLongSide || got.Height != 1024 {
			t.Fatalf("size = %dx%d, want %dx1024", got.Width, got.Height, maxImageLongSide)
		}
		if len(got.Data) > protocol.MaxPromptImageBytes {
			t.Fatalf("compressed len = %d > %d", len(got.Data), protocol.MaxPromptImageBytes)
		}
		if got.Thumb == nil {
			t.Fatalf("expected non-nil thumb for compressed jpeg")
		}
	})

	t.Run("preserves animated gif and long screenshot under budget", func(t *testing.T) {
		store := NewImageStore()
		anim := makeAnimatedGIF(t, 40, 40)
		if err := store.AddBytes("k", "anim.gif", "image/gif", anim); err != nil {
			t.Fatalf("AddBytes animated gif: %v", err)
		}
		tall := makeTestPNG(t, 400, 2400, true, false)
		if err := store.AddBytes("k", "tall.png", "image/png", tall); err != nil {
			t.Fatalf("AddBytes tall screenshot: %v", err)
		}
		list := store.List("k")
		if len(list) != 2 {
			t.Fatalf("count = %d, want 2", len(list))
		}
		if list[0].MIMEType != "image/gif" || !bytes.Equal(list[0].Data, anim) {
			t.Fatalf("animated gif was modified")
		}
		if list[1].MIMEType != "image/png" || list[1].Width != 400 || list[1].Height != 2400 {
			t.Fatalf("long screenshot was modified: %+v", list[1])
		}
	})

	t.Run("oversized transparent png keeps png format and downscales", func(t *testing.T) {
		store := NewImageStore()
		transparent := makeTestPNG(t, 2400, 1200, false, false)
		if err := store.AddBytes("k", "alpha.png", "image/png", transparent); err != nil {
			t.Fatalf("AddBytes oversized transparent: %v", err)
		}
		got := store.List("k")[0]
		if got.MIMEType != "image/png" || got.Width != maxImageLongSide || got.Height != 1024 {
			t.Fatalf("transparent normalized = %s %dx%d", got.MIMEType, got.Width, got.Height)
		}
	})

	t.Run("rejects empty and unsupported bytes", func(t *testing.T) {
		store := NewImageStore()
		if err := store.AddBytes("k", "empty.png", "image/png", nil); err == nil {
			t.Fatalf("expected error on empty bytes")
		}
		if err := store.AddBytes("k", "vector.svg", "image/svg+xml", []byte("<svg></svg>")); err == nil {
			t.Fatalf("expected error on svg bytes")
		}
		if store.Has("k") {
			t.Fatalf("store should remain empty after rejected inputs")
		}
	})

	t.Run("rejects images exceeding dimension or pixel cap before full decode", func(t *testing.T) {
		store := NewImageStore()
		tooWide := makeSyntheticPNGHeader(20000, 100)
		if err := store.AddBytes("k", "wide.png", "image/png", tooWide); err == nil || !strings.Contains(err.Error(), "safety limit") {
			t.Fatalf("tooWide err = %v, want safety limit error", err)
		}
		tooManyPixels := makeSyntheticPNGHeader(10000, 10000)
		if err := store.AddBytes("k", "bomb.png", "image/png", tooManyPixels); err == nil || !strings.Contains(err.Error(), "safety limit") {
			t.Fatalf("tooManyPixels err = %v, want safety limit error", err)
		}
		hugeWebP := makeSyntheticWebP(20000, 100, 64)
		if err := store.AddBytes("k", "wide.webp", "image/webp", hugeWebP); err == nil || !strings.Contains(err.Error(), "safety limit") {
			t.Fatalf("hugeWebP err = %v, want safety limit error", err)
		}
		if store.Has("k") {
			t.Fatalf("store mutated after dimension-cap rejection")
		}
	})
}

func TestHandleImagePaste(t *testing.T) {
	dir := t.TempDir()
	imgFile := filepath.Join(dir, "finder-photo.png")
	filePNG := makeTestPNG(t, 32, 24, true, false)
	if err := os.WriteFile(imgFile, filePNG, 0o600); err != nil {
		t.Fatal(err)
	}
	screenshotPNG := makeTestPNG(t, 40, 40, true, false)

	store := NewImageStore()
	draft := ui.NewSignal("")
	var lastHandled bool
	var lastErr error

	tt := ui.NewTester(func() {
		c := ui.Current()
		in := ui.TextArea(draft).OnPaste(func(pasted string) bool {
			lastHandled, lastErr = HandleImagePaste(store, "k", pasted, c.Clipboard())
			return lastHandled
		})
		in.Label("editor").AutoFocus()
	}, 400, 200)

	t.Run("finder file list beats text and thumbnail", func(t *testing.T) {
		fd, err := transfer.FileData(imgFile)
		if err != nil {
			t.Fatal(err)
		}
		fileItem := fd.Items()[0]
		fileURL, _ := fileItem.Read(transfer.FileList)
		combined := transfer.New(transfer.NewItem(
			transfer.Bytes(transfer.FileList, fileURL),
			transfer.Bytes(transfer.Text, []byte("finder-photo.png")),
			transfer.Bytes(transfer.PNG, screenshotPNG),
		))
		tt.SetClipboardData(combined)
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
		if !lastHandled || lastErr != nil {
			t.Fatalf("finder paste: handled=%v err=%v", lastHandled, lastErr)
		}
		if draft.Peek() != "" {
			t.Fatalf("finder paste leaked filename text into draft: %q", draft.Peek())
		}
		list := store.List("k")
		if len(list) != 1 || list[0].Name != "finder-photo.png" || list[0].Width != 32 || list[0].Height != 24 {
			t.Fatalf("finder paste attached wrong image: %+v", list)
		}
	})

	t.Run("rich text beats bitmap", func(t *testing.T) {
		rich := transfer.New(transfer.NewItem(
			transfer.Bytes(transfer.Text, []byte("copied paragraph")),
			transfer.Bytes(transfer.PNG, screenshotPNG),
		))
		tt.SetClipboardData(rich)
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
		if lastHandled || lastErr != nil {
			t.Fatalf("rich text paste should not attach image: handled=%v err=%v", lastHandled, lastErr)
		}
		if draft.Peek() != "copied paragraph" {
			t.Fatalf("draft = %q, want 'copied paragraph'", draft.Peek())
		}
		if store.Count("k") != 1 {
			t.Fatalf("rich text paste unexpectedly attached image: count=%d", store.Count("k"))
		}
	})

	t.Run("pure screenshot png attaches", func(t *testing.T) {
		shot := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, screenshotPNG)))
		tt.SetClipboardData(shot)
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
		if !lastHandled || lastErr != nil {
			t.Fatalf("screenshot paste: handled=%v err=%v", lastHandled, lastErr)
		}
		if store.Count("k") != 2 {
			t.Fatalf("count = %d, want 2", store.Count("k"))
		}
	})

	checkClean(t, tt)
}

func TestHandleImageDrop(t *testing.T) {
	dir := t.TempDir()
	imgFile := filepath.Join(dir, "drop.png")
	txtFile := filepath.Join(dir, "notes.txt")
	pngData := makeTestPNG(t, 24, 24, true, false)
	if err := os.WriteFile(imgFile, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txtFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewImageStore()
	fd, err := transfer.FileData(txtFile, imgFile)
	if err != nil {
		t.Fatal(err)
	}
	handled, err := HandleImageDrop(store, "k", transfer.Drop{Data: fd})
	if !handled || err != nil || store.Count("k") != 1 || store.List("k")[0].Name != "drop.png" {
		t.Fatalf("file drop: handled=%v err=%v list=%+v", handled, err, store.List("k"))
	}

	rawDrop := transfer.Drop{Data: transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngData)))}
	handled, err = HandleImageDrop(store, "k", rawDrop)
	if !handled || err != nil || store.Count("k") != 2 {
		t.Fatalf("png drop: handled=%v err=%v count=%d", handled, err, store.Count("k"))
	}

	txtDrop := transfer.Drop{Data: transfer.TextData("plain text")}
	handled, err = HandleImageDrop(store, "k", txtDrop)
	if handled || err != nil || store.Count("k") != 2 {
		t.Fatalf("text drop should not handle: handled=%v err=%v count=%d", handled, err, store.Count("k"))
	}
}

func TestImageStripUI(t *testing.T) {
	store := NewImageStore()
	if err := store.AddBytes("k", "shot.png", "image/png", makeTestPNG(t, 48, 36, true, false)); err != nil {
		t.Fatal(err)
	}
	if err := store.AddBytes("k", "clip.webp", "image/webp", makeSyntheticWebP(64, 64, 128)); err != nil {
		t.Fatal(err)
	}

	var removed []string
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(400), s.Height(200)).Children(func() {
			ImageStrip(func() []PendingImage {
				_ = store.Rev()
				return store.List("k")
			}, func(id string) {
				removed = append(removed, id)
				store.Remove("k", id)
			})
		})
	}, 400, 200)

	if !tt.HasText("WEBP") {
		t.Fatalf("ImageStrip missing WebP fallback badge: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed("shot.png"); !ok {
		t.Fatalf("ImageStrip missing thumbnail image for shot.png")
	}
	if err := tt.Click(locales.Close() + " shot.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(removed) != 1 || store.Count("k") != 1 {
		t.Fatalf("remove shot.png failed: removed=%v count=%d", removed, store.Count("k"))
	}
	if err := tt.Click(locales.Close() + " clip.webp"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if store.Has("k") || tt.HasText("WEBP") {
		t.Fatalf("expected strip hidden after removing all images: %q", tt.Texts())
	}
	checkClean(t, tt)
}
