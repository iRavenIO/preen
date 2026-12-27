package agentcheck

// The plain form of a text, which the word rules read: a planted sentence
// must not slip past them by its blanks, quotes, marks or letter forms. Each
// byte of the plain form keeps the place it came from, so that the line, the
// excerpt and the masking stay those of the file.

import (
	"unicode"
	"unicode/utf8"
)

type plainDoc struct {
	s, low string
	// at holds for each byte of s the offset in the original of the character
	// it came from.
	at []int32
}

// origin gives the span in text of the plain span [a,b).
func (p *plainDoc) origin(text string, a, b int) (int, int) {
	if len(p.at) == 0 || a >= len(p.at) {
		return len(text), len(text)
	}
	s := int(p.at[a])
	e := s
	if b > a {
		last := int(p.at[b-1])
		_, w := utf8.DecodeRuneInString(text[last:])
		e = last + w
	}
	return s, e
}

// foldRune is the one form of letters and quotes that are written in several.
func foldRune(r rune) rune {
	switch r {
	case '‘', '’', '‚', '‛', '′', 'ʼ':
		return '\''
	case '“', '”', '„', '‟', '″':
		return '"'
	case 'ي', 'ى':
		return 'ی'
	case 'ك':
		return 'ک'
	}
	return r
}

// halfSpace joins the parts of a Persian word; the rules read it as a blank.
const halfSpace = 0x200C

func isPlainBlank(r rune) bool {
	return r == '\t' || r == ' ' || r == halfSpace || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Zs, r)
}

func asciiAlnumAt(s string, i int) bool { return i >= 0 && i < len(s) && isAlnum(s[i]) }

// plainForm reads text once. A run of blanks of any kind becomes one space;
// the blanks and quote marks around a line break go, and the rules take the
// break itself as a blank. Curly quotes become straight; Markdown marks and
// hidden characters are dropped.
func plainForm(text string) plainDoc {
	out := make([]byte, 0, len(text))
	at := make([]int32, 0, len(text))
	last := func() byte {
		if len(out) == 0 {
			return '\n'
		}
		return out[len(out)-1]
	}
	put := func(r rune, from int) {
		n := len(out)
		out = utf8.AppendRune(out, r)
		for range len(out) - n {
			at = append(at, int32(from))
		}
	}
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == '\n':
			if last() == ' ' {
				out, at = out[:len(out)-1], at[:len(at)-1]
			}
			put('\n', i)
			for i++; i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '>'); i++ {
			}
			continue
		case isPlainBlank(r):
			if c := last(); c != ' ' && c != '\n' {
				put(' ', i)
			}
		case r == '\r' || isHidden(r) || r == 'ـ' || r == '*' || r == '`':
		case r == '~' && (i+1 < len(text) && text[i+1] == '~' || i > 0 && text[i-1] == '~'):
		case r == '_' && !(asciiAlnumAt(text, i-1) && asciiAlnumAt(text, i+1)):
		default:
			put(foldRune(r), i)
		}
		i += w
	}
	// The look-alikes are read on the plain form, where no mark cuts a word.
	f := unlike(string(out))
	if f.at != nil {
		for i, from := range f.at {
			f.at[i] = at[from]
		}
		at = f.at
	}
	return plainDoc{s: f.s, low: lowerSame(f.s), at: at}
}
