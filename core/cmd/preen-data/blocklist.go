package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/datafile"
)

// maxBlocklistSource is the largest hosts or domain file a build reads.
const maxBlocklistSource = 32 << 20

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

// buildBlocklist signs a domain list read from a local hosts or domain file.
// The file is never fetched: a URL is refused.
func (t *tool) buildBlocklist(kind string, version int64, minPreen, source, name, sourceName, licence, out string) error {
	if version <= 0 || minPreen == "" || source == "" || out == "" || name == "" || sourceName == "" || licence == "" {
		return errors.New("--version, --min-preen, --source, --name, --source-name, --licence and --out are required")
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
	raw, err := readSourceFile(source, maxBlocklistSource)
	if err != nil {
		return err
	}
	names, skipped, err := parseBlocklistSource(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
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
	fmt.Fprintf(t.stdout, "Wrote %s: %s version %d, %d names kept, %d skipped.\n", out, kind, version, len(names), skipped)
	return nil
}
