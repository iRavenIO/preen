package geo

import (
	"strings"
	"unicode"
)

// foldBase lists, per base letter, the lower-case Latin letters with marks
// that fold to it: Latin-1, Latin Extended-A, the Romanian, pinyin and
// Vietnamese letters of Latin Extended-B and Latin Extended Additional.
var foldBase = map[string]string{
	"a": "àáâãäåāăąǎạảấầẩẫậắằẳẵặ",
	"c": "çćĉċč",
	"d": "ďđð",
	"e": "èéêëēĕėęěẹẻẽếềểễệ",
	"g": "ĝğġģ",
	"h": "ĥħ",
	"i": "ìíîïĩīĭįıǐỉị",
	"j": "ĵ",
	"k": "ķ",
	"l": "ĺļľŀł",
	"n": "ñńņňŉ",
	"o": "òóôõöøōŏőǒơọỏốồổỗộớờởỡợ",
	"r": "ŕŗř",
	"s": "śŝşšș",
	"t": "ţťŧț",
	"u": "ùúûüũūŭůűųǔưụủứừửữự",
	"w": "ŵ",
	"y": "ýÿŷỳỵỷỹ",
	"z": "źżž",
}

var foldTable = func() map[rune]string {
	m := map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'þ': "th"}
	for base, marked := range foldBase {
		for _, r := range marked {
			m[r] = base
		}
	}
	return m
}()

// Fold makes a name ready to compare with no case and no accents: lower case,
// the Latin letters with marks of foldBase as their base letter, and combining
// marks (U+0300 to U+036F) left out. Other letters stay as they are.
func Fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		r = unicode.ToLower(r)
		if f, ok := foldTable[r]; ok {
			b.WriteString(f)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
