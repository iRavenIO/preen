package main

import (
	"context"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/dataindex"
)

const spaceFiles = "/muninn/v1/spaces/spc_data/files/path:"

// fakeServer is the file routes of the data server that publish uses.
type fakeServer struct {
	mu       sync.Mutex
	files    map[string][]byte
	versions map[string]int
	puts     []string
	asked    int
	fail     string // a PUT of this name breaks
}

func newFake() *fakeServer {
	return &fakeServer{files: map[string][]byte{}, versions: map[string]int{}}
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	if r.Header.Get("Authorization") != "Bearer k3y" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	name, ok := strings.CutPrefix(r.URL.EscapedPath(), spaceFiles)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPut {
		if name == f.fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.ContentLength < 0 || r.Header.Get("odin-base") != strconv.Itoa(f.versions[name]) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.files[name], _ = io.ReadAll(r.Body)
		f.versions[name]++
		f.puts = append(f.puts, name)
		if f.versions[name] == 1 {
			w.WriteHeader(http.StatusCreated)
		}
		return
	}
	b, ok := f.files[name]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"code":"file_not_found","message":"m"}}`)
		return
	}
	w.Header().Set("odin-version", strconv.Itoa(f.versions[name]))
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(b)))
	http.ServeContent(w, r, "x", time.Time{}, strings.NewReader(string(b)))
}

func localData(name string, version int64, body string) localFile {
	return localFile{dataindex.Entry{Kind: name, Version: version, File: name + "-" + string(rune('0'+version)) + ".pdat", Size: int64(len(body))}, []byte(body)}
}

func testSpace(t *testing.T, h http.Handler) (*dataSpace, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	sp, err := newDataSpace(srv.URL, "spc_data", "k3y", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return sp, srv
}

func TestSendOrderBreakAndAgain(t *testing.T) {
	f := newFake()
	sp, _ := testSpace(t, f)
	run := func(files ...localFile) error { return send(context.Background(), sp, files, "", io.Discard) }
	if err := run(localData("malware", 1, "a"), localData("geoip", 1, "b")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"malware-1.pdat", "geoip-1.pdat", indexName}; !slices.Equal(f.puts, want) {
		t.Fatalf("order %v", f.puts)
	}
	oldIndex := string(f.files[indexName])

	f.puts, f.fail = nil, "geoip-2.pdat"
	if err := run(localData("malware", 2, "aa"), localData("geoip", 2, "bb")); err == nil {
		t.Fatal("a broken send gave no error")
	}
	if string(f.files[indexName]) != oldIndex {
		t.Fatal("the index changed after a break")
	}
	f.puts, f.fail = nil, ""
	if err := run(localData("malware", 2, "aa"), localData("geoip", 2, "bb")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"geoip-2.pdat", indexName}; !slices.Equal(f.puts, want) {
		t.Fatalf("second run sent %v", f.puts)
	}

	// An older folder lowers nothing, and a kind it lacks stays.
	f.puts = nil
	if err := run(localData("malware", 1, "a")); err != nil || len(f.puts) != 0 {
		t.Fatalf("older folder: %v, sent %v", err, f.puts)
	}
	if err := run(localData("malware", 2, "other")); err == nil {
		t.Fatal("same version with other content was accepted")
	}
}

func TestOtherBytesUnderANameStopTheRun(t *testing.T) {
	for name, files := range map[string][]localFile{
		"a file the index names": {localData("malware", 1, "A"), localData("geoip", 2, "bb")},
		"a file left by a break": {localData("geoip", 2, "bb"), localData("malware", 3, "new")},
	} {
		f := newFake()
		sp, _ := testSpace(t, f)
		if err := send(context.Background(), sp, []localFile{localData("malware", 1, "a")}, "", io.Discard); err != nil {
			t.Fatal(err)
		}
		f.files["malware-3.pdat"], f.versions["malware-3.pdat"] = []byte("old"), 1
		index, puts := string(f.files[indexName]), len(f.puts)
		err := send(context.Background(), sp, files, "", io.Discard)
		if err == nil || !strings.Contains(err.Error(), "other bytes") {
			t.Errorf("%s: %v", name, err)
		}
		if len(f.puts) != puts || string(f.files[indexName]) != index {
			t.Errorf("%s: something was sent: %v", name, f.puts[puts:])
		}
	}
}

func TestIndexWithMoreThanThisBuildKnowsIsNotRewritten(t *testing.T) {
	for _, index := range []string{
		`{"format":1,"kinds":[],"later":true}`,
		`{"format":1,"kinds":[{"kind":"malware","version":1,"file":"a","size":1,"later":1}]}`,
		`{"format":1,"kinds":[{"kind":"later","version":1,"file":"a","size":1}]}`,
	} {
		f := newFake()
		f.files[indexName], f.versions[indexName] = []byte(index), 1
		sp, _ := testSpace(t, f)
		if err := send(context.Background(), sp, []localFile{localData("malware", 2, "aa")}, "", io.Discard); err == nil || len(f.puts) != 0 {
			t.Errorf("%s: %v, sent %v", index, err, f.puts)
		}
	}
}

func TestRedirectIsRefusedAndTheKeyIsNeverSaid(t *testing.T) {
	var elsewhere int
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	sp, _ := testSpace(t, http.RedirectHandler(other.URL+"/?k3y", http.StatusTemporaryRedirect))
	for _, err := range []error{
		sp.Put(context.Background(), "a", 0, []byte("x")),
		send(context.Background(), sp, []localFile{localData("malware", 1, "a")}, "", io.Discard),
	} {
		if err == nil || !strings.Contains(err.Error(), "redirect") || strings.Contains(err.Error(), "k3y") {
			t.Errorf("%v", err)
		}
	}
	if elsewhere != 0 {
		t.Error("the redirect was followed")
	}
}

func TestOnlyAMissingFileCountsAsNew(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":{"code":"space_not_found","message":"m"}}`: "The space cannot be reached",
		`{"error":{"code":"not_found","message":"m"}}`:       "answered 404",
		``: "answered 404",
	} {
		var puts int
		sp, _ := testSpace(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				puts++
			}
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, body)
		}))
		err := send(context.Background(), sp, []localFile{localData("malware", 1, "a")}, "", io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) || puts != 0 {
			t.Errorf("%q: %v, %d writes", body, err, puts)
		}
	}
	f := newFake()
	sp, _ := testSpace(t, f)
	if _, _, found, err := sp.Get(context.Background(), indexName); err != nil || found {
		t.Errorf("a missing file: %v %v", found, err)
	}
}

func TestServerAddressAndSpace(t *testing.T) {
	for _, a := range []string{"http://example.invalid", "https://example.invalid/data", "https://u@example.invalid",
		"https://example.invalid?a=1", "https://example.invalid?", "https://example.invalid#a", "https://", "example.invalid", ""} {
		if _, err := newDataSpace(a, "spc_data", "k3y", http.DefaultClient); err == nil {
			t.Errorf("address %q accepted", a)
		}
	}
	for _, id := range []string{"", "me", "usr_a", "spc_", "spc_a/b", "spc_a/../me", "spc_a?b", "spc_%2e"} {
		if _, err := newDataSpace("https://example.invalid", id, "k3y", http.DefaultClient); err == nil {
			t.Errorf("space %q accepted", id)
		}
	}
	if _, err := newDataSpace("https://example.invalid:8443/", "spc_data", "k3y", http.DefaultClient); err != nil {
		t.Error(err)
	}
}

func TestCAFileOnlyBelowLocalhost(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"https://preen.iraven.io", "https://localhost", "https://127.0.0.1", "https://a.localhost.example.com",
		"https://notlocalhost", "https://.localhost", "http://a.localhost"} {
		if _, err := publishClient(a, ca); err == nil {
			t.Errorf("%s: CA_FILE accepted", a)
		}
	}
	if _, err := publishClient("https://server.localhost:8443", ca); err != nil {
		t.Error(err)
	}
	if err := os.WriteFile(ca, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := publishClient("https://server.localhost", ca); err == nil {
		t.Error("a file with no certificate was accepted")
	}
}

func TestPublishDryRunAndBadFile(t *testing.T) {
	e := newEnv(t)
	src := e.bytesFile("geoip.bin", geoIPSource())
	dir := t.TempDir()
	code, _, errs := e.run(e.seed, "build", "--kind", "geoip", "--version", "7", "--min-preen", "0.3.0", "--source", src, "--out", filepath.Join(dir, "geoip.pdat"))
	if code != 0 {
		t.Fatal(errs)
	}
	// Without --send no request is made, also with an address.
	f := newFake()
	_, srv := testSpace(t, f)
	code, out, errs := e.run("k3y", "publish", "--dir", dir, "--address", srv.URL, "--space", "spc_data")
	if f.asked != 0 || !strings.Contains(out, "not in the folder: malware, geomap, ") {
		t.Fatalf("asked %d: %q", f.asked, out)
	}
	if code != 0 || !strings.Contains(out, "would send: geoip-7.pdat") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if err := os.WriteFile(filepath.Join(dir, "geomap.pdat"), []byte("not a data file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := e.run("", "publish", "--dir", dir); code == 0 || strings.Contains(out, "would send") {
		t.Fatalf("a bad file did not stop the run: %q", out)
	}
}

func TestSendWithdrawsAKind(t *testing.T) {
	f := newFake()
	sp, _ := testSpace(t, f)
	malware := localData("malware", 1, "a")
	if err := send(context.Background(), sp, []localFile{malware, localData("geoip", 1, "b")}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	before := string(f.files[indexName])
	for _, wrong := range []string{"malware", "geomap"} {
		f.puts = nil
		if err := send(context.Background(), sp, []localFile{malware}, wrong, io.Discard); err == nil || len(f.puts) != 0 {
			t.Fatalf("%s: error %v, sent %v", wrong, err, f.puts)
		}
	}
	if string(f.files[indexName]) != before {
		t.Fatal("a refused withdrawal changed the index")
	}
	if err := send(context.Background(), sp, []localFile{malware}, "geoip", io.Discard); err != nil {
		t.Fatal(err)
	}
	if after := string(f.files[indexName]); strings.Contains(after, "geoip") || !strings.Contains(after, "malware-1.pdat") {
		t.Fatalf("index after the withdrawal: %s", after)
	}
}
