package updates

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The address the made names resolve to. It is never dialed: the dialer of the
// tests sends it to the local server and refuses every other address, so no
// test can leave this Mac.
const (
	publicIP = "93.184.216.34"
	host     = "feed.example.com" // on the certificate of httptest
	base     = "https://" + host
)

type servers struct {
	tls, plain *httptest.Server
	mu         sync.Mutex
	names      map[string][]string
	dialed     []string
}

func (s *servers) lookup(_ context.Context, name string) ([]netip.Addr, error) {
	list, ok := s.names[name]
	if !ok {
		return nil, errors.New("no such name")
	}
	var out []netip.Addr
	for _, a := range list {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

// newTest starts a TLS and a plain server with h and gives a client that can
// reach nothing else.
func newTest(t *testing.T, h http.HandlerFunc) (*Client, *servers) {
	t.Helper()
	s := &servers{names: map[string][]string{host: {publicIP}, "other.test": {publicIP}}}
	quiet := log.New(io.Discard, "", 0)
	s.tls = httptest.NewUnstartedServer(h)
	s.tls.Config.ErrorLog = quiet
	s.tls.StartTLS()
	s.plain = httptest.NewServer(h)
	t.Cleanup(s.tls.Close)
	t.Cleanup(s.plain.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.tls.Certificate())
	to := map[string]string{
		publicIP + ":443":  s.tls.Listener.Addr().String(),
		publicIP + ":8443": s.tls.Listener.Addr().String(),
		publicIP + ":80":   s.plain.Listener.Addr().String(),
	}
	c := &Client{
		proxied: func() bool { return false },
		lookup:  s.lookup,
		local:   func() []netip.Prefix { return nil },
		roots:   roots,
		// Long enough for a loaded Mac; the slow tests set a short one.
		timeout: 10 * time.Second,
		idle:    10 * time.Second,
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			s.mu.Lock()
			s.dialed = append(s.dialed, address)
			s.mu.Unlock()
			real, ok := to[address]
			if !ok {
				t.Errorf("the client dialed %s", address)
				return nil, errors.New("refused by the test")
			}
			return (&net.Dialer{}).DialContext(ctx, network, real)
		},
	}
	return c, s
}

// bomb is gzip that unpacks to size zero bytes.
func bomb(size int) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write(make([]byte, size))
	z.Close()
	return b.Bytes()
}

func ok(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "<rss/>") }

func wantErr(t *testing.T, c *Client, address string, want error) {
	t.Helper()
	body, err := c.Feed(t.Context(), address)
	if !errors.Is(err, want) || body != nil {
		t.Errorf("Feed(%q) = %d bytes, %v; want %v", address, len(body), err, want)
	}
}

func TestFeedReads(t *testing.T) {
	c, s := newTest(t, ok)
	body, err := c.Feed(t.Context(), base+"/appcast.xml")
	if err != nil || string(body) != "<rss/>" {
		t.Fatal(string(body), err)
	}
	// The port the address of the app names is used.
	if _, err := c.Feed(t.Context(), base+":8443/a"); err != nil {
		t.Fatal(err)
	}
	if want := []string{publicIP + ":443", publicIP + ":8443"}; !slices.Equal(s.dialed, want) {
		t.Error(s.dialed)
	}
}

func TestPlainAddressAndUserInfo(t *testing.T) {
	c, s := newTest(t, ok)
	wantErr(t, c, "http://"+host+"/a", ErrNotSecure)
	wantErr(t, c, "file:///etc/passwd", ErrNotSecure)
	wantErr(t, c, "ftp://"+host+"/a", ErrNotSecure)
	wantErr(t, c, "https://name:secret@"+host+"/a", ErrRefused)
	wantErr(t, c, "https://name@"+host+"/a", ErrRefused)
	wantErr(t, c, "https:///a", ErrRefused)
	wantErr(t, c, base+"/"+strings.Repeat("a", maxURL), ErrRefused)
	if len(s.dialed) != 0 {
		t.Error("dialed", s.dialed)
	}
}

func TestRedirects(t *testing.T) {
	var target string
	c, s := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch n, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/n/")); {
		case err == nil && n > 0:
			http.Redirect(w, r, "/n/"+strconv.Itoa(n-1), http.StatusFound)
		case r.URL.Path == "/to":
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		default:
			ok(w, r)
		}
	})
	if _, err := c.Feed(t.Context(), base+"/n/5"); err != nil {
		t.Error("5 redirects:", err)
	}
	wantErr(t, c, base+"/n/6", ErrOther)

	s.names["inside.test"] = []string{"192.168.1.1"}
	s.names["second.test"] = []string{publicIP}
	for _, tc := range []struct {
		to   string
		want error
	}{
		{"http://" + host + "/x", ErrNotSecure},
		{"https://10.0.0.1/x", ErrRefused},
		{"https://[::1]/x", ErrRefused},
		{"https://inside.test/x", ErrRefused},
		{"https://user:pw@" + host + "/x", ErrRefused},
		{base + ":9999/x", ErrRefused},
		{base + ":22/x", ErrRefused},
	} {
		target = tc.to
		wantErr(t, c, base+"/to", tc.want)
	}
	// A redirect to 443 from a named port is allowed.
	target = base + "/x"
	if _, err := c.Feed(t.Context(), base+":8443/to"); err != nil {
		t.Error(err)
	}
}

func TestRefusedAddresses(t *testing.T) {
	c, s := newTest(t, ok)
	for _, ip := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.169.254", "100.64.0.1", "0.0.0.0",
		"224.0.0.1", "255.255.255.255", "::", "::1", "fc00::1", "fd12::1", "fe80::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::127.0.0.1", "::ffff:0:127.0.0.1", "64:ff9b::7f00:1",
		"64:ff9b::a00:1", "64:ff9b:1::1", "2002:7f00:1::", "2001::1", "2001:db8::1", "fe80::1%en0",
	} {
		s.names["name.test"] = []string{ip}
		wantErr(t, c, "https://name.test/a", ErrRefused)
		// As a literal in the address.
		lit := ip
		if strings.Contains(ip, ":") {
			lit = "[" + strings.ReplaceAll(ip, "%", "%25") + "]"
		}
		wantErr(t, c, "https://"+lit+"/a", ErrRefused)
	}
	// One private address among two refuses the name, in either order.
	for _, two := range [][]string{{publicIP, "10.0.0.1"}, {"10.0.0.1", publicIP}} {
		s.names["name.test"] = two
		wantErr(t, c, "https://name.test/a", ErrRefused)
	}
	// An address that looks public and is in a network of this Mac.
	c.local = func() []netip.Prefix { return prefixes("93.184.216.0/24") }
	wantErr(t, c, base+"/a", ErrRefused)
	if len(s.dialed) != 0 {
		t.Error("dialed", s.dialed)
	}
}

func TestPublicAddresses(t *testing.T) {
	for _, ip := range []string{publicIP, "8.8.8.8", "100.128.0.1", "172.32.0.1", "2606:4700::1111", "64:ff9b::808:808"} {
		if !public(netip.MustParseAddr(ip)) {
			t.Error(ip, "refused")
		}
	}
}

// The real client refuses this Mac before it connects. Only loopback is named,
// so that even a broken check stays here.
func TestRealClientRefusesThisMac(t *testing.T) {
	for _, a := range []string{"https://127.0.0.1/a", "https://[::1]/a", "https://localhost/a"} {
		wantErr(t, New(), a, ErrRefused)
	}
}

func TestNoProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://user:secret@proxy.test:3128")
	c, s := newTest(t, ok)
	if _, err := c.Feed(t.Context(), base+"/a"); err != nil || !slices.Equal(s.dialed, []string{publicIP + ":443"}) {
		t.Error(err, s.dialed)
	}
}

func TestCertificate(t *testing.T) {
	c, _ := newTest(t, ok)
	// A name that is not on the certificate.
	wantErr(t, c, "https://other.test/a", ErrOther)
	// An authority that is not trusted.
	c.roots = x509.NewCertPool()
	wantErr(t, c, base+"/a", ErrOther)
}

func TestOldTLS(t *testing.T) {
	c, s := newTest(t, ok)
	s.tls.TLS.MinVersion, s.tls.TLS.MaxVersion = tls.VersionTLS10, tls.VersionTLS11
	wantErr(t, c, base+"/a", ErrOther)
}

func TestTooLarge(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if r.URL.Path == "/length" {
			w.Header().Set("Content-Length", strconv.Itoa(n))
		} else {
			w.(http.Flusher).Flush() // chunked, no length
		}
		w.Write(bytes.Repeat([]byte{'a'}, n))
	})
	for _, p := range []string{"/length", "/chunked"} {
		body, err := c.Feed(t.Context(), fmt.Sprintf("%s%s?n=%d", base, p, MaxFeed))
		if err != nil || len(body) != MaxFeed {
			t.Error(p, len(body), err)
		}
		wantErr(t, c, fmt.Sprintf("%s%s?n=%d", base, p, MaxFeed+1), ErrTooLarge)
	}
}

func TestPackedAnswer(t *testing.T) {
	// A few bytes of gzip that would unpack to far more than the limit. It was
	// not asked for, so it is not opened.
	// Packed before the request: on a busy Mac the packing alone took longer than the client waits.
	packed := bomb(64 << 20)
	c, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(packed)
	})
	wantErr(t, c, base+"/a", ErrOther)
}

func TestStatusAndHeaders(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			w.Header().Set("X-Big", strings.Repeat("a", 2*maxHeaders))
			return
		}
		code, _ := strconv.Atoi(r.URL.Path[1:])
		w.WriteHeader(code)
	})
	for _, p := range []string{"/404", "/500", "/204", "/302"} {
		wantErr(t, c, base+p, ErrStatus)
	}
	wantErr(t, c, base+"/big", ErrOther)
}

func TestSlow(t *testing.T) {
	stop := make(chan struct{})
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/body" {
			io.WriteString(w, "<rss>")
			w.(http.Flusher).Flush()
		}
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(stop) })
	c.timeout = 300 * time.Millisecond
	wantErr(t, c, base+"/head", ErrTimedOut)
	wantErr(t, c, base+"/body", ErrTimedOut)

	c.timeout = 10 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := c.Feed(ctx, base+"/body"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// What the server gets, byte for byte.
func TestRequestInFull(t *testing.T) {
	c, s := newTest(t, ok)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: s.tls.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var b []byte
		one := make([]byte, 4096)
		for !bytes.Contains(b, []byte("\r\n\r\n")) {
			n, err := conn.Read(one)
			b = append(b, one[:n]...)
			if err != nil {
				break
			}
		}
		io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		got <- string(b)
	}()
	c.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, l.Addr().String())
	}
	if _, err := c.Feed(t.Context(), base+"/appcast.xml?v=1#part"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(<-got, "\r\n\r\n"), "\r\n")
	want := []string{"GET /appcast.xml?v=1 HTTP/1.1", "Host: " + host, "User-Agent: Preen", "Connection: close"}
	if !slices.Equal(lines, want) {
		t.Errorf("sent %q, want %q", lines, want)
	}
}

// A redirect sends the next server no cookie, no Referer and nothing else.
func TestRedirectCarriesNothing(t *testing.T) {
	var mu sync.Mutex
	var seen []http.Header
	c, s := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		if r.URL.Path == "/a" {
			http.SetCookie(w, &http.Cookie{Name: "id", Value: "1"})
			http.Redirect(w, r, "https://second.example.com/b", http.StatusFound)
		}
	})
	s.names["second.example.com"] = []string{publicIP}
	if _, err := c.Feed(t.Context(), base+"/a?key=secret"); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		t.Fatal(seen)
	}
	for name := range seen[1] {
		if name != "User-Agent" && name != "Connection" {
			t.Error("the second request has", name, seen[1][name])
		}
	}
}

func TestErrorsHoldNoAddress(t *testing.T) {
	c, _ := newTest(t, ok)
	for _, a := range []string{"https://none.test/a?key=secret", base + ":bad/?key=secret", "http://" + host + "/?key=secret"} {
		_, err := c.Feed(t.Context(), a)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Error(a, err)
		}
	}
}

// lateClose closes only after the server's last words were read, as happens
// when the socket closes a moment after the goodbye of TLS.
type lateClose struct {
	net.Conn
	closing       atomic.Bool
	read          chan struct{}
	seen, waiting sync.Once
}

func (c *lateClose) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.closing.Load() {
		c.seen.Do(func() { close(c.read) })
	}
	return n, err
}

func (c *lateClose) Close() error {
	c.closing.Store(true)
	c.waiting.Do(func() {
		select {
		case <-c.read:
		case <-time.After(time.Minute):
		}
	})
	return c.Conn.Close()
}

// endedTest is a client whose server finishes its answer when it sees that
// the request was ended.
func endedTest(t *testing.T, start string) *Client {
	t.Helper()
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, start)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	dial := c.dial
	c.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &lateClose{Conn: conn, read: make(chan struct{})}, nil
	}
	return c
}

func cancelSoon(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	t.Cleanup(func() {
		timer.Stop()
		cancel()
	})
	return ctx
}

func TestEndedFeedIsNotComplete(t *testing.T) {
	t.Run("time limit", func(t *testing.T) {
		c := endedTest(t, "<rss>")
		c.timeout = 300 * time.Millisecond
		wantErr(t, c, base+"/a", ErrTimedOut)
	})
	t.Run("cancel", func(t *testing.T) {
		c := endedTest(t, "<rss>")
		if _, err := c.Feed(cancelSoon(t), base+"/a"); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

func TestEndedArchiveIsNotWrongLength(t *testing.T) {
	t.Run("silence", func(t *testing.T) {
		c := endedTest(t, "")
		c.idle = 300 * time.Millisecond
		if err := c.Archive(t.Context(), base+"/a", 100, io.Discard, nil); !errors.Is(err, ErrTimedOut) {
			t.Error(err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		c := endedTest(t, "")
		if err := c.Archive(cancelSoon(t), base+"/a", 100, io.Discard, nil); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}
