//go:build preentest

package updates

import (
	"context"
	"crypto/x509"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/trash"
)

// NewForTest makes a client that trusts the certificates of roots, resolves
// names with lookup and connects with dial, which gets the checked address. It
// exists only in a test build.
func NewForTest(roots *x509.CertPool, lookup func(ctx context.Context, host string) ([]netip.Addr, error), dial DialFunc) *Client {
	c := New()
	c.roots, c.lookup, c.dial = roots, lookup, dial
	c.local = func() []netip.Prefix { return nil }
	// The settings of the Mac that runs the test say nothing.
	c.proxied = func() bool { return false }
	return c
}

// ProxyForTest makes c see a proxy, or none, as proxied says.
func (c *Client) ProxyForTest(proxied func() bool) { c.proxied = proxied }

// NewDepsForTest makes the dependencies of Prepare from stand-ins: the folders
// of apps, the signature check, which also gives the team, and the tool runner.
// It exists only in a test build.
func NewDepsForTest(c *Client, home string, roots []apps.Root,
	check func(ctx context.Context, path string) (codesig.Facts, string, error),
	run func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error)) (Deps, error) {
	// Not NewDeps: it reads the folders of apps of this Mac.
	mac, arm, err := thisMac()
	if err != nil {
		return Deps{}, err
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return Deps{}, err
	}
	d := Deps{client: c, run: run, home: resolved, sys: facts{euid: os.Geteuid(), uid: uint32(os.Getuid()), roots: roots,
		macOS: mac, arm64: arm, free: freeBytes, volume: func(_ string, dev uint64) uint64 { return dev }, maxEntries: maxEntries}}
	d.verify = func(ctx context.Context, path string) (signed, error) {
		f, team, err := check(ctx, path)
		return signed{facts: f, team: team}, err
	}
	return d, nil
}

// NewReplaceDepsForTest makes the dependencies of Replace from stand-ins: the
// quit, the log, the Trash, the opening, the protected apps and the signature
// check. The change of places is the real one. It exists only in a test build.
func NewReplaceDepsForTest(apps AppControl, log memory.Logger, mover trash.Mover,
	open func(ctx context.Context, path, id string) error, protected func(id string) bool,
	check func(ctx context.Context, path string) (codesig.Facts, string, error)) ReplaceDeps {
	r := NewReplaceDeps(apps, log, mover, open, protected)
	r.sig = func(ctx context.Context, path string) (signed, error) {
		f, team, err := check(ctx, path)
		return signed{facts: f, team: team}, err
	}
	r.strict = r.sig
	return r
}
