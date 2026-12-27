package widget

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/icon"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/theme"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	maxImageLongSide      = 2048
	imageThumbSide        = 128
	longScreenshotAspect  = 3
	maxRawImageInputBytes = 64 << 20
	maxImageDimension     = 16384
	maxImagePixels        = 64_000_000
)

var jpegQualitySteps = []int{85, 75, 65}

var imageClipboardFormats = []transfer.Format{
	transfer.PNG,
	transfer.Format("image/jpeg"),
	transfer.Format("image/gif"),
	transfer.Format("image/webp"),
}

type PendingImage struct {
	ID       string
	Name     string
	MIMEType string
	Data     []byte
	Base64   string
	Width    int
	Height   int
	Thumb    *ui.Bitmap
}

type ImageStore struct {
	seq   uint64
	rev   *ui.Signal[uint64]
	byKey map[string][]PendingImage
}

func NewImageStore() *ImageStore {
	return &ImageStore{
		rev:   ui.NewSignal(uint64(0)),
		byKey: map[string][]PendingImage{},
	}
}

func (is *ImageStore) Rev() uint64 {
	if is == nil {
		return 0
	}
	return is.rev.Get()
}

func (is *ImageStore) List(key string) []PendingImage {
	if is == nil {
		return nil
	}
	cur := is.byKey[key]
	if len(cur) == 0 {
		return nil
	}
	return slices.Clone(cur)
}

func (is *ImageStore) Count(key string) int {
	if is == nil {
		return 0
	}
	return len(is.byKey[key])
}

func (is *ImageStore) Has(key string) bool {
	return is.Count(key) > 0
}

func (is *ImageStore) Blocks(key string) []acp.ContentBlockImage {
	if is == nil {
		return nil
	}
	cur := is.byKey[key]
	if len(cur) == 0 {
		return nil
	}
	out := make([]acp.ContentBlockImage, len(cur))
	for i, img := range cur {
		out[i] = acp.ContentBlockImage{
			Data:     img.Base64,
			MIMEType: acp.MediaType(img.MIMEType),
		}
	}
	return out
}

func (is *ImageStore) AddBytes(key, name, mime string, raw []byte) error {
	if is == nil {
		return errors.New("image store is nil")
	}
	if len(raw) == 0 {
		return errors.New("image data is empty")
	}
	if len(raw) > maxRawImageInputBytes {
		return fmt.Errorf("image exceeds maximum input size of %d MiB", maxRawImageInputBytes>>20)
	}
	cur := is.byKey[key]
	if len(cur) >= protocol.MaxPromptImages {
		return fmt.Errorf("at most %d images can be attached", protocol.MaxPromptImages)
	}
	used := 0
	for _, img := range cur {
		used += len(img.Data)
	}
	budget := protocol.MaxPromptImageBytes - used
	if budget <= 0 {
		return fmt.Errorf("total image size exceeds %d MiB limit", protocol.MaxPromptImageBytes>>20)
	}

	finalData, finalMIME, w, h, err := normalizeImageBytes(raw, mime, name, budget)
	if err != nil {
		return err
	}
	thumb, _ := ui.DecodeBitmapScaled(finalData, imageThumbSide)

	is.seq++
	id := fmt.Sprintf("img-%d", is.seq)
	displayName := strings.TrimSpace(name)
	if displayName == "" {
		displayName = fmt.Sprintf("image-%d%s", is.seq, protocol.ImageExt(finalMIME))
	}
	entry := PendingImage{
		ID:       id,
		Name:     displayName,
		MIMEType: finalMIME,
		Data:     finalData,
		Base64:   base64.StdEncoding.EncodeToString(finalData),
		Width:    w,
		Height:   h,
		Thumb:    thumb,
	}
	is.byKey[key] = append(slices.Clone(cur), entry)
	is.bump()
	return nil
}

func (is *ImageStore) AddFile(key, filePath string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory", filepath.Base(filePath))
	}
	if info.Size() > maxRawImageInputBytes {
		return fmt.Errorf("image exceeds maximum input size of %d MiB", maxRawImageInputBytes>>20)
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	mime := detectImageMIME(imageMIMEFromExt(filepath.Ext(filePath)), raw)
	return is.AddBytes(key, filepath.Base(filePath), mime, raw)
}

func (is *ImageStore) Remove(key, id string) {
	if is == nil {
		return
	}
	cur := is.byKey[key]
	if len(cur) == 0 {
		return
	}
	next := slices.DeleteFunc(slices.Clone(cur), func(img PendingImage) bool { return img.ID == id })
	if len(next) == len(cur) {
		return
	}
	if len(next) == 0 {
		delete(is.byKey, key)
	} else {
		is.byKey[key] = next
	}
	is.bump()
}

func (is *ImageStore) RemoveSent(key string, sent []PendingImage) {
	if is == nil || len(sent) == 0 {
		return
	}
	cur := is.byKey[key]
	if len(cur) == 0 {
		return
	}
	ids := make(map[string]struct{}, len(sent))
	for _, img := range sent {
		ids[img.ID] = struct{}{}
	}
	next := slices.DeleteFunc(slices.Clone(cur), func(img PendingImage) bool {
		_, ok := ids[img.ID]
		return ok
	})
	if len(next) == len(cur) {
		return
	}
	if len(next) == 0 {
		delete(is.byKey, key)
	} else {
		is.byKey[key] = next
	}
	is.bump()
}

func (is *ImageStore) Clear(key string) {
	if is == nil {
		return
	}
	if _, ok := is.byKey[key]; !ok {
		return
	}
	delete(is.byKey, key)
	is.bump()
}

func (is *ImageStore) ClearAll() {
	if is == nil || len(is.byKey) == 0 {
		return
	}
	clear(is.byKey)
	is.bump()
}

func (is *ImageStore) bump() {
	is.rev.Update(func(n uint64) uint64 { return n + 1 })
}

func IsImageFilePath(p string) bool {
	return imageMIMEFromExt(filepath.Ext(p)) != ""
}

func ImageDropFormats() []transfer.Format {
	out := make([]transfer.Format, 0, len(imageClipboardFormats)+1)
	out = append(out, transfer.FileList)
	out = append(out, imageClipboardFormats...)
	return out
}

func AddImageFiles(store *ImageStore, key string, paths []string) (added int, err error) {
	if store == nil {
		return 0, nil
	}
	var firstErr error
	for _, p := range paths {
		if !IsImageFilePath(p) {
			continue
		}
		if e := store.AddFile(key, p); e != nil {
			if firstErr == nil {
				firstErr = e
			}
			continue
		}
		added++
	}
	return added, firstErr
}

func HandleImagePaste(store *ImageStore, key, pastedText string, cb ui.Clipboard) (handled bool, err error) {
	if store == nil {
		return false, nil
	}
	formats := cb.Formats()

	if slices.Contains(formats, transfer.FileList) {
		data := cb.Data(transfer.FileList)
		if files, ferr := data.Files(); ferr == nil && len(files) > 0 {
			var imageFiles []string
			for _, f := range files {
				if IsImageFilePath(f) {
					imageFiles = append(imageFiles, f)
				}
			}
			if len(imageFiles) > 0 {
				_, addErr := AddImageFiles(store, key, imageFiles)
				return true, addErr
			}
		}
	}

	if strings.TrimSpace(pastedText) != "" {
		return false, nil
	}

	if fmtMatch, ok := transfer.PreferredFormat(formats, imageClipboardFormats...); ok {
		data := cb.Data(fmtMatch)
		if raw, rerr := data.Read(fmtMatch); rerr == nil && len(raw) > 0 {
			return true, store.AddBytes(key, "", string(fmtMatch), raw)
		}
	}
	return false, nil
}

func HandleImageDrop(store *ImageStore, key string, drop transfer.Drop) (handled bool, err error) {
	if store == nil {
		return false, nil
	}
	if files, ferr := drop.Data.Files(); ferr == nil && len(files) > 0 {
		var imageFiles []string
		for _, f := range files {
			if IsImageFilePath(f) {
				imageFiles = append(imageFiles, f)
			}
		}
		if len(imageFiles) > 0 {
			_, addErr := AddImageFiles(store, key, imageFiles)
			return true, addErr
		}
	}
	if fmtMatch, ok := drop.Data.Preferred(imageClipboardFormats...); ok {
		if raw, rerr := drop.Data.Read(fmtMatch); rerr == nil && len(raw) > 0 {
			return true, store.AddBytes(key, "", string(fmtMatch), raw)
		}
	}
	return false, nil
}

func ImageStrip(images func() []PendingImage, onRemove func(id string)) {
	if images == nil {
		return
	}
	hasImages := ui.NewMemo(func() bool { return len(images()) > 0 })
	ui.Show(hasImages.Get, func() {
		ui.Row().Key("pending-images").Style(
			s.Padding(10, 14, 0, 14), s.Gap(8), s.Wrap(true), s.Align(s.Center),
		).Children(func() {
			ui.Dynamic(func() {
				for _, img := range images() {
					item := img
					imageThumbCard(item, onRemove)
				}
			})
		})
	})
}

func imageThumbCard(img PendingImage, onRemove func(id string)) {
	tip := pendingImageTooltip(img)
	ui.Box().Key("image-"+img.ID).Tooltip(tip).Style(
		s.Width(52), s.Height(52), s.Radius(8), s.BorderWidth(1),
		s.BorderColor(theme.Divider), s.Background(theme.Chip),
		s.Overflow(s.Clip), s.NoShrink(true),
	).Children(func() {
		if img.Thumb != nil {
			ui.Image(img.Thumb).Fit(ui.Cover).Label(img.Name).Style(s.Width(s.Fill), s.Height(s.Fill))
		} else {
			ui.Column().Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(2),
			).Children(func() {
				ui.Icon(icon.Doc).Style(s.Width(16), s.Height(16), s.TextColor(theme.TextMuted))
				ui.Text(imageShortBadge(img.MIMEType, img.Name)).Style(
					theme.FontSize(9.5), s.FontWeight(600), s.TextColor(theme.TextMuted), s.SingleLine(true),
				)
			})
		}
		if onRemove != nil {
			label := locales.Close()
			if img.Name != "" {
				label += " " + img.Name
			}
			ui.ButtonBase().Key("image-remove-"+img.ID).
				Label(label).
				Tooltip(locales.Close()).
				Style(
					s.Position(s.Absolute), s.Top(3), s.Right(3),
					s.Width(16), s.Height(16), s.Radius(8),
					s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						pal := theme.For()
						return s.Of(
							s.Background(s.RGBA(18, 22, 28, 0.72)),
							s.TextColor(s.Hex("#ffffff")),
							s.Hover(s.Background(pal.Danger), s.TextColor(pal.OnSolid)),
						)
					}),
				).
				OnClick(func() { onRemove(img.ID) }).
				Children(func() {
					ui.Icon(icon.Close).Style(s.Width(8), s.Height(8))
				})
		}
	})
}

func pendingImageTooltip(img PendingImage) string {
	var meta []string
	if img.Width > 0 && img.Height > 0 {
		meta = append(meta, fmt.Sprintf("%d×%d", img.Width, img.Height))
	}
	if len(img.Data) > 0 {
		meta = append(meta, formatByteSize(len(img.Data)))
	}
	detail := strings.Join(meta, " · ")
	switch {
	case img.Name == "":
		return detail
	case detail == "":
		return img.Name
	default:
		return img.Name + "\n" + detail
	}
}

func imageShortBadge(mime, name string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return "PNG"
	case "image/jpeg":
		return "JPG"
	case "image/gif":
		return "GIF"
	case "image/webp":
		return "WEBP"
	}
	ext := strings.TrimPrefix(strings.ToUpper(filepath.Ext(name)), ".")
	if ext != "" && len(ext) <= 4 {
		return ext
	}
	return "IMG"
}

func formatByteSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", (n+512)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func imageMIMEFromExt(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

func detectImageMIME(hint string, raw []byte) string {
	sniffed := strings.ToLower(strings.TrimSpace(http.DetectContentType(raw)))
	if protocol.AllowedImageMIME(sniffed) {
		return sniffed
	}
	if isWebPBytes(raw) {
		return "image/webp"
	}
	normalizedHint := strings.ToLower(strings.TrimSpace(hint))
	if normalizedHint == "image/jpg" {
		normalizedHint = "image/jpeg"
	}
	if strings.HasPrefix(sniffed, "image/") {
		return sniffed
	}
	return normalizedHint
}

func isWebPBytes(raw []byte) bool {
	return len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP"
}

func webpDimensions(raw []byte) (int, int) {
	if !isWebPBytes(raw) || len(raw) < 30 {
		return 0, 0
	}
	chunk := string(raw[12:16])
	switch chunk {
	case "VP8X":
		w := 1 + (int(raw[24]) | int(raw[25])<<8 | int(raw[26])<<16)
		h := 1 + (int(raw[27]) | int(raw[28])<<8 | int(raw[29])<<16)
		return w, h
	case "VP8 ":
		if raw[23] == 0x9d && raw[24] == 0x01 && raw[25] == 0x2a {
			w := int(binary.LittleEndian.Uint16(raw[26:28])) & 0x3fff
			h := int(binary.LittleEndian.Uint16(raw[28:30])) & 0x3fff
			return w, h
		}
	case "VP8L":
		if raw[20] == 0x2f {
			bits := binary.LittleEndian.Uint32(raw[21:25])
			w := int(bits&0x3fff) + 1
			h := int((bits>>14)&0x3fff) + 1
			return w, h
		}
	}
	return 0, 0
}

func validateImageDimensions(w, h int) error {
	if w <= 0 || h <= 0 {
		return errors.New("image has invalid dimensions")
	}
	if w > maxImageDimension || h > maxImageDimension || int64(w)*int64(h) > maxImagePixels {
		return fmt.Errorf("image dimensions %d×%d exceed safety limit", w, h)
	}
	return nil
}

func normalizeImageBytes(raw []byte, hintMIME, name string, budget int) ([]byte, string, int, int, error) {
	mime := detectImageMIME(hintMIME, raw)
	if mime == "" {
		mime = imageMIMEFromExt(filepath.Ext(name))
	}

	if mime == "image/webp" {
		if !isWebPBytes(raw) {
			return nil, "", 0, 0, errors.New("invalid WebP image data")
		}
		if len(raw) > budget {
			return nil, "", 0, 0, fmt.Errorf("image exceeds remaining %s size limit", formatByteSize(budget))
		}
		w, h := webpDimensions(raw)
		if w > 0 || h > 0 {
			if err := validateImageDimensions(w, h); err != nil {
				return nil, "", 0, 0, err
			}
		}
		return bytes.Clone(raw), "image/webp", w, h, nil
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("unsupported or corrupt image: %w", err)
	}
	if err := validateImageDimensions(cfg.Width, cfg.Height); err != nil {
		return nil, "", 0, 0, err
	}

	if mime == "image/gif" && isAnimatedGIF(raw) {
		if len(raw) > budget {
			return nil, "", 0, 0, fmt.Errorf("animated GIF exceeds remaining %s size limit", formatByteSize(budget))
		}
		return bytes.Clone(raw), "image/gif", cfg.Width, cfg.Height, nil
	}

	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("unsupported or corrupt image: %w", err)
	}
	if !protocol.AllowedImageMIME(mime) {
		switch format {
		case "png":
			mime = "image/png"
		case "jpeg":
			mime = "image/jpeg"
		case "gif":
			mime = "image/gif"
		}
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if mime == "image/jpeg" {
		if orient := jpegEXIFOrientation(raw); orient >= 5 && orient <= 8 {
			w, h = h, w
		}
	}
	longSide := max(w, h)
	shortSide := min(w, h)
	isLongShot := shortSide > 0 && longSide >= shortSide*longScreenshotAspect

	if protocol.AllowedImageMIME(mime) && len(raw) <= budget && (longSide <= maxImageLongSide || isLongShot) {
		return bytes.Clone(raw), mime, w, h, nil
	}

	nrgba := toNRGBA(img)
	if mime == "image/jpeg" {
		if orient := jpegEXIFOrientation(raw); orient > 1 {
			nrgba = applyEXIFOrientation(nrgba, orient)
		}
	}
	w, h = nrgba.Bounds().Dx(), nrgba.Bounds().Dy()
	longSide = max(w, h)

	if longSide > maxImageLongSide && (!isLongShot || len(raw) > budget) {
		dstW, dstH := fitLongSide(w, h, maxImageLongSide)
		nrgba = downscaleNRGBA(nrgba, dstW, dstH)
		w, h = dstW, dstH
	}

	if nrgbaIsOpaque(nrgba) {
		for _, q := range jpegQualitySteps {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, nrgba, &jpeg.Options{Quality: q}); err != nil {
				return nil, "", 0, 0, err
			}
			if buf.Len() <= budget {
				return buf.Bytes(), "image/jpeg", w, h, nil
			}
		}
		return nil, "", 0, 0, fmt.Errorf("image exceeds remaining %s size limit", formatByteSize(budget))
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, nrgba); err != nil {
		return nil, "", 0, 0, err
	}
	if buf.Len() <= budget {
		return buf.Bytes(), "image/png", w, h, nil
	}
	return nil, "", 0, 0, fmt.Errorf("image exceeds remaining %s size limit", formatByteSize(budget))
}

func isAnimatedGIF(raw []byte) bool {
	g, err := gif.DecodeAll(bytes.NewReader(raw))
	return err == nil && len(g.Image) > 1
}

func fitLongSide(w, h, maxSide int) (int, int) {
	if maxSide <= 0 || (w <= maxSide && h <= maxSide) {
		return w, h
	}
	if w >= h {
		return maxSide, max(h*maxSide/w, 1)
	}
	return max(w*maxSide/h, 1), maxSide
}

func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	if m, ok := src.(*image.NRGBA); ok && b.Min == (image.Point{}) {
		return m
	}
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func nrgbaIsOpaque(img *image.NRGBA) bool {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := range h {
		row := img.Pix[y*img.Stride:]
		for x := range w {
			if row[x*4+3] != 0xff {
				return false
			}
		}
	}
	return true
}

func downscaleNRGBA(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := range dstH {
		y0 := y * srcH / dstH
		y1 := max((y+1)*srcH/dstH, y0+1)
		for x := range dstW {
			x0 := x * srcW / dstW
			x1 := max((x+1)*srcW/dstW, x0+1)
			var sumR, sumG, sumB, sumA uint64
			count := uint64((x1 - x0) * (y1 - y0))
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride:]
				for sx := x0; sx < x1; sx++ {
					i := sx * 4
					a := uint64(row[i+3])
					sumA += a
					sumR += uint64(row[i]) * a
					sumG += uint64(row[i+1]) * a
					sumB += uint64(row[i+2]) * a
				}
			}
			di := y*dst.Stride + x*4
			outA := (sumA + count/2) / count
			dst.Pix[di+3] = uint8(outA)
			if sumA > 0 {
				dst.Pix[di] = uint8((sumR + sumA/2) / sumA)
				dst.Pix[di+1] = uint8((sumG + sumA/2) / sumA)
				dst.Pix[di+2] = uint8((sumB + sumA/2) / sumA)
			}
		}
	}
	return dst
}

func jpegEXIFOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(jpg); {
		if jpg[i] != 0xff {
			return 0
		}
		marker := jpg[i+1]
		size := int(binary.BigEndian.Uint16(jpg[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(jpg) {
			return 0
		}
		seg := jpg[i+4 : i+2+size]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return parseTIFFOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 0
}

func parseTIFFOrientation(t []byte) int {
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	n := int(bo.Uint16(t[ifd:]))
	for e := ifd + 2; e+12 <= len(t) && n > 0; e, n = e+12, n-1 {
		if bo.Uint16(t[e:]) == 0x0112 && bo.Uint16(t[e+2:]) == 3 {
			if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}

func applyEXIFOrientation(src *image.NRGBA, o int) *image.NRGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 && o <= 8 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			si := sy*src.Stride + sx*4
			di := y*dst.Stride + x*4
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
