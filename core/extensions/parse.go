package extensions

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// entry is one line of the tool.
type entry struct {
	tag               byte
	id, version, path string
}

// footer is what the tool writes after its lines: the count, or that there is
// no line.
var footer = regexp.MustCompile(`^ *\((?:[0-9]+ plug-ins?|no matches)\)$`)

var uuidShape = regexp.MustCompile(`^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$`)

// parse reads the lines of pluginkit -m -v: a tag, "identifier(version)", a
// UUID, a date and a path, with tabs between. The path is last and may hold
// spaces and tabs. A line that is not so is skipped and counted.
//
// The path may also hold a line break, so the name of a folder can add a whole
// line for another identifier. present leaves such a line out when its path does
// not exist or leads to another extension. It does not catch a line that names
// the right place of an extension with a false version or a false tag.
func parse(out []byte) ([]entry, int) {
	var entries []entry
	skipped := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "" || footer.MatchString(line) {
			continue
		}
		if e, ok := parseLine(line); ok {
			entries = append(entries, e)
		} else {
			skipped++
		}
	}
	return entries, skipped
}

func parseLine(line string) (entry, bool) {
	if !strings.ContainsRune("+-!=? ", rune(line[0])) {
		return entry{}, false
	}
	f := strings.SplitN(line[1:], "\t", 4)
	if len(f) != 4 || !uuidShape.MatchString(f[1]) || !strings.HasPrefix(f[3], "/") {
		return entry{}, false
	}
	head := strings.TrimLeft(f[0], " ")
	open := strings.LastIndexByte(head, '(')
	if open <= 0 || !strings.HasSuffix(head, ")") {
		return entry{}, false
	}
	version := head[open+1 : len(head)-1]
	// "(null)" is what the tool writes for no version.
	if strings.HasSuffix(head, "((null))") {
		open, version = len(head)-len("((null))"), "(null)"
	}
	if open <= 0 {
		return entry{}, false
	}
	return entry{tag: line[0], id: head[:open], version: version, path: f[3]}, true
}

// compareVersions compares the parts between dots, as numbers where both are
// numbers.
func compareVersions(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		m, errM := strconv.Atoi(x[i])
		n, errN := strconv.Atoi(y[i])
		c := strings.Compare(x[i], y[i])
		if errM == nil && errN == nil {
			c = cmp.Compare(m, n)
		}
		if c != 0 {
			return c
		}
	}
	return len(x) - len(y)
}
