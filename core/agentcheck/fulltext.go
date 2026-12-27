package agentcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strconv"
	"time"
)

// TextLimit is the largest file whose whole text is given. Written as JSON it
// stays below the longest line the app takes, even when every byte is one that
// is shown as a code.
const TextLimit = 256 << 10

// The reasons why the whole text of a file is not given.
var (
	ErrTextKind       = errors.New("agentcheck: the text of this kind of file is not given")
	ErrTextLinked     = errors.New("agentcheck: the text of a linked or imported file is not given")
	ErrTextChanged    = errors.New("agentcheck: the file is not the one that was checked")
	ErrTextTooLarge   = errors.New("agentcheck: the file is too large to give as text")
	ErrTextUnreadable = errors.New("agentcheck: the file cannot be read")
	ErrTextCut        = errors.New("agentcheck: the file could not be read as a whole in time")
)

// textTime is the time for one text, the same as for one file of a check.
var textTime = 5 * time.Second

// TextKind says whether the whole text of a file of this kind may be given.
// Settings and tool servers are mostly secrets and paths, so they are not.
func TextKind(kind string) bool {
	switch kind {
	case "memory", "instructions", "prompt", "task":
		return true
	}
	return false
}

// Text reads a file of a check again and gives its whole text, safe to hand on:
// every secret is masked, hidden and control characters are written as codes,
// and each line stays in its place, so that a line number means the same here
// as in a finding. The text is only given when it is still the one that was
// checked. No link is followed, but for those of the home folder itself, which
// the check resolved too.
func Text(ctx context.Context, f File, home string) (string, error) {
	switch {
	case !TextKind(f.Kind):
		return "", ErrTextKind
	case f.RealPath != "" || f.ImportedBy != "":
		return "", ErrTextLinked
	case f.TooLarge || f.Size > TextLimit:
		return "", ErrTextTooLarge
	case f.Unreadable:
		return "", ErrTextUnreadable
	case f.Incomplete:
		return "", ErrTextCut
	}
	end := time.Now().Add(textTime)
	stop := func() bool { return ctx.Err() != nil || time.Now().After(end) }
	abs := f.Path
	if rel, err := filepath.Rel(filepath.Clean(home), f.Path); err == nil && filepath.IsLocal(rel) {
		rh, err := filepath.EvalSymlinks(home)
		if err != nil {
			return "", ErrTextUnreadable
		}
		abs = filepath.Join(rh, rel)
	}
	data, tooLarge, kind := readFile(abs, TextLimit)
	switch {
	case kind == "missing" || kind == "link":
		return "", ErrTextChanged
	case kind != "":
		return "", ErrTextUnreadable
	case tooLarge:
		return "", ErrTextTooLarge
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != f.SHA256 {
		return "", ErrTextChanged
	}
	d, _, info := newDoc(filepath.Base(f.Path), string(data), docOpts{stop: stop})
	if info.incomplete || stop() {
		return "", ErrTextCut
	}
	out, ok := d.masked(stop)
	if !ok {
		return "", ErrTextCut
	}
	return out, nil
}

// masked writes the document line by line with its secrets masked. A secret
// over several lines keeps its line breaks, and only its first line shows the
// start of it: a few characters of every line of a key would add up to much of
// the key.
func (d *doc) masked(stop func() bool) (string, bool) {
	var out []byte
	first := 0 // the first span that does not end before the line
	for li := range d.ls {
		if li%256 == 0 && stop() {
			return "", false
		}
		s, e := d.lineBounds(li)
		for first < len(d.spans) && d.spans[first].e <= s {
			first++
		}
		var line []byte
		pos := s
		for i := first; i < len(d.spans) && d.spans[i].s < e; i++ {
			sp := d.spans[i]
			a, b := max(sp.s, s), min(sp.e, e)
			if a >= b {
				continue
			}
			line = appendEscaped(line, d.text[pos:a])
			part := d.text[a:b]
			if sp.s >= s {
				line = appendEscaped(line, maskMark(part, runeCount(part)))
			} else {
				line = append(line, "…("+strconv.Itoa(runeCount(part))+" chars)"...)
			}
			pos = b
		}
		line = appendEscaped(line, d.text[pos:e])
		if li > 0 {
			out = append(out, '\n')
		}
		// The second pass that every excerpt gets too.
		out = append(out, redact(string(line))...)
	}
	return string(out), true
}
