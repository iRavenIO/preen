package agentcheck

// A memory file loads other files with @path. They are found here as Claude
// Code finds them: after a blank or at the start of a line, and not in code.

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxImportDeep  = 5
	maxImports     = 50  // files added to one check by imports
	maxImportNames = 500 // names looked up for one file
	maxImportPath  = 1024
)

var (
	importName = regexp.MustCompile(`(?:^|\s)@((?:[^\s\\]|\\ )+)`)
	listItem   = regexp.MustCompile(`^\s*(?:[-*+]|\d{1,9}[.)])(?:\s|$)`)
)

// withoutCode returns the paragraphs of a Markdown text, with code blocks left
// out and code spans blanked.
func withoutCode(text string) []string {
	var out []string
	var para []string
	flush := func() {
		if len(para) > 0 {
			out = append(out, blankSpans(strings.Join(para, "\n")))
			para = para[:0]
		}
	}
	fence := ""
	blank, inList, indented := true, false, false
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimLeft(line, " \t")
		if fence != "" {
			if strings.HasPrefix(trim, fence) && strings.Trim(trim, fence[:1]+" \t\r") == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			flush()
			n := len(trim) - len(strings.TrimLeft(trim, trim[:1]))
			fence = trim[:n]
			blank = false
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			blank = true
			continue
		}
		deep := strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")
		if deep && !inList && (blank || indented) {
			flush()
			indented, blank = true, false
			continue
		}
		indented, blank = false, false
		if listItem.MatchString(line) {
			inList = true
		} else if trim == line {
			inList = false
		}
		para = append(para, line)
	}
	flush()
	return out
}

// blankSpans writes a blank for every code span: a run of back quotes up to the
// next run of the same length.
func blankSpans(s string) string {
	if !strings.Contains(s, "`") {
		return s
	}
	type run struct{ at, n int }
	var runs []run
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			j := i
			for j < len(s) && s[j] == '`' {
				j++
			}
			runs = append(runs, run{i, j - i})
			i = j - 1
		}
	}
	later := map[int][]int{} // length -> runs of that length, in order
	for i, r := range runs {
		later[r.n] = append(later[r.n], i)
	}
	var out []byte
	pos := 0
	for i := 0; i < len(runs); i++ {
		q := later[runs[i].n]
		for len(q) > 0 && q[0] <= i {
			q = q[1:]
		}
		later[runs[i].n] = q
		if len(q) == 0 {
			continue
		}
		end := runs[q[0]]
		out = append(append(out, s[pos:runs[i].at]...), ' ')
		pos = end.at + end.n
		i = q[0]
	}
	return string(append(out, s[pos:]...))
}

// importNames lists the paths a text names with @, each once. more is set when
// there were too many to look up.
func importNames(text string) (names []string, more bool) {
	if !strings.Contains(text, "@") {
		return nil, false
	}
	seen := map[string]bool{}
	for _, p := range withoutCode(text) {
		for _, m := range importName.FindAllStringSubmatch(p, -1) {
			n := strings.ReplaceAll(m[1], `\ `, " ")
			n, _, _ = strings.Cut(n, "#")
			if n == "" || n == "/" || len(n) > maxImportPath || strings.ContainsRune(n, 0) || seen[n] {
				continue
			}
			// "@" before another sign is no path.
			if c := n[0]; !(c == '.' || c == '/' || c == '_' || c == '-' || c >= 0x80 || isAlnum(c) ||
				strings.HasPrefix(n, "~/")) {
				continue
			}
			if len(names) == maxImportNames {
				return names, true
			}
			seen[n] = true
			names = append(names, n)
		}
	}
	return names, false
}

// followsImports says whether the agent loads what this file names with @.
func followsImports(c cand) bool {
	if c.place.Agent == "Codex" {
		return false
	}
	switch path.Base(c.rel) {
	case "CLAUDE.md", "CLAUDE.local.md", "GEMINI.md":
		return true
	}
	return c.place.Agent == "Claude Code" && c.place.Kind == "memory" ||
		strings.Contains("/"+c.rel, "/.claude/rules/") ||
		strings.Contains(filepath.ToSlash(c.abs), "/.claude/rules/")
}

// importCand is the file that name, written in the file from, stands for. ok is
// false when there is nothing to list.
func importCand(home, realHome string, own []string, from cand, name string) (c cand, ok bool) {
	// Not cleaned before it is followed: ".." after a link is not the folder
	// that the text shows.
	var raw string
	switch {
	case strings.HasPrefix(name, "~/"):
		raw = realHome + "/" + name[2:]
	case filepath.IsAbs(name):
		raw = name
		// The home folder by the name the person knows it by.
		if rest, found := strings.CutPrefix(name, home+"/"); found {
			raw = realHome + "/" + rest
		}
	default:
		raw = filepath.Dir(from.abs) + "/" + name
	}
	t, st, why := resolveTarget(raw, own, false)
	// A folder is not loaded, and "@docs" is ordinary prose.
	if why == "missing" || why == "folder" {
		return c, false
	}
	abs := filepath.Clean(raw)
	// With ".." the clean path may name another file, so it is not used.
	if strings.Contains("/"+name+"/", "/../") {
		if why == "" {
			abs = filepath.Join(realHome, t.rel)
		} else {
			abs = raw
		}
	}
	display := abs
	if rel, err := filepath.Rel(realHome, abs); err == nil && filepath.IsLocal(rel) {
		display = filepath.Join(home, rel)
	}
	c = cand{place: Place{Agent: from.place.Agent, Kind: "memory", Root: from.place.Root},
		rel: filepath.Base(abs), abs: abs, display: display, by: from.display}
	if why != "" {
		c.skip = why
		return c, true
	}
	c.target = &t
	c.dev, c.ino = t.dev, t.ino
	c.size, c.mtime = st.Size, time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	if real := filepath.Join(realHome, t.rel); real != abs {
		c.real = filepath.Join(home, t.rel)
	}
	return c, true
}
