package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
)

// maxBlocklistSource is the largest hosts or domain file a build reads, and
// maxBlocklistSources the largest all files of one list are together.
const (
	maxBlocklistSource  = 32 << 20
	maxBlocklistSources = 128 << 20
	maxSharedHosts      = 1 << 20
)

// wellKnown are services that no list may block. pf blocks by address, so one
// of these names in a list cuts the whole service off.
var wellKnown = []string{
	"amazon.com", "apple.com", "bit.ly", "cloudflare.com", "github.com", "google.com",
	"icloud.com", "microsoft.com", "pastebin.com", "telegra.ph", "wikipedia.org",
	"www.apple.com", "www.github.com", "www.google.com", "www.microsoft.com",
}

// sharedHosts are the hosts that many people publish under. A list leaves them
// out, with every name below them.
type sharedHosts struct {
	names map[string]bool
	// labels holds "blogspot" for a line "blogspot.*": that label under any
	// top-level domain.
	labels map[string]bool
}

func parseSharedHosts(b []byte) (sharedHosts, error) {
	h := sharedHosts{names: map[string]bool{}, labels: map[string]bool{}}
	for i, line := range strings.Split(string(b), "\n") {
		if j := strings.IndexByte(line, '#'); j >= 0 {
			line = line[:j]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if label, ok := strings.CutSuffix(line, ".*"); ok && label != "" && !strings.ContainsAny(label, ".* \t") {
			h.labels[label] = true
			continue
		}
		if d, ok := datafile.CanonicalDomain(line); !ok || d != line {
			return h, fmt.Errorf("line %d is not a host name: %q", i+1, line)
		}
		h.names[line] = true
	}
	if len(h.names)+len(h.labels) == 0 {
		return h, errors.New("the file names no host")
	}
	return h, nil
}

// covers says whether name is a shared host or below one.
func (h sharedHosts) covers(name string) bool {
	labels := strings.Split(name, ".")
	for i, l := range labels {
		if h.names[strings.Join(labels[i:], ".")] {
			return true
		}
		// What follows the label is one top-level domain, or a pair such as co.uk.
		rest := labels[i+1:]
		if h.labels[l] && (len(rest) == 1 || len(rest) == 2 && (rest[0] == "co" || rest[0] == "com")) {
			return true
		}
	}
	return false
}

// readBlocklistSources reads source, which is one file or a folder with one
// file for each source of the list, and returns the names of all of them.
func readBlocklistSources(source string) (names []string, skipped int, err error) {
	files := []string{source}
	if st, err := os.Stat(source); err == nil && st.IsDir() {
		entries, err := os.ReadDir(source)
		if err != nil {
			return nil, 0, err
		}
		files = nil
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			files = append(files, filepath.Join(source, e.Name()))
		}
		if len(files) == 0 {
			return nil, 0, fmt.Errorf("%s holds no file", source)
		}
	}
	total := 0
	seen := map[string]bool{}
	names = []string{}
	for _, f := range files {
		raw, err := readSourceFile(f, maxBlocklistSource)
		if err != nil {
			return nil, 0, err
		}
		if total += len(raw); total > maxBlocklistSources {
			return nil, 0, fmt.Errorf("the files of %s are larger than %d bytes together", source, maxBlocklistSources)
		}
		more, n, err := parseBlocklistSource(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", f, err)
		}
		// One empty or wrong download must not pass as a part of the list.
		if len(more) == 0 {
			return nil, 0, fmt.Errorf("%s holds no domain", f)
		}
		skipped += n
		for _, d := range more {
			if !seen[d] {
				seen[d] = true
				names = append(names, d)
			}
		}
	}
	sort.Strings(names)
	return names, skipped, nil
}

// hostsAddrs are the addresses a hosts line may start with.
var hostsAddrs = map[string]bool{"0.0.0.0": true, "127.0.0.1": true}

// localNames are names a hosts file holds for the Mac itself; they are never
// in a list.
var localNames = map[string]bool{"localhost": true, "localhost.localdomain": true, "broadcasthost": true, "local": true}

// parseBlocklistSource reads a hosts file or a file of bare names. A line is
// "0.0.0.0 name" or "127.0.0.1 name" (more names may follow) or one bare name;
// "#" starts a comment and blank lines are skipped. Names are lower-cased and
// lose one trailing dot. Local names, names of one label, IP addresses, names
// that are not valid and lines of another form are skipped and counted. The
// names come back sorted, each once.
func parseBlocklistSource(b []byte) (names []string, skipped int, err error) {
	seen := map[string]bool{}
	names = []string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		var cand []string
		switch {
		case hostsAddrs[f[0]] && len(f) >= 2:
			cand = f[1:]
		case len(f) == 1:
			cand = f
		default:
			skipped++
			continue
		}
		for _, c := range cand {
			n := strings.TrimSuffix(strings.ToLower(c), ".")
			if localNames[n] {
				skipped++
				continue
			}
			if _, err := netip.ParseAddr(n); err == nil {
				skipped++
				continue
			}
			d, ok := datafile.CanonicalDomain(n)
			if !ok || d != n {
				skipped++
				continue
			}
			if !seen[d] {
				seen[d] = true
				names = append(names, d)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, 0, err
	}
	sort.Strings(names)
	return names, skipped, nil
}

// buildBlocklist signs a domain list read from local hosts or domain files,
// without the names of shared hosts. Nothing is fetched: a URL is refused.
func (t *tool) buildBlocklist(kind string, version int64, minPreen, source, shared, name, sourceName, licence, out string) error {
	if version <= 0 || minPreen == "" || source == "" || shared == "" || out == "" || name == "" || sourceName == "" || licence == "" {
		return errors.New("--version, --min-preen, --source, --shared-hosts, --name, --source-name, --licence and --out are required")
	}
	if strings.Contains(source, "://") || strings.HasPrefix(strings.ToLower(source), "http:") ||
		strings.HasPrefix(strings.ToLower(source), "https:") {
		return errors.New("--source must be a local file, not a URL")
	}
	key, err := readSeed(t.stdin)
	if err != nil {
		return err
	}
	if !bytes.Equal(key.Public().(ed25519.PublicKey), t.pub) {
		return errors.New("the seed does not belong to Preen's built-in public key")
	}
	raw, err := readSourceFile(shared, maxSharedHosts)
	if err != nil {
		return err
	}
	hosts, err := parseSharedHosts(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", shared, err)
	}
	all, skipped, err := readBlocklistSources(source)
	if err != nil {
		return err
	}
	names := []string{}
	for _, n := range all {
		if !hosts.covers(n) {
			names = append(names, n)
		}
	}
	dropped := len(all) - len(names)
	for _, w := range wellKnown {
		if _, found := slices.BinarySearch(names, w); found {
			return fmt.Errorf("%s: the list holds %s, a well-known service: take it out of the source or add it to the shared hosts", source, w)
		}
	}
	body, err := json.Marshal(datafile.Blocklist{Name: name, Source: sourceName, Licence: licence, Domains: names})
	if err != nil {
		return err
	}
	// The same check a reader makes: texts, count, form, order and size.
	if _, err := datafile.DecodeBlocklist(body); err != nil {
		return err
	}
	h := datafile.Header{Kind: kind, Version: version, Created: t.now().UTC().Truncate(time.Second), MinPreen: minPreen}
	file, err := datafile.EncodeRaw(h, body, key)
	if err != nil {
		return err
	}
	if _, body2, err := datafile.DecodeRaw(file, kind, t.pub, "dev"); err != nil || !bytes.Equal(body, body2) {
		return fmt.Errorf("the new file does not verify: %v", err)
	}
	if err := writeFile(out, file); err != nil {
		return err
	}
	fmt.Fprintf(t.stdout, "Wrote %s: %s version %d, %d names kept, %d skipped, %d left out as on a shared host.\n", out, kind, version, len(names), skipped, dropped)
	return nil
}
