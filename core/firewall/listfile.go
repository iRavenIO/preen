package firewall

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
)

// MaxListFile is the largest file ParseListFile reads.
const MaxListFile = 32 << 20

// The errors of ParseListFile, in the words the window shows.
var (
	ErrListFileTooLarge = errors.New("This file is larger than 32 MiB.")
	ErrListFileTooMany  = errors.New("This file holds more than 100,000 names.")
)

// MaxSkippedExamples is the most example names a ListRead holds.
const MaxSkippedExamples = 5

// maxExampleRunes cuts one example name.
const maxExampleRunes = 60

// ListRead is what ParseListFileDetail reads from a list file.
type ListRead struct {
	// Names are the distinct names in canonical form, sorted.
	Names []string
	// Skipped counts the lines that gave no name.
	Skipped int
	// Unreadable counts the names with a letter outside ASCII that have no
	// valid ASCII form.
	Unreadable int
	// Examples holds up to MaxSkippedExamples of them, cleaned with CleanText.
	Examples []string
}

// ParseListFile reads a list file; see ParseListFileDetail. It gives the names
// and the count of skipped lines.
func ParseListFile(r io.Reader) (names []string, skipped int, err error) {
	got, err := ParseListFileDetail(r)
	if err != nil {
		return nil, 0, err
	}
	return got.Names, got.Skipped, nil
}

// ParseListFileDetail reads a list file in one of three forms: a hosts file
// ("0.0.0.0 name", "127.0.0.1 name", several names on a line; a line that
// starts with any other address is skipped), bare names one per line, and the
// simple Adblock form "||name^". A line that is not empty, not a comment ("#"
// or "!" first) and gives no name is skipped and counted; an empty line and a
// comment are not counted. The names localhost and broadcasthost, names that
// start with "ip6-", and a bare IP address are skipped. It reads at most
// MaxListFile bytes and gives each name once in canonical form, sorted. More
// than MaxUserListNames distinct names is ErrListFileTooMany.
func ParseListFileDetail(r io.Reader) (ListRead, error) {
	var out ListRead
	b, err := io.ReadAll(io.LimitReader(r, MaxListFile+1))
	if err != nil {
		return ListRead{}, fmt.Errorf("firewall: the file could not be read: %w", err)
	}
	if len(b) > MaxListFile {
		return ListRead{}, ErrListFileTooLarge
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	seen := map[string]struct{}{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), MaxListFile)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		got := lineNames(line, &out)
		if len(got) == 0 {
			out.Skipped++
			continue
		}
		for _, n := range got {
			if _, ok := seen[n]; ok {
				continue
			}
			if len(seen) == MaxUserListNames {
				return ListRead{}, ErrListFileTooMany
			}
			seen[n] = struct{}{}
		}
	}
	if err := sc.Err(); err != nil {
		return ListRead{}, fmt.Errorf("firewall: the file could not be read: %w", err)
	}
	out.Names = make([]string, 0, len(seen))
	for n := range seen {
		out.Names = append(out.Names, n)
	}
	sort.Strings(out.Names)
	return out, nil
}

// noteUnreadable counts a name with a letter outside ASCII and keeps it as an
// example, cleaned, while there is room.
func (l *ListRead) noteUnreadable(w string) {
	l.Unreadable++
	if len(l.Examples) >= MaxSkippedExamples {
		return
	}
	e := datafile.CleanText(w)
	if r := []rune(e); len(r) > maxExampleRunes {
		e = string(r[:maxExampleRunes])
	}
	if e == "" || slices.Contains(l.Examples, e) {
		return
	}
	l.Examples = append(l.Examples, e)
}

// nonASCII says whether w has a byte outside ASCII.
func nonASCII(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] >= 0x80 {
			return true
		}
	}
	return false
}

// hostsAddr says whether a is one of the two addresses a hosts line may start
// with.
func hostsAddr(a string) bool { return a == "0.0.0.0" || a == "127.0.0.1" }

// lineNames gives the names of one trimmed line that is not empty.
func lineNames(line string, out *ListRead) []string {
	if strings.HasPrefix(line, "||") {
		rest, ok := strings.CutSuffix(line[2:], "^")
		if !ok {
			return nil
		}
		if n, ok := listName(rest); ok {
			return []string{n}
		}
		if nonASCII(rest) {
			out.noteUnreadable(rest)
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
	if hostsAddr(f[0]) {
		var got []string
		for _, w := range f[1:] {
			if n, ok := listName(w); ok {
				got = append(got, n)
			} else if nonASCII(w) {
				out.noteUnreadable(w)
			}
		}
		return got
	}
	if _, err := netip.ParseAddr(f[0]); err == nil || len(f) != 1 {
		return nil
	}
	if n, ok := listName(f[0]); ok {
		return []string{n}
	}
	if nonASCII(f[0]) {
		out.noteUnreadable(f[0])
	}
	return nil
}

// listName gives a word of a list file as a name in canonical form, or false
// for a name a list never holds.
func listName(w string) (string, bool) {
	// Converted first, so that the names a list never holds are refused in
	// every spelling.
	w, ok := asciiName(w)
	if !ok {
		return "", false
	}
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
	return datafile.CleanText(s)
}
