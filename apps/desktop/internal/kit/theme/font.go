package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	DefaultFontSize = 12
	designFontSize  = 13
	MinFontSize     = 11
	MaxFontSize     = 18
)

var baseFontSize = ui.NewSignal(DefaultFontSize)

func NormalizeFontSize(size int) int {
	if size < MinFontSize || size > MaxFontSize {
		return DefaultFontSize
	}
	return size
}

func SetFontSize(size int) { baseFontSize.Set(NormalizeFontSize(size)) }

func BaseFontSize() int { return baseFontSize.Get() }

func scaled(size float32, base int) float32 {
	return size * float32(base) / designFontSize
}

func FontPoints(size float32) float32 { return scaled(size, BaseFontSize()) }

func FontSize(size float32) s.Attr {
	return s.FontSize(func() float32 { return FontPoints(size) })
}

func PaintFontSize(size float32) s.Attr {
	return s.FontSize(scaled(size, baseFontSize.Peek()))
}

func TextHeight(height float32) s.Attr {
	return s.Height(func() s.Length { return s.Px(scaled(height, BaseFontSize())) })
}
