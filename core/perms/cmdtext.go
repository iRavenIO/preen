package perms

import (
	"regexp"
	"strconv"
	"strings"
)

// The parsers of the text of the system's list commands. The text is not an
// API, so each parser is strict: a text it does not expect makes the list
// unknown, never empty. They keep the bundle id and the category and nothing
// else; names, team ids and versions are dropped as they are read. No error
// carries a line of the text.

// maxLines bounds how many lines of a command are read.
const maxLines = 20000

// validBundleID says whether s is shaped like a bundle id: letters, digits,
// dots, hyphens and underscores, at least two parts, no empty part, at most
// 255 bytes.
func validBundleID(s string) bool {
	if s == "" || len(s) > 255 || !strings.Contains(s, ".") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	for _, p := range strings.Split(s, ".") {
		if p == "" {
			return false
		}
	}
	return true
}

func splitLines(text string) ([]string, bool) {
	text = strings.ReplaceAll(text, "\r", "")
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxLines {
		return nil, false
	}
	return lines, true
}

// SysExt is one system extension: the bundle id and the category it is listed
// under, without the prefix of Apple's category names.
type SysExt struct {
	BundleID string
	Category string
}

var (
	extCountLine = regexp.MustCompile(`^(\d{1,5}) extension\(s\)$`)
	extBundle    = regexp.MustCompile(`^([A-Za-z0-9._-]+) \([^()\t]*\)$`)
	extCategory  = regexp.MustCompile(`^--- ([A-Za-z0-9._-]{1,200})(?: \([^\t]*\))?$`)
)

const extCategoryPrefix = "com.apple.system_extension."

// parseSystemExtensions reads the answer of "systemextensionsctl list": a line
// with the count, then for each category a line "--- <category>", one header
// line and the rows, six fields separated by tabs. The count must equal the
// number of rows.
func parseSystemExtensions(text string) (list []SysExt, ok bool) {
	lines, ok := splitLines(text)
	if !ok || len(lines) == 0 {
		return nil, false
	}
	m := extCountLine.FindStringSubmatch(lines[0])
	if m == nil {
		return nil, false
	}
	want, _ := strconv.Atoi(m[1])
	category := ""
	needHeader := false
	for _, ln := range lines[1:] {
		switch {
		case strings.TrimSpace(ln) == "":
			continue
		case strings.HasPrefix(ln, "--- "):
			c := extCategory.FindStringSubmatch(ln)
			if c == nil {
				return nil, false
			}
			category = strings.TrimPrefix(c[1], extCategoryPrefix)
			needHeader = true
			continue
		}
		if category == "" {
			return nil, false
		}
		f := strings.Split(ln, "\t")
		if needHeader {
			if len(f) != 6 || f[0] != "enabled" || f[1] != "active" || f[2] != "teamID" ||
				!strings.HasPrefix(f[3], "bundleID") || f[4] != "name" || !strings.HasPrefix(f[5], "[state") {
				return nil, false
			}
			needHeader = false
			continue
		}
		if len(f) != 6 {
			return nil, false
		}
		b := extBundle.FindStringSubmatch(f[3])
		if b == nil || !validBundleID(b[1]) {
			return nil, false
		}
		list = append(list, SysExt{BundleID: b[1], Category: category})
	}
	if len(list) != want {
		return nil, false
	}
	return list, true
}

const ncHeader = "Available network connection services in the current set (*=enabled):"

var ncTail = regexp.MustCompile(`\[([A-Za-z0-9]{1,20})(?::([^\]\s]{0,255}))?\]\s*$`)

// parseVPN reads the answer of "scutil --nc list": the fixed first line, then
// one line per configuration that ends in "[TYPE:id]". Only a VPN entry with a
// bundle id is kept; other kinds are counted in skipped.
func parseVPN(text string) (ids []string, skipped int, ok bool) {
	lines, ok := splitLines(text)
	if !ok || len(lines) == 0 || strings.TrimSpace(lines[0]) != ncHeader {
		return nil, 0, false
	}
	seen := map[string]bool{}
	for _, ln := range lines[1:] {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		m := ncTail.FindStringSubmatch(ln)
		if m == nil {
			return nil, 0, false
		}
		if m[1] != "VPN" {
			skipped++
			continue
		}
		if !validBundleID(m[2]) {
			return nil, 0, false
		}
		if !seen[m[2]] {
			seen[m[2]] = true
			ids = append(ids, m[2])
		}
	}
	return ids, skipped, true
}

const noProfilesLine = "There are no configuration profiles installed"

// parseProfiles reads the answer of "profiles list" for the note: either the
// fixed sentence that none is installed, or lines that name profile
// identifiers, which are counted and never kept.
func parseProfiles(text string) (count int, ok bool) {
	lines, ok := splitLines(text)
	if !ok || len(lines) == 0 {
		return 0, false
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(t, noProfilesLine):
			if count > 0 {
				return 0, false
			}
			return 0, true
		case strings.Contains(t, "profileIdentifier: "):
			count++
		}
	}
	if count == 0 {
		return 0, false
	}
	return count, true
}
