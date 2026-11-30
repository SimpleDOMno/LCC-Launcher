//go:build linux

package main

import (
	_ "embed"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
)

// T-1056: the Go fonts have no CJK glyphs, so Japanese, Korean and Chinese would show empty boxes on Linux. A subset of
// Noto Sans CJK SC (SIL Open Font License 1.1, https://github.com/notofonts/noto-cjk) with only the characters that the launcher
// strings use (fonts/cjk-chars.txt, made with pyftsubset) is added as a fallback face; it is about 96 KB. Nicknames and chat
// in CJK that are not in the subset still show as boxes.
//
//go:embed fonts/NotoSansCJKsc-Regular-subset.otf
var cjkFontData []byte

func fontCollection() []font.FontFace {
	faces := gofont.Collection()
	if f, err := opentype.Parse(cjkFontData); err == nil {
		// the same outlines serve every weight the launcher asks for (a missing weight would not fall back and shows boxes)
		for _, weight := range []font.Weight{font.Normal, font.Medium, font.Bold} {
			faces = append(faces, font.FontFace{Font: font.Font{Typeface: "Noto Sans CJK", Weight: weight}, Face: f})
		}
	}
	return faces
}
