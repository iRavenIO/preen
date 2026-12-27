package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/dataindex"
)

const indexName = "index.json"

// space is the shared data space on the server that holds the files and the
// index. It is a space of the data server: every write names the version it replaces.
type space interface {
	// Get gives a file and its version, or found false when the space has none
	// of that name.
	Get(ctx context.Context, name string) (body []byte, version int64, found bool, err error)
	// Sum gives the SHA-256 of a file's bytes in hex, or found false.
	Sum(ctx context.Context, name string) (sum string, found bool, err error)
	// Put writes a file over version base, 0 for a new one.
	Put(ctx context.Context, name string, base int64, body []byte) error
}

// localFile is one verified file of the folder.
type localFile struct {
	entry dataindex.Entry
	body  []byte
}

// verifiedFiles reads and verifies every .pdat of a folder. One bad file
// stops the whole run, so that nothing is sent from a doubtful folder.
func (t *tool) verifiedFiles(dir string) ([]localFile, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.pdat"))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("no .pdat file in " + dir)
	}
	var out []localFile
	for _, path := range names {
		kind := strings.TrimSuffix(filepath.Base(path), ".pdat")
		spec, ok := datafile.SpecOf(kind)
		if !ok {
			return nil, fmt.Errorf("%s: not a known kind of data", filepath.Base(path))
		}
		raw, err := datafile.ReadSource(path)
		if err != nil {
			return nil, err
		}
		version, err := t.checkFile(raw, kind, spec)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		// The version is in the name: a send that breaks never changes a
		// file the old index points to.
		out = append(out, localFile{dataindex.Entry{Kind: kind, Version: version,
			File: fmt.Sprintf("%s-%d.pdat", kind, version), Size: int64(len(raw))}, raw})
	}
	return out, nil
}

func (t *tool) checkFile(raw []byte, kind string, spec datafile.Spec) (int64, error) {
	if spec.Encoding != datafile.EncodingBinary && spec.Encoding != datafile.EncodingPlain {
		h, entries, err := datafile.Decode(raw, kind, t.pub, "dev")
		if err == nil && spec.Entries != nil {
			err = spec.Entries(entries)
		}
		return h.Version, err
	}
	decode := datafile.DecodeRaw
	if spec.Encoding == datafile.EncodingPlain {
		decode = datafile.DecodePlain
	}
	h, body, err := decode(raw, kind, t.pub, "dev")
	if err == nil && spec.Raw != nil {
		err = spec.Raw(body)
	}
	return h.Version, err
}

// send puts the newer files into the space and the index last. A version is
// never lowered and a kind the folder lacks keeps its entry. Every name is
// looked at before the first write, so that a file with other bytes under a
// name stops the run before anything is sent.
func send(ctx context.Context, sp space, files []localFile, withdraw string, out io.Writer) error {
	old := dataindex.Index{Format: dataindex.Format}
	raw, base, found, err := sp.Get(ctx, indexName)
	if err != nil {
		return fmt.Errorf("reading the index: %w", err)
	}
	if found {
		if old, err = dataindex.Parse(raw); err != nil {
			return fmt.Errorf("the index in the space is not usable: %w", err)
		}
		if err := writable(raw, old); err != nil {
			return err
		}
	}
	next := dataindex.Index{Format: dataindex.Format, Kinds: slices.Clone(old.Kinds)}
	var todo []localFile
	for _, f := range files {
		i := slices.IndexFunc(next.Kinds, func(e dataindex.Entry) bool { return e.Kind == f.entry.Kind })
		if i >= 0 {
			if f.entry.Version < next.Kinds[i].Version {
				fmt.Fprintf(out, "kept: %s version %d is in the space, the folder has the older %d\n", f.entry.Kind, next.Kinds[i].Version, f.entry.Version)
				continue
			}
			if f.entry.Version == next.Kinds[i].Version && f.entry.Size != next.Kinds[i].Size {
				return fmt.Errorf("%s version %d is in the space with another size: build it with a higher version", f.entry.Kind, f.entry.Version)
			}
		}
		sum, there, err := sp.Sum(ctx, f.entry.File)
		if err != nil {
			return fmt.Errorf("asking for %s: %w", f.entry.File, err)
		}
		if there {
			if h := sha256.Sum256(f.body); sum != hex.EncodeToString(h[:]) {
				return fmt.Errorf("%s is in the space with other bytes: build it with a higher version", f.entry.File)
			}
		} else {
			todo = append(todo, f)
		}
		switch {
		case i < 0:
			next.Kinds = append(next.Kinds, f.entry)
		case f.entry.Version > next.Kinds[i].Version:
			next.Kinds[i] = f.entry
		}
	}
	if withdraw != "" {
		if slices.ContainsFunc(files, func(f localFile) bool { return f.entry.Kind == withdraw }) {
			return fmt.Errorf("%s is in the folder and is to be withdrawn", withdraw)
		}
		n := len(next.Kinds)
		next.Kinds = slices.DeleteFunc(next.Kinds, func(e dataindex.Entry) bool { return e.Kind == withdraw })
		if len(next.Kinds) == n {
			return fmt.Errorf("the index has no kind %s to withdraw", withdraw)
		}
		fmt.Fprintf(out, "withdrawn from the index: %s\n", withdraw)
	}
	changed := !slices.Equal(old.Kinds, next.Kinds)
	if len(todo) == 0 && !changed {
		fmt.Fprintln(out, "nothing new to send")
		return nil
	}
	var index []byte
	if changed {
		if index, err = dataindex.Encode(next); err != nil {
			return err
		}
	}
	for _, f := range todo {
		if err := sp.Put(ctx, f.entry.File, 0, f.body); err != nil {
			return fmt.Errorf("sending %s: %w", f.entry.File, err)
		}
		fmt.Fprintf(out, "sent: %s\n", f.entry.File)
	}
	if changed {
		if err := sp.Put(ctx, indexName, base, index); err != nil {
			return fmt.Errorf("sending the index: %w", err)
		}
		fmt.Fprintln(out, "sent: "+indexName)
	}
	return nil
}

// writable refuses an index that says more than this build knows: writing it
// again would drop that from the server.
func writable(raw []byte, read dataindex.Index) error {
	var top map[string]json.RawMessage
	var list []map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil || json.Unmarshal(top["kinds"], &list) != nil {
		return errors.New("the index in the space is not usable")
	}
	more := len(top) != 2 || len(list) != len(read.Kinds)
	for _, e := range list {
		more = more || len(e) != 4
	}
	if more {
		return errors.New("the index in the space names a kind or a field this build does not know: publish with a newer build")
	}
	return nil
}

// dataSpace is a shared space of the data server.
type dataSpace struct {
	files  string // the address of the space's files, ending in "path:"
	key    string
	client *http.Client
}

var spaceRE = regexp.MustCompile(`^spc_[A-Za-z0-9_-]{1,124}$`)

// serverURL accepts an https address with a host and nothing else.
func serverURL(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || strings.Contains(address, "#") {
		return nil, errors.New("the address must be an https address with no path, as https://server")
	}
	return u, nil
}

func newDataSpace(address, spaceID, key string, client *http.Client) (*dataSpace, error) {
	u, err := serverURL(address)
	if err != nil {
		return nil, err
	}
	if !spaceRE.MatchString(spaceID) {
		return nil, errors.New("the space must be the id of a data space, as spc_...")
	}
	c := *client
	// A redirect could carry the key to another place.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return errRedirect }
	return &dataSpace{"https://" + u.Host + "/muninn/v1/spaces/" + spaceID + "/files/path:", key, &c}, nil
}

var errRedirect = errors.New("the server answered with a redirect")

// publishClient is the client of a send. caFile adds one authority, for a
// local installation; it is refused for any other address.
func publishClient(address, caFile string) (*http.Client, error) {
	c := &http.Client{Timeout: 30 * time.Minute}
	if caFile == "" {
		return c, nil
	}
	u, err := serverURL(address)
	if err != nil {
		return nil, err
	}
	if host := strings.ToLower(u.Hostname()); !strings.HasSuffix(host, ".localhost") || host == ".localhost" {
		return nil, errors.New("CA_FILE is only for an address below .localhost")
	}
	raw, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("CA_FILE must hold one certificate in PEM form")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errors.New("CA_FILE must hold one certificate in PEM form")
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	pool.AddCert(cert)
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	c.Transport = t
	return c, nil
}

// do asks for one file. found is false only for a GET or a HEAD of a file the
// space does not have. A HEAD has no body to say why; the GET of the index,
// which comes first, has already found the space. No error repeats what the
// server said.
func (s *dataSpace) do(ctx context.Context, method, name string, header http.Header, body []byte) (res *http.Response, found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, method, s.files+url.PathEscape(name), bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	if header != nil {
		req.Header = header
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err = s.client.Do(req)
	if err != nil {
		// The error of the client names the target of a redirect, which the
		// server chooses.
		if errors.Is(err, errRedirect) {
			return nil, false, errRedirect
		}
		return nil, false, err
	}
	switch {
	case res.StatusCode == http.StatusOK, method == http.MethodPut && res.StatusCode == http.StatusCreated:
		return res, true, nil
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if method == http.MethodHead {
			return nil, false, nil
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&e)
		switch {
		case e.Error.Code == "space_not_found":
			return nil, false, errors.New("The space cannot be reached: check SPACE and the rights of the key.")
		case e.Error.Code == "file_not_found" && method == http.MethodGet:
			return nil, false, nil
		}
	}
	return nil, false, fmt.Errorf("the server answered %d %s", res.StatusCode, http.StatusText(res.StatusCode))
}

func (s *dataSpace) Get(ctx context.Context, name string) ([]byte, int64, bool, error) {
	res, found, err := s.do(ctx, http.MethodGet, name, nil, nil)
	if err != nil || !found {
		return nil, 0, false, err
	}
	defer res.Body.Close()
	version, err := strconv.ParseInt(res.Header.Get("odin-version"), 10, 64)
	if err != nil || version < 1 {
		return nil, 0, false, errors.New("the server named no version of the file")
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, dataindex.MaxBytes+1))
	if err != nil {
		return nil, 0, false, err
	}
	return b, version, true, nil
}

var etagRE = regexp.MustCompile(`^"([0-9a-f]{64})"$`)

func (s *dataSpace) Sum(ctx context.Context, name string) (string, bool, error) {
	res, found, err := s.do(ctx, http.MethodHead, name, nil, nil)
	if err != nil || !found {
		return "", false, err
	}
	res.Body.Close()
	m := etagRE.FindStringSubmatch(res.Header.Get("ETag"))
	if m == nil {
		return "", false, errors.New("the server named no checksum of the file")
	}
	return m[1], true, nil
}

func (s *dataSpace) Put(ctx context.Context, name string, base int64, body []byte) error {
	h := http.Header{}
	h.Set("odin-base", strconv.FormatInt(base, 10))
	h.Set("Content-Type", "application/octet-stream")
	res, _, err := s.do(ctx, http.MethodPut, name, h, body)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// missingKinds names the known kinds the folder does not hold.
func missingKinds(files []localFile) []string {
	return slices.DeleteFunc(datafile.Kinds(), func(k string) bool {
		return slices.ContainsFunc(files, func(f localFile) bool { return f.entry.Kind == k })
	})
}

// publish shows what would go, or with --send sends it. The key of the server
// is read from standard input only, and only with --send.
func (t *tool) publish(args []string) error {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(t.stderr)
	dir := fs.String("dir", "", "folder with the .pdat files")
	doSend := fs.Bool("send", false, "send; without it nothing leaves this Mac")
	address := fs.String("address", "", "https address of the server, with no path")
	spaceID := fs.String("space", "", "id of the shared data space, spc_...")
	withdraw := fs.String("withdraw", "", "a kind that the index names no more; its file stays in the space")
	caFile := fs.String("ca-file", "", "one more authority, only for an address below .localhost")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *dir == "" || fs.NArg() != 0 {
		return errors.New("usage: preen-data publish --dir D [--send --address URL --space spc_ID [--withdraw KIND] [--ca-file F]]")
	}
	files, err := t.verifiedFiles(*dir)
	if err != nil {
		return err
	}
	if m := missingKinds(files); len(m) > 0 {
		fmt.Fprintf(t.stdout, "not in the folder: %s\n", strings.Join(m, ", "))
	}
	if !*doSend {
		ix := dataindex.Index{Format: dataindex.Format}
		for _, f := range files {
			fmt.Fprintf(t.stdout, "would send: %s (%d bytes)\n", f.entry.File, f.entry.Size)
			ix.Kinds = append(ix.Kinds, f.entry)
		}
		b, err := dataindex.Encode(ix)
		if err != nil {
			return err
		}
		fmt.Fprintf(t.stdout, "dry run, nothing was sent. The index of this folder:\n%s", b)
		return nil
	}
	if *address == "" || *spaceID == "" {
		return errors.New("--send needs --address and --space")
	}
	key, err := io.ReadAll(io.LimitReader(t.stdin, 4096))
	if err != nil {
		return err
	}
	k := strings.TrimSpace(string(key))
	if k == "" || strings.ContainsFunc(k, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("the key on stdin is empty or not one word")
	}
	client, err := publishClient(*address, *caFile)
	if err != nil {
		return err
	}
	sp, err := newDataSpace(*address, *spaceID, k, client)
	if err != nil {
		return err
	}
	if err := send(context.Background(), sp, files, *withdraw, t.stdout); err != nil {
		// Words of the server's index can stand in an error.
		return errors.New(strings.ReplaceAll(err.Error(), k, "(key)"))
	}
	return nil
}
