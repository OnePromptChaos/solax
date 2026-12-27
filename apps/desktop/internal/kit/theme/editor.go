package theme

import (
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"
)

func ApplyEditorTokens(ct *editor.Theme, name string, dark bool) {
	if name != VSCode {
		return
	}
	tok := func(k editor.TokenKind, hex string) { ct.Tokens[k].Color = s.Hex(hex) }
	if dark {
		tok(editor.TokenKeyword, "#569cd6")
		tok(editor.TokenOperator, "#d4d4d4")
		tok(editor.TokenType, "#4ec9b0")
		tok(editor.TokenFunction, "#dcdcaa")
		tok(editor.TokenMeta, "#c586c0")
		tok(editor.TokenVariable, "#9cdcfe")
		tok(editor.TokenProperty, "#9cdcfe")
		tok(editor.TokenConstant, "#4fc1ff")
		tok(editor.TokenNumber, "#b5cea8")
		tok(editor.TokenAttribute, "#9cdcfe")
		tok(editor.TokenString, "#ce9178")
		tok(editor.TokenEscape, "#d7ba7d")
		tok(editor.TokenRegexp, "#d16969")
		tok(editor.TokenTag, "#569cd6")
		tok(editor.TokenComment, "#6a9955")
		tok(editor.TokenHeading, "#569cd6")
		tok(editor.TokenLink, "#4fc1ff")
		tok(editor.TokenCode, "#ce9178")
		tok(editor.TokenInserted, "#73c991")
		tok(editor.TokenDeleted, "#f48771")
		tok(editor.TokenInvalid, "#f44747")
		return
	}
	tok(editor.TokenKeyword, "#0000ff")
	tok(editor.TokenOperator, "#202020")
	tok(editor.TokenType, "#267f99")
	tok(editor.TokenFunction, "#795e26")
	tok(editor.TokenMeta, "#af00db")
	tok(editor.TokenVariable, "#001080")
	tok(editor.TokenProperty, "#001080")
	tok(editor.TokenConstant, "#0070c1")
	tok(editor.TokenNumber, "#098658")
	tok(editor.TokenAttribute, "#e50000")
	tok(editor.TokenString, "#a31515")
	tok(editor.TokenEscape, "#ee0000")
	tok(editor.TokenRegexp, "#811f3f")
	tok(editor.TokenTag, "#800000")
	tok(editor.TokenComment, "#008000")
	tok(editor.TokenHeading, "#800000")
	tok(editor.TokenLink, "#0069cc")
	tok(editor.TokenCode, "#a31515")
	tok(editor.TokenInserted, "#587c0c")
	tok(editor.TokenDeleted, "#ad0707")
	tok(editor.TokenInvalid, "#cd3131")
}

func FileExtColor(fp string) func(*Palette) s.Color {
	switch strings.ToLower(path.Ext(strings.TrimSpace(fp))) {
	case ".go":
		return func(pal *Palette) s.Color {
			if pal.Dark {
				return s.Hex("#4ec9e1")
			}
			return s.Hex("#007d9c")
		}
	case ".md", ".markdown":
		return func(pal *Palette) s.Color { return pal.Accent }
	case ".json", ".yaml", ".yml", ".toml":
		return func(pal *Palette) s.Color { return pal.Attention }
	case ".ts", ".tsx":
		return func(pal *Palette) s.Color {
			if pal.Dark {
				return s.Hex("#60a5fa")
			}
			return s.Hex("#2563eb")
		}
	case ".js", ".jsx", ".mjs", ".cjs":
		return func(pal *Palette) s.Color {
			if pal.Dark {
				return s.Hex("#e5c07b")
			}
			return s.Hex("#a16207")
		}
	default:
		return nil
	}
}
