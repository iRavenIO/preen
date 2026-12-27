// Command preen-data builds and checks Preen's signed data files. The signing
// seed, and the server's key for publish, are read from standard input only.
package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/geo"
)

type tool struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	// pub is the key a build must match and verify uses.
	pub ed25519.PublicKey
	now func() time.Time
}

func main() {
	t := &tool{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, pub: datafile.TrustedKey(), now: time.Now}
	os.Exit(t.run(os.Args[1:]))
}

func (t *tool) run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(t.stderr, "usage: preen-data build|verify|publish ...")
		return 2
	}
	var err error
	switch args[0] {
	case "build":
		err = t.build(args[1:])
	case "verify":
		err = t.verify(args[1:])
	case "publish":
		err = t.publish(args[1:])
	default:
		fmt.Fprintf(t.stderr, "preen-data: unknown command %q\n", args[0])
		return 2
	}
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errFlags):
		return 2
	case err != nil:
		fmt.Fprintf(t.stderr, "preen-data: %v\n", err)
		return 1
	}
	return 0
}

// errFlags is a wrong flag. The flag set has said what is wrong already.
var errFlags = errors.New("wrong flags")

func parseFlags(fs *flag.FlagSet, args []string) error {
	err := fs.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	return errFlags
}

func readSeed(r io.Reader) (ed25519.PrivateKey, error) {
	b, err := io.ReadAll(io.LimitReader(r, 1024))
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the seed on stdin must be 32 bytes in base64")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func (t *tool) build(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(t.stderr)
	kind := fs.String("kind", "", "kind of data (malware, agent-rules, geoip, geomap, geocity, geoshapes, or blocklist-<id> of a built-in list)")
	version := fs.Int64("version", 0, "version number, above zero")
	minPreen := fs.String("min-preen", "", "oldest Preen that may read the file, X.Y.Z")
	rules := fs.String("rules", "", "Preen's rule file (malware: a JSON array; agent-rules: one JSON object)")
	bazaar := fs.String("bazaar", "", "MalwareBazaar CSV export")
	source := fs.String("source", "", "geoip.bin, geomap.bin or geocity.bin, the countries GeoJSON, or the hosts or domain file of a blocklist, or a folder of such files")
	shared := fs.String("shared-hosts", "", "the file of shared hosts whose names a blocklist leaves out")
	name := fs.String("name", "", "the name of a blocklist, as the window shows it")
	sourceName := fs.String("source-name", "", "where a blocklist comes from, as the window shows it")
	licence := fs.String("licence", "", "the licence of a blocklist's source")
	out := fs.String("out", "", "file to write")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected argument " + fs.Arg(0))
	}
	if datafile.IsBlocklistKind(*kind) {
		if *rules != "" || *bazaar != "" {
			return errors.New("--rules and --bazaar are for the malware kind")
		}
		return t.buildBlocklist(*kind, *version, *minPreen, *source, *shared, *name, *sourceName, *licence, *out)
	}
	if *name != "" || *sourceName != "" || *licence != "" || *shared != "" {
		return errors.New("--name, --source-name, --licence and --shared-hosts are for the blocklist kinds")
	}
	if *kind == datafile.AgentRulesKind {
		if *source != "" || *bazaar != "" {
			return errors.New("--source and --bazaar are not for the agent-rules kind")
		}
		return t.buildAgentRules(*version, *minPreen, *rules, *out)
	}
	if isGeoKind(*kind) {
		return t.buildGeo(*kind, *version, *minPreen, *source, *rules, *bazaar, *out)
	}
	if *kind != datafile.MalwareKind {
		return errors.New("--kind must be malware, agent-rules, geoip, geomap, geocity, geoshapes or blocklist-<id> of a built-in list")
	}
	if *source != "" {
		return errors.New("--source is for the geo kinds and the blocklists")
	}
	if *version <= 0 || *minPreen == "" || *rules == "" || *out == "" {
		return errors.New("--version, --min-preen, --rules and --out are required")
	}
	key, err := readSeed(t.stdin)
	if err != nil {
		return err
	}
	if !bytes.Equal(key.Public().(ed25519.PublicKey), t.pub) {
		return errors.New("the seed does not belong to Preen's built-in public key")
	}
	raw, err := os.ReadFile(*rules)
	if err != nil {
		return err
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("%s: %w", *rules, err)
	}
	var entries []datafile.MalwareEntry
	for i, r := range list {
		e, err := datafile.ValidateMalware(r)
		if err != nil {
			return fmt.Errorf("%s entry %d: %w", *rules, i+1, err)
		}
		entries = append(entries, e)
	}
	if *bazaar != "" {
		f, err := os.Open(*bazaar)
		if err != nil {
			return err
		}
		defer f.Close()
		more, skipped, err := parseBazaar(f)
		if err != nil {
			return fmt.Errorf("%s: %w", *bazaar, err)
		}
		fmt.Fprintf(t.stderr, "MalwareBazaar: %d entries, %d rows skipped\n", len(more), skipped)
		entries = append(entries, more...)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	raws := make([]json.RawMessage, len(entries))
	for i, e := range entries {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		raws[i] = b
	}
	// The same check a reader makes, including unique ids.
	if _, err := datafile.DecodeMalware(raws); err != nil {
		return err
	}
	h := datafile.Header{Kind: *kind, Version: *version, Created: t.now().UTC().Truncate(time.Second), MinPreen: *minPreen, Count: len(raws)}
	file, err := datafile.Encode(h, raws, key)
	if err != nil {
		return err
	}
	if _, _, err := datafile.Decode(file, *kind, t.pub, "dev"); err != nil {
		return fmt.Errorf("the new file does not verify: %w", err)
	}
	if err := writeFile(*out, file); err != nil {
		return err
	}
	fmt.Fprintf(t.stdout, "Wrote %s: %s version %d, %d entries.\n", *out, *kind, *version, len(raws))
	return nil
}

// buildAgentRules signs the rule file of the agent check as it is, after the
// checks a reader makes.
func (t *tool) buildAgentRules(version int64, minPreen, rules, out string) error {
	if version <= 0 || minPreen == "" || rules == "" || out == "" {
		return errors.New("--version, --min-preen, --rules and --out are required")
	}
	key, err := readSeed(t.stdin)
	if err != nil {
		return err
	}
	if !bytes.Equal(key.Public().(ed25519.PublicKey), t.pub) {
		return errors.New("the seed does not belong to Preen's built-in public key")
	}
	body, err := readSourceFile(rules, agentcheck.MaxDataBody)
	if err != nil {
		return err
	}
	d, err := datafile.DecodeAgentRules(body)
	if err != nil {
		return fmt.Errorf("%s: %w", rules, err)
	}
	h := datafile.Header{Kind: datafile.AgentRulesKind, Version: version, Created: t.now().UTC().Truncate(time.Second), MinPreen: minPreen}
	file, err := datafile.EncodeRaw(h, body, key)
	if err != nil {
		return err
	}
	if _, _, err := datafile.DecodeRaw(file, h.Kind, t.pub, "dev"); err != nil {
		return fmt.Errorf("the new file does not verify: %w", err)
	}
	if err := writeFile(out, file); err != nil {
		return err
	}
	fmt.Fprintf(t.stdout, "Wrote %s: %s version %d, %d rules, %d places.\n", out, h.Kind, version, len(d.Rules), len(d.Places))
	return nil
}

func isGeoKind(kind string) bool {
	switch kind {
	case datafile.GeoIPKind, datafile.GeoMapKind, datafile.GeoCityKind, datafile.GeoShapesKind:
		return true
	}
	return false
}

// geoBody turns a source into the body of a geo kind: geoip and geomap are
// signed as they are; geocity is made from a city table in the AVGC format and
// geoshapes from a Natural Earth countries GeoJSON.
func geoBody(kind string, source []byte) ([]byte, error) {
	switch kind {
	case datafile.GeoCityKind:
		return geo.BuildCity(source)
	case datafile.GeoShapesKind:
		return geo.BuildShapes(source)
	}
	return source, nil
}

// buildGeo signs a geo body as a data file: geoip.bin or geomap.bin as it is, or the body built from the source for geocity and geoshapes. The
// body must parse with package geo first, so a damaged table is never signed.
func (t *tool) buildGeo(kind string, version int64, minPreen, source, rules, bazaar, out string) error {
	if rules != "" || bazaar != "" {
		return errors.New("--rules and --bazaar are for the malware kind")
	}
	if version <= 0 || minPreen == "" || source == "" || out == "" {
		return errors.New("--version, --min-preen, --source and --out are required")
	}
	spec, _ := datafile.SpecOf(kind)
	key, err := readSeed(t.stdin)
	if err != nil {
		return err
	}
	if !bytes.Equal(key.Public().(ed25519.PublicKey), t.pub) {
		return errors.New("the seed does not belong to Preen's built-in public key")
	}
	src, err := readSourceFile(source, geoBodyLimit(kind))
	if err != nil {
		return err
	}
	body, err := geoBody(kind, src)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if err := spec.Raw(body); err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	h := datafile.Header{Kind: kind, Version: version, Created: t.now().UTC().Truncate(time.Second), MinPreen: minPreen}
	encode, decode := datafile.EncodeRaw, datafile.DecodeRaw
	if spec.Encoding == datafile.EncodingPlain {
		encode, decode = datafile.EncodePlain, datafile.DecodePlain
	}
	file, err := encode(h, body, key)
	if err != nil {
		return err
	}
	if _, body2, err := decode(file, kind, t.pub, "dev"); err != nil || !bytes.Equal(body, body2) {
		return fmt.Errorf("the new file does not verify: %v", err)
	}
	if err := writeFile(out, file); err != nil {
		return err
	}
	fmt.Fprintf(t.stdout, "Wrote %s: %s version %d, %d bytes.\n", out, kind, version, len(body))
	return nil
}

func geoBodyLimit(kind string) int64 {
	switch kind {
	case datafile.GeoIPKind:
		return geo.MaxGeoIPBody
	case datafile.GeoCityKind:
		return geo.MaxCitySource
	case datafile.GeoShapesKind:
		return geo.MaxShapesSource
	}
	return geo.MaxGeoMapBody
}

// readSourceFile reads a regular file of at most max bytes.
func readSourceFile(path string, max int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, max)
	}
	return b, nil
}

// writeFile writes through a new temporary file in the target folder, then
// syncs and renames it. A link at a fixed temporary name is never followed.
func writeFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	done := false
	defer func() {
		if !done {
			f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(b); err != nil {
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	done = true
	return nil
}

var sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// parseBazaar reads a MalwareBazaar CSV export and keeps the macOS rows.
func parseBazaar(r io.Reader) (entries []datafile.MalwareEntry, skipped int, err error) {
	cr := csv.NewReader(r)
	cr.Comment = '#'
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	cr.LazyQuotes = true
	seen := map[string]bool{}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		if len(rec) < 9 {
			skipped++
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(rec[6]))
		mime := strings.ToLower(strings.TrimSpace(rec[7]))
		switch typ {
		case "macho", "dmg", "pkg", "app", "osx":
		default:
			if mime != "application/x-mach-binary" {
				continue
			}
		}
		hash := strings.ToLower(strings.TrimSpace(rec[1]))
		if !sha256RE.MatchString(hash) {
			skipped++
			continue
		}
		id := "mb-" + hash[:16]
		if seen[id] {
			continue
		}
		seen[id] = true
		entries = append(entries, datafile.MalwareEntry{
			ID: id, Family: family(rec[8]), Severity: "malware",
			Desc: "Known malware sample (MalwareBazaar).", Hash: hash,
		})
	}
	return entries, skipped, nil
}

func family(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100])
	}
	switch strings.ToLower(s) {
	case "", "n/a", "none", "null":
		return "Unknown"
	}
	return s
}

func (t *tool) verify(args []string) error {
	var file string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		file, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(t.stderr)
	kind := fs.String("kind", "", "kind of data")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if file == "" && fs.NArg() == 1 {
		file = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return errors.New("unexpected argument " + fs.Arg(0))
	}
	if file == "" || *kind == "" {
		return errors.New("usage: preen-data verify FILE --kind K")
	}
	raw, err := datafile.ReadSource(file)
	if err != nil {
		return err
	}
	if isGeoKind(*kind) {
		spec, _ := datafile.SpecOf(*kind)
		decode := datafile.DecodeRaw
		if spec.Encoding == datafile.EncodingPlain {
			decode = datafile.DecodePlain
		}
		h, body, err := decode(raw, *kind, t.pub, "dev")
		if err != nil {
			return err
		}
		if err := spec.Raw(body); err != nil {
			return err
		}
		fmt.Fprintf(t.stdout, "kind: %s\nversion: %d\ncreated: %s\ncount: %d\n", h.Kind, h.Version, h.Created.Format(time.RFC3339), h.Count)
		return nil
	}
	if *kind == datafile.AgentRulesKind {
		h, body, err := datafile.DecodeRaw(raw, *kind, t.pub, "dev")
		if err != nil {
			return err
		}
		d, err := datafile.DecodeAgentRules(body)
		if err != nil {
			return err
		}
		fmt.Fprintf(t.stdout, "kind: %s\nversion: %d\ncreated: %s\nrules: %d\nplaces: %d\n",
			h.Kind, h.Version, h.Created.Format(time.RFC3339), len(d.Rules), len(d.Places))
		return nil
	}
	if datafile.IsBlocklistKind(*kind) {
		h, body, err := datafile.DecodeRaw(raw, *kind, t.pub, "dev")
		if err != nil {
			return err
		}
		b, err := datafile.DecodeBlocklist(body)
		if err != nil {
			return err
		}
		fmt.Fprintf(t.stdout, "kind: %s\nversion: %d\ncreated: %s\nname: %s\nsource: %s\nlicence: %s\ndomains: %d\n",
			h.Kind, h.Version, h.Created.Format(time.RFC3339), b.Name, b.Source, b.Licence, len(b.Domains))
		return nil
	}
	h, entries, err := datafile.Decode(raw, *kind, t.pub, "dev")
	if err != nil {
		return err
	}
	if *kind == datafile.MalwareKind {
		if _, err := datafile.DecodeMalware(entries); err != nil {
			return err
		}
	}
	fmt.Fprintf(t.stdout, "kind: %s\nversion: %d\ncreated: %s\ncount: %d\n", h.Kind, h.Version, h.Created.Format(time.RFC3339), h.Count)
	return nil
}
