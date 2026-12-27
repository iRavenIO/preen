package agentlog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// What more than one of the agents after Claude Code write alike.

// state is the session as the lines so far said it. Without one, the name of
// the file stands for the session.
func (c Cursor) state(agent, prefix, stem string) who {
	w := who{agent: agent, prefix: prefix, session: c.Session, version: c.Version,
		project: c.Project, projectMasked: c.ProjectMasked}
	if w.session == "" {
		w.session = stem
	}
	return w
}

func (c *Cursor) setProject(cwd string) {
	if cwd, _, _ = uncut(cwd); cwd != "" {
		c.Project, c.ProjectMasked = masked(cwd, true, MaxTarget)
	}
}

// when is the time of a line, zero when it has none.
func when(s string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return at
}

// field is a string of an object, without the length the line reader adds.
func field(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, _, _ := whole(m, k); s != "" {
			return s
		}
	}
	return ""
}

// object decodes a string that holds JSON. One that the line reader cut is
// closed first, so that what stands before the cut is still known.
func object(s string) (m map[string]any, length int64, cut bool) {
	s, length, cut = uncut(s)
	if cut {
		s = closeCut(s)
	}
	if json.Unmarshal([]byte(s), &m) != nil {
		return nil, length, cut
	}
	return m, length, cut
}

// closeCut ends the string, lists and objects that a cut left open.
func closeCut(s string) string {
	s = strings.TrimSuffix(s, "…")
	var open []byte
	in := false
	escape := -1 // where the last escape of a string starts
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case in && b == '\\':
			escape = i
			i++
		case b == '"':
			in = !in
		case in:
		case b == '{':
			open = append(open, '}')
		case b == '[':
			open = append(open, ']')
		case (b == '}' || b == ']') && len(open) > 0:
			open = open[:len(open)-1]
		}
	}
	if in {
		if escape >= 0 && (escape+1 >= len(s) || s[escape+1] == 'u' && escape+6 > len(s)) {
			s = s[:escape]
		}
		s += `…"`
	}
	for i := len(open) - 1; i >= 0; i-- {
		s += string(open[i])
	}
	return s
}

// programStarts says whether words start as a program writes them, not a person.
func programStarts(s string, starts []string) bool {
	for _, p := range starts {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// command is the line of a command given as a string or as a list. A list that
// only hands a script to a shell is the script.
func command(v any) (line string, length int64, cut bool) {
	switch c := v.(type) {
	case string:
		return uncut(c)
	case []any:
		var words []string
		for _, x := range c[:min(len(c), MaxBlocks)] {
			s, _ := x.(string)
			s, n, short := uncut(s)
			words = append(words, s)
			length, cut = length+n+1, cut || short
		}
		cut = cut || len(c) > MaxBlocks
		if len(words) == 3 && (words[1] == "-c" || words[1] == "-lc") && strings.HasSuffix(words[0], "sh") {
			return words[2], length - int64(len(words[0])+len(words[1])) - 3, cut
		}
		return strings.Join(words, " "), max(length-1, 0), cut
	}
	return "", 0, false
}

// shellCall sets the action of a command, and gives its entry.
func (w who) shellCall(a *Action, keep Keep, line string, length int64, cut bool, detail string) []Entry {
	a.aim(KindCommand, withoutHereDocs(line), false, detail)
	a.unjudged.texts = []string{line}
	if keep != Everything {
		return nil
	}
	return w.commandEntry(a.ID, a.Start, line, length, cut)
}

// patchCall sets the action of a patch in the apply_patch form: the files are
// the target, and each has its own change entry.
func (w who) patchCall(a *Action, keep Keep, patch string, length int64, cut bool) []Entry {
	type file struct {
		path, to       string
		removed, added strings.Builder
	}
	var all []*file
	var f *file
	dropped := false
	for _, l := range strings.Split(patch, "\n") {
		path, found := "", false
		for _, mark := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: "} {
			if path, found = strings.CutPrefix(l, mark); found {
				break
			}
		}
		switch {
		case found && len(all) >= MaxBlocks:
			f, dropped = nil, true
		case found:
			if added := strings.TrimSpace(path); strings.HasPrefix(l, "*** Add File: ") && added != "" {
				shown, did := masked(added, true, MaxTarget)
				a.Created, a.Masked = append(a.Created, shown), a.Masked || did
			}
			f = &file{path: strings.TrimSpace(path)}
			all = append(all, f)
		case f == nil:
		case strings.HasPrefix(l, "*** Move to: "):
			f.to = strings.TrimSpace(l[len("*** Move to: "):])
		case strings.HasPrefix(l, "+"):
			f.added.WriteString(l[1:] + "\n")
		case strings.HasPrefix(l, "-"):
			f.removed.WriteString(l[1:] + "\n")
		}
	}
	var targets []string
	for _, f := range all {
		for _, p := range []string{f.path, f.to} {
			if p != "" {
				a.unjudged.texts = append(a.unjudged.texts, p)
				p, did := masked(p, true, MaxTarget)
				targets, a.Masked = append(targets, p), a.Masked || did
			}
		}
	}
	a.Kind, a.Target = KindFileChange, clip(strings.Join(targets, ", "), MaxTarget)
	if keep != Everything {
		return nil
	}
	var out []Entry
	for i, f := range all {
		m := map[string]any{"r": f.removed.String(), "a": f.added.String()}
		e := w.change(a.ID, ":change:"+strconv.Itoa(i), a.Start, f.path, m, "r", "a")
		// The last file of a cut patch ends early; what is missing is its own.
		if cut && i == len(all)-1 {
			tail := map[string]any{"r": f.removed.String() + "…" + cutMark + "0", "a": f.added.String() + "…" + cutMark + "0"}
			e = w.change(a.ID, ":change:"+strconv.Itoa(i), a.Start, f.path, tail, "r", "a")
			e.Length = int64(f.removed.Len()+f.added.Len()) + max(length-int64(len(patch)), 0)
		}
		e.Cut = e.Cut || dropped
		out = append(out, e)
	}
	return out
}

// hashID stands for an id that the file does not give.
func hashID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "h" + hex.EncodeToString(sum[:12])
}
