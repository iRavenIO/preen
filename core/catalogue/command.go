package catalogue

import (
	"fmt"
	"regexp"
	"strings"
)

// valuePlaceholder is the one argument the engine fills in from the item.
const valuePlaceholder = "{value}"

// buildCommand checks the fields that belong to remove: command entries, the
// list field and the other optional fields, and copies them into e. The
// fields of a command entry are refused on any other entry, so a typo cannot
// quietly turn a delete into something else.
func buildCommand(file string, r rawEntry, e *Entry, bc buildCtx) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: %s", ErrCommand, file, e.ID, fmt.Sprintf(format, args...))
	}
	field := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: %s", ErrField, file, e.ID, fmt.Sprintf(format, args...))
	}

	if r.KeepNewest && (r.List != nil || len(r.Paths) == 0) {
		return field("keep_newest only makes sense with paths")
	}
	if r.Marker != "" {
		if len(r.Paths) == 0 {
			return field("marker only makes sense with paths")
		}
		if !validMarker(r.Marker) {
			return field("marker %q must be a plain file name, with at most one *", r.Marker)
		}
	}

	if e.Remove != RemoveCommand {
		switch {
		case r.List != nil:
			return bad("only remove: command entries may use list")
		case r.Tool != "" || len(r.Args) > 0 || r.ValueFrom != "" || r.ValuePattern != "" || r.NeedsRunning:
			return bad("tool, args, value_from, value_pattern and needs_running need remove: command")
		}
		return nil
	}

	tool, ok := bc.tools[r.Tool]
	if r.Tool == "" || !ok {
		return bad("tool %q is not in tools.yaml", r.Tool)
	}
	if len(r.Args) == 0 {
		return bad("args is empty")
	}
	places := 0
	for _, a := range r.Args {
		switch {
		case a == "" || strings.ContainsRune(a, 0):
			return bad("args holds an empty or NUL argument")
		case a == valuePlaceholder:
			places++
		case strings.ContainsAny(a, "{}"):
			return bad("argument %q: {value} must be a whole argument", a)
		}
	}
	if places > 1 {
		return bad("args has %d {value} placeholders, at most one is allowed", places)
	}
	e.Tool = r.Tool
	e.Args = append([]string(nil), r.Args...)
	if r.NeedsRunning && len(r.Owners) == 0 {
		return fmt.Errorf("%w: %s: entry %q: needs_running needs explicit owners: the owner is what must run", ErrOwners, file, e.ID)
	}
	e.NeedsRunning = r.NeedsRunning

	var list ToolList
	if r.List != nil {
		l := r.List
		if l.Tool != r.Tool {
			return bad("list tool %q must be the entry's tool %q", l.Tool, r.Tool)
		}
		found := false
		for _, tl := range tool.Lists {
			if tl.Name == l.Name {
				list, found = tl, true
			}
		}
		if !found {
			return bad("tool %q has no list %q", tool.ID, l.Name)
		}
		if len(r.Paths) > 0 {
			return bad("a list entry has no paths")
		}
		for k := range l.Filter {
			if !list.hasField(k) {
				return bad("list filter field %q is not a field of list %q", k, l.Name)
			}
		}
		e.List = &ListRef{Tool: l.Tool, Name: l.Name}
		if len(l.Filter) > 0 {
			e.List.Filter = map[string]string{}
			for k, v := range l.Filter {
				e.List.Filter[k] = v
			}
		}
	}

	if places == 0 {
		if r.ValueFrom != "" || r.ValuePattern != "" {
			return bad("value_from and value_pattern need a {value} argument")
		}
		return nil
	}
	if e.List == nil {
		return bad("a {value} argument needs a list to take the value from")
	}
	if !list.hasField(r.ValueFrom) {
		return bad("value_from %q is not a field of list %q", r.ValueFrom, list.Name)
	}
	re, err := compileValuePattern(r.ValuePattern)
	if err != nil {
		return bad("value_pattern: %v", err)
	}
	e.ValueFrom, e.ValuePattern, e.valueRE = r.ValueFrom, r.ValuePattern, re
	return nil
}

// compileValuePattern compiles an anchored expression. Beyond compiling, it
// refuses a pattern whose anchors do not cover all of it (an alternative
// outside a group), and one that accepts the empty value or a value that could
// pass for an option.
func compileValuePattern(p string) (*regexp.Regexp, error) {
	if !strings.HasPrefix(p, "^") || !strings.HasSuffix(p, "$") || strings.HasSuffix(p, `\$`) {
		return nil, fmt.Errorf("%q must start with ^ and end with $", p)
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, err
	}
	if topLevelAlternative(p) {
		return nil, fmt.Errorf("%q has a | outside a group, so ^ and $ do not cover all of it", p)
	}
	for _, v := range []string{"", "-x", "--x"} {
		if re.MatchString(v) {
			return nil, fmt.Errorf("%q accepts %q", p, v)
		}
	}
	return re, nil
}

// topLevelAlternative reports whether the expression p, which compiles, holds
// a | outside every group and character class.
func topLevelAlternative(p string) bool {
	depth, class := 0, -1 // class is where the open character class starts
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '\\':
			i++
		case class >= 0:
			// A ] right after [ or [^ is a member of the class.
			if c == ']' && i != class+1 && !(i == class+2 && p[class+1] == '^') {
				class = -1
			}
		case c == '[':
			class = i
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '|' && depth == 0:
			return true
		}
	}
	return false
}

// validMarker accepts a file name with no folder part. One * is allowed, as
// in *.vbox, which means "a name ending in .vbox".
func validMarker(m string) bool {
	if m == "." || m == ".." || strings.ContainsAny(m, "/\x00") || strings.Count(m, "*") > 1 {
		return false
	}
	for _, r := range m {
		if r < 0x20 || r > 0x7e || r == '?' || r == '[' || r == '{' || r == '\\' {
			return false
		}
	}
	return true
}
