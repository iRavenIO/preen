package main

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// A name, a path or a message that comes from the disk, from another program or
// from the engine can hold control characters and marks that turn a line
// around. Everything of that kind goes through visible before it is printed.

// visible replaces those characters with a question mark.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return '?'
		}
		return r
	}, s)
}

// visibleMessage is visible for a whole message of Preen, which may have more
// than one line: the line breaks stay.
func visibleMessage(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = visible(l)
	}
	return strings.Join(lines, "\n")
}

// printLine writes one line, made safe as a whole.
func printLine(w io.Writer, format string, args ...any) {
	fmt.Fprintln(w, visible(fmt.Sprintf(format, args...)))
}

// escapeJSON escapes what the encoder leaves as it is and a terminal would act
// on: DEL, the C1 controls and the bidi marks. They can only stand inside a
// string, so the value of the JSON stays the same.
func escapeJSON(s string) string {
	var out strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r < utf8.RuneSelf && r != 0x7f || unicode.IsPrint(r):
			out.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// answer reads the answer to the question that was just printed. Every question
// of the program is answered here, but the one that runs out of time
// (decideQuit), which judges a line by the time it arrived.
//
// What was typed before the question does not answer it: the input that waits in
// the terminal is dropped, and nothing is read ahead. It reports false, for no
// answer, when the command was stopped (Ctrl-C) or the input ended before a
// whole line.
func (a *app) answer() (string, bool) {
	ctx := a.context()
	if ctx.Err() != nil {
		return "", false
	}
	a.lineMu.Lock()
	if a.lineCh != nil {
		// A read that an earlier question left behind. A line it already has
		// came before this question.
		select {
		case <-a.lineCh:
			a.lineCh = nil
		default:
			if a.flushInput != nil {
				a.flushInput(a.stdin)
			}
		}
	}
	a.lineMu.Unlock()
	l, ok := a.readLine(ctx, nil)
	if !ok || l.eof || ctx.Err() != nil {
		return "", false
	}
	return l.text, true
}

// readOneLine reads up to the next line break and not one byte further, so that
// what follows stays where the next flush can drop it.
func readOneLine(r io.Reader) (string, error) {
	var line []byte
	var b [1]byte
	for {
		n, err := r.Read(b[:])
		if n > 0 {
			line = append(line, b[0])
			if b[0] == '\n' {
				return string(line), nil
			}
		}
		if err != nil {
			return string(line), err
		}
	}
}
