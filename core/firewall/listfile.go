package firewall

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strings"
	"time"
	"unicode"
)

// MaxListFile is the largest file ParseListFile reads.
const MaxListFile = 32 << 20

// The errors of ParseListFile, in the words the window shows.
var (
	ErrListFileTooLarge = errors.New("This file is larger than 32 MiB.")
	ErrListFileTooMany  = errors.New("This file holds more than 100,000 names.")
)

// ParseListFile reads a list file in one of three forms: a hosts file
// ("0.0.0.0 name", "127.0.0.1 name", several names on a line), bare names one
// per line, and the simple Adblock form "||name^". A comment ("#" or "!"
// first) and every other line that gives no name is skipped and counted; an
// empty line is not counted. The names localhost and broadcasthost, names
// that start with "ip6-", and a bare IP address are skipped. It reads at most
// MaxListFile bytes and gives each name once in canonical form, sorted. More
// than MaxUserListNames distinct names is ErrListFileTooMany.
func ParseListFile(r io.Reader) (names []string, skipped int, err error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxListFile+1))
	if err != nil {
		return nil, 0, fmt.Errorf("firewall: the file could not be read: %w", err)
	}
	if len(b) > MaxListFile {
		return nil, 0, ErrListFileTooLarge
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	seen := map[string]struct{}{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), MaxListFile)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		got := lineNames(line)
		if len(got) == 0 {
			skipped++
			continue
		}
		for _, n := range got {
			if _, ok := seen[n]; ok {
				continue
			}
			if len(seen) == MaxUserListNames {
				return nil, 0, ErrListFileTooMany
			}
			seen[n] = struct{}{}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, 0, fmt.Errorf("firewall: the file could not be read: %w", err)
	}
	names = make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, skipped, nil
}

// lineNames gives the names of one trimmed line that is not empty.
func lineNames(line string) []string {
	if line[0] == '#' || line[0] == '!' {
		return nil
	}
	if strings.HasPrefix(line, "||") {
		rest, ok := strings.CutSuffix(line[2:], "^")
		if !ok {
			return nil
		}
		if n, ok := listName(rest); ok {
			return []string{n}
		}
		return nil
	}
	if i := strings.IndexByte(line, '#'); i >= 0 {
		line = line[:i]
	}
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil
	}
	if _, err := netip.ParseAddr(f[0]); err == nil {
		var out []string
		for _, w := range f[1:] {
			if n, ok := listName(w); ok {
				out = append(out, n)
			}
		}
		return out
	}
	if len(f) != 1 {
		return nil
	}
	if n, ok := listName(f[0]); ok {
		return []string{n}
	}
	return nil
}

// listName gives a word of a list file as a name in canonical form, or false
// for a name a list never holds.
func listName(w string) (string, bool) {
	l := strings.ToLower(w)
	if l == "localhost" || l == "broadcasthost" || strings.HasPrefix(l, "ip6-") ||
		l == "localhost.localdomain" || l == "local" {
		return "", false
	}
	if _, err := netip.ParseAddr(w); err == nil {
		return "", false
	}
	return canonicalHost(w)
}

// WriteHosts writes a list as a hosts file: a header of comment lines (name,
// source, licence, count, date), then "0.0.0.0 name" per line. Every name must
// be in canonical form; the texts lose any control character.
func WriteHosts(w io.Writer, info ListInfo, names []string, at time.Time) error {
	for _, n := range names {
		if c, ok := canonicalHost(n); !ok || c != n {
			return refuse("a name of the list is not a valid name in canonical form")
		}
	}
	bw := bufio.NewWriter(w)
	head := func(label, v string) {
		if v = oneLineText(v); v != "" {
			fmt.Fprintf(bw, "# %s: %s\n", label, v)
		}
	}
	head("Name", info.Name)
	head("Source", info.Source)
	head("Licence", info.Licence)
	fmt.Fprintf(bw, "# Names: %d\n", len(names))
	fmt.Fprintf(bw, "# Exported: %s\n\n", at.UTC().Format("2006-01-02"))
	for _, n := range names {
		bw.WriteString("0.0.0.0 ")
		bw.WriteString(n)
		bw.WriteByte('\n')
	}
	return bw.Flush()
}

// oneLineText drops the control characters of s.
func oneLineText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return -1
		}
		return r
	}, s)
}
