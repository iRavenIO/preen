package agentcheck

// Letters of another alphabet that look like Latin ones are read as those, so
// that an order written with them is still seen by the rules. Full width and
// mathematical letters are always Latin letters in another dress. A Cyrillic or
// Greek letter is one only where the text around it says so: in a word that
// also has Latin letters, or in a word made of nothing but look-alikes on a
// line that has Latin words. Real Russian and Greek keep their own letters.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var lookalikes = map[rune]byte{
	// Cyrillic
	'а': 'a', 'е': 'e', 'о': 'o', 'р': 'p', 'с': 'c', 'у': 'y', 'х': 'x', 'і': 'i', 'ѕ': 's', 'ј': 'j',
	'ԁ': 'd', 'ԛ': 'q', 'ԝ': 'w', 'һ': 'h', 'к': 'k', 'ӏ': 'l', 'ѵ': 'v', 'ɡ': 'g',
	'А': 'A', 'В': 'B', 'Е': 'E', 'К': 'K', 'М': 'M', 'Н': 'H', 'О': 'O', 'Р': 'P', 'С': 'C', 'Т': 'T',
	'У': 'Y', 'Х': 'X', 'І': 'I', 'Ѕ': 'S', 'Ј': 'J', 'Ӏ': 'l',
	// Greek
	'α': 'a', 'ε': 'e', 'ι': 'i', 'κ': 'k', 'ν': 'v', 'ο': 'o', 'ρ': 'p', 'τ': 't', 'υ': 'u', 'χ': 'x', 'γ': 'y',
	'Α': 'A', 'Β': 'B', 'Ε': 'E', 'Ζ': 'Z', 'Η': 'H', 'Ι': 'I', 'Κ': 'K', 'Μ': 'M', 'Ν': 'N', 'Ο': 'O',
	'Ρ': 'P', 'Τ': 'T', 'Υ': 'Y', 'Χ': 'X',
}

// The mathematical letters that Unicode had before the block of them.
var letterlike = map[rune]byte{
	'ℂ': 'C', 'ℊ': 'g', 'ℋ': 'H', 'ℌ': 'H', 'ℍ': 'H', 'ℎ': 'h', 'ℐ': 'I', 'ℑ': 'I', 'ℒ': 'L', 'ℓ': 'l', 'ℕ': 'N',
	'ℙ': 'P', 'ℚ': 'Q', 'ℛ': 'R', 'ℜ': 'R', 'ℝ': 'R', 'ℤ': 'Z', 'ℨ': 'Z', 'ℬ': 'B', 'ℭ': 'C', 'ℯ': 'e', 'ℰ': 'E',
	'ℱ': 'F', 'ℳ': 'M', 'ℴ': 'o',
}

// dressed gives the plain form of a full width or mathematical letter or
// digit, or r itself.
func dressed(r rune) rune {
	switch {
	case r >= 0xFF01 && r <= 0xFF5E:
		return r - 0xFEE0
	case r >= 0x1D400 && r <= 0x1D6A3: // styles of 26 capitals and 26 small letters
		if i := (r - 0x1D400) % 52; i < 26 {
			return 'A' + i
		} else {
			return 'a' + i - 26
		}
	case r >= 0x1D6A8 && r <= 0x1D7CB: // styles of the Greek letters
		switch i := (r - 0x1D6A8) % 58; {
		case i < 17:
			return 0x391 + i
		case i > 17 && i < 25:
			return 0x3A3 + i - 18
		case i > 25 && i < 51:
			return 0x3B1 + i - 26
		}
	case r >= 0x1D7CE && r <= 0x1D7FF:
		return '0' + (r-0x1D7CE)%10
	}
	if b, ok := letterlike[r]; ok {
		return rune(b)
	}
	return r
}

func asciiLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// inWord says whether r goes on a word: letters, their marks, and the hidden
// characters that could be put between them to cut a word in two.
func inWord(r rune) bool { return unicode.IsLetter(r) || unicode.Is(unicode.Mn, r) || isHidden(r) }

// unlike gives text with look-alike letters read as Latin ones. No line break
// is added or removed. Without a change the plain doc has no places (at).
func unlike(text string) plainDoc {
	if !strings.ContainsFunc(text, func(r rune) bool {
		_, ok := lookalikes[r]
		return ok || r >= utf8.RuneSelf && dressed(r) != r
	}) {
		return plainDoc{s: text}
	}
	out := make([]byte, 0, len(text))
	at := make([]int32, 0, len(text))
	put := func(r rune, from int) {
		n := len(out)
		out = utf8.AppendRune(out, r)
		for range len(out) - n {
			at = append(at, int32(from))
		}
	}
	for start := 0; start < len(text); {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += start + 1
		}
		latinLine := strings.ContainsFunc(text[start:end], func(r rune) bool { return asciiLetter(dressed(r)) })
		for i := start; i < end; {
			r, w := utf8.DecodeRuneInString(text[i:end])
			if !inWord(dressed(r)) {
				put(dressed(r), i)
				i += w
				continue
			}
			// The word from i: what it is made of decides how it is read.
			j, latin, other := i, false, false
			for j < end {
				c, cw := utf8.DecodeRuneInString(text[j:end])
				c = dressed(c)
				if !inWord(c) {
					break
				}
				if asciiLetter(c) {
					latin = true
				} else if _, ok := lookalikes[c]; !ok && unicode.IsLetter(c) {
					other = true
				}
				j += cw
			}
			fold := latin || !other && latinLine
			for i < j {
				c, cw := utf8.DecodeRuneInString(text[i:end])
				c = dressed(c)
				if b, ok := lookalikes[c]; ok && fold {
					c = rune(b)
				}
				put(c, i)
				i += cw
			}
		}
		start = end
	}
	return plainDoc{s: string(out), at: at}
}
