package updates

// This is the only file of Preen that opens a connection to a server. The
// guard test of the package keeps it so. The addresses come from files of
// strangers, so every rule is checked here, at the request, at each redirect
// and at the connection.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// Limits of one feed and of one archive.
const (
	MaxFeed     = 2 << 20
	FeedTimeout = 15 * time.Second
	MaxArchive  = 4 << 30
	// ArchiveIdle ends a download in which no byte arrives. It has no limit of
	// time as a whole: a large app on a slow line takes long.
	ArchiveIdle = 30 * time.Second

	maxRedirects = 5
	maxHeaders   = 64 << 10
	maxURL       = 4096
)

// The kinds of failure. No error of a Client holds the address, which may
// carry a key in its query.
var (
	ErrNotSecure = errors.New("updates: the connection is not secure")
	ErrRefused   = errors.New("updates: the address is refused")
	ErrTooLarge  = errors.New("updates: the answer is too large")
	ErrTimedOut  = errors.New("updates: the server took too long")
	ErrStatus    = errors.New("updates: the server answered with an error")
	ErrOther     = errors.New("updates: the request failed")
	ErrRoot      = errors.New("updates: nothing is asked as root")
	ErrLength    = errors.New("updates: the answer does not have the size the feed names")
	// ErrProxy: the Mac uses a proxy, and going around it would show the
	// server an address the person hides.
	ErrProxy = errors.New("updates: this Mac uses a proxy")
	// ErrWrite is wrapped with the error of the writer of an archive.
	ErrWrite = errors.New("updates: the download cannot be written")
)

// DialFunc connects to an address that has already been checked: a literal IP
// and a port.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Client asks servers. It is safe for use by several goroutines. The fields
// are replaced only by tests.
type Client struct {
	// proxied says whether the system's settings name a proxy.
	proxied func() bool
	lookup  func(ctx context.Context, host string) ([]netip.Addr, error)
	local   func() []netip.Prefix
	dial    DialFunc
	roots   *x509.CertPool // nil is the certificates of the system
	timeout time.Duration
	idle    time.Duration // of an archive
}

// New returns the real client.
func New() *Client {
	d := &net.Dialer{Timeout: FeedTimeout}
	return &Client{proxied: systemProxy, lookup: lookupHost, local: localPrefixes, dial: d.DialContext, timeout: FeedTimeout, idle: ArchiveIdle}
}

func lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	found, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(found))
	for _, f := range found {
		a, ok := netip.AddrFromSlice(f.IP)
		if !ok {
			return nil, ErrOther
		}
		out = append(out, a.Unmap().WithZone(f.Zone))
	}
	return out, nil
}

// localPrefixes are the networks this Mac is in. A neighbour with an address
// that looks public, as IPv6 ones do, is still in the local network.
func localPrefixes() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if !ok {
			continue
		}
		bits, size := n.Mask.Size()
		ip = ip.Unmap()
		if ip.Is4() && size == 128 {
			bits -= 96
		}
		// A very wide mask would refuse the whole internet: only the address
		// itself then counts.
		if ip.Is4() && bits < 8 || ip.Is6() && bits < 48 {
			bits = ip.BitLen()
		}
		if p, err := ip.Prefix(bits); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

var (
	// this network, private, carrier-grade NAT, loopback, link-local,
	// protocol and documentation blocks, benchmarks, multicast, reserved
	closed4 = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4")
	// Only global unicast is open for IPv6, without the blocks that tunnel to
	// an IPv4 address or stand for nothing.
	open6   = netip.MustParsePrefix("2000::/3")
	closed6 = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
	nat64   = netip.MustParsePrefix("64:ff9b::/96")
)

// public reports whether a is an address of the internet.
func public(a netip.Addr) bool {
	if !a.IsValid() || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	closed := closed4
	if a.Is6() {
		// A network without IPv4 reaches it through this prefix, so the
		// address inside is what counts.
		if nat64.Contains(a) {
			b := a.As16()
			return public(netip.AddrFrom4([4]byte(b[12:])))
		}
		if !open6.Contains(a) {
			return false
		}
		closed = closed6
	}
	for _, p := range closed {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// connect resolves the name, refuses it when any of its addresses is not one
// of the internet, and connects to exactly a checked address: the name is not
// resolved a second time.
func (c *Client) connect(ctx context.Context, network, address string) (net.Conn, error) {
	// The transport does not end a dial with its request.
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, ErrRefused
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = c.lookup(ctx, host); err != nil || len(ips) == 0 {
		return nil, ErrOther
	}
	local := c.local()
	for _, ip := range ips {
		if !public(ip) {
			return nil, ErrRefused
		}
		for _, p := range local {
			if p.Contains(ip.Unmap()) {
				return nil, ErrRefused
			}
		}
	}
	for _, ip := range ips {
		var conn net.Conn
		conn, err = c.dial(ctx, "tcp", net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}

// allowed checks an address before it is asked. named is the port the address
// of the app names: with 443 it is the only one a redirect may use.
func allowed(u *url.URL, named string) error {
	switch {
	case u.Scheme != "https":
		return ErrNotSecure
	case u.User != nil || u.Hostname() == "":
		return ErrRefused
	}
	if p := u.Port(); p != "" && p != "443" && p != named {
		return ErrRefused
	}
	return nil
}

// Feed reads the feed at address.
func (c *Client) Feed(ctx context.Context, address string) ([]byte, error) {
	body, _, err := c.get(ctx, address)
	return body, err
}

// get is Feed that also says where the answer came from, after redirects.
func (c *Client) get(ctx context.Context, address string) ([]byte, *url.URL, error) {
	call, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	resp, done, err := c.open(ctx, call, address)
	if err != nil {
		return nil, nil, err
	}
	defer done()
	if resp.ContentLength > MaxFeed {
		return nil, nil, ErrTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxFeed+1))
	if err != nil {
		return nil, nil, kind(ctx, call, err)
	}
	// A request that was ended can still read a clean end: closing TLS says
	// goodbye first, and the server may finish its answer before the socket
	// is closed.
	if call.Err() != nil {
		return nil, nil, kind(ctx, call, call.Err())
	}
	if len(body) > MaxFeed {
		return nil, nil, ErrTooLarge
	}
	return body, resp.Request.URL, nil
}

// Archive writes the archive at address, which has exactly size bytes, to w.
// Every rule of Feed holds. progress, which may be nil, is told how many bytes
// were written. On an error w holds a part that must not be used.
func (c *Client) Archive(ctx context.Context, address string, size int64, w io.Writer, progress func(done int64)) error {
	if size < 1 || size > MaxArchive {
		return ErrLength
	}
	call, cancel := context.WithCancel(ctx)
	defer cancel()
	var stopped atomic.Bool
	quiet := time.AfterFunc(c.idle, func() {
		stopped.Store(true)
		cancel()
	})
	defer quiet.Stop()
	// The end by silence looks like a cancel to the transport.
	fail := func(err error) error {
		if ctx.Err() == nil && stopped.Load() {
			return ErrTimedOut
		}
		return err
	}
	resp, done, err := c.open(ctx, call, address)
	if err != nil {
		return fail(err)
	}
	defer done()
	// A short answer to a request that was ended was cut off, see get.
	short := func() error {
		if call.Err() != nil {
			return fail(kind(ctx, call, call.Err()))
		}
		return ErrLength
	}
	if resp.ContentLength >= 0 && resp.ContentLength != size {
		return short()
	}
	buf := make([]byte, 64<<10)
	var got int64
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			quiet.Reset(c.idle)
			// One byte more ends it, and is not written.
			if got+int64(n) > size {
				return ErrLength
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return errors.Join(ErrWrite, werr)
			}
			got += int64(n)
			if progress != nil {
				progress(got)
			}
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		switch {
		case err == io.EOF && got == size:
			return nil
		case err == io.EOF:
			return short()
		case err != nil:
			return fail(kind(ctx, call, err))
		}
	}
}

// open asks for address and checks the answer as far as every answer is
// checked. call ends the request; caller is the context of the person. done
// lets the connection go.
func (c *Client) open(caller, call context.Context, address string) (*http.Response, func(), error) {
	if os.Geteuid() == 0 {
		return nil, nil, ErrRoot
	}
	if len(address) > maxURL {
		return nil, nil, ErrRefused
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, nil, ErrOther
	}
	named := u.Port()
	if err := allowed(u, named); err != nil {
		return nil, nil, err
	}
	// Read before each request: nothing is sent and no name is resolved.
	if c.proxied() {
		return nil, nil, ErrProxy
	}
	// No proxy: it would resolve the name itself, past the check of the
	// address, and could ask for a password.
	tr := &http.Transport{
		Proxy:                  nil,
		DialContext:            c.connect,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.roots},
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxHeaders,
	}
	hc := &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// The client adds it on its own, and it can hold a key.
		req.Header.Del("Referer")
		if len(via) > maxRedirects {
			return ErrOther
		}
		return allowed(req.URL, named)
	}}
	req, err := http.NewRequestWithContext(call, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, ErrOther
	}
	req.Header.Set("User-Agent", "Preen")
	resp, err := hc.Do(req)
	if err != nil {
		tr.CloseIdleConnections()
		return nil, nil, kind(caller, call, err)
	}
	done := func() {
		resp.Body.Close()
		tr.CloseIdleConnections()
	}
	// The answer of a server that saw the request end says nothing, see get.
	if call.Err() != nil {
		done()
		return nil, nil, kind(caller, call, call.Err())
	}
	if resp.StatusCode != http.StatusOK {
		done()
		return nil, nil, fmt.Errorf("%w: status %d", ErrStatus, resp.StatusCode)
	}
	// Nothing packed was asked for, and nothing is unpacked: a small answer
	// cannot grow past the limit.
	if e := resp.Header.Get("Content-Encoding"); e != "" && !strings.EqualFold(e, "identity") {
		done()
		return nil, nil, ErrOther
	}
	return resp, done, nil
}

// kind turns an error of the transport into one of the package.
func kind(caller, call context.Context, err error) error {
	for _, k := range []error{ErrNotSecure, ErrRefused} {
		if errors.Is(err, k) {
			return k
		}
	}
	if cerr := caller.Err(); cerr != nil {
		return cerr
	}
	var ne net.Error
	if call.Err() != nil || errors.As(err, &ne) && ne.Timeout() {
		return ErrTimedOut
	}
	return ErrOther
}
