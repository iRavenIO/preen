// Package extensions lists the extensions of apps that macOS knows, from
// pluginkit, and turns one on or off. It runs the system's tool through package
// owner with fixed arguments, never a shell, and never as root. It does not
// check that the tool is a program of the sealed system volume: the caller
// does, before it calls.
package extensions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/scanner"
)

// Pluginkit is the one path of the tool.
const Pluginkit = "/usr/bin/pluginkit"

// The kinds of extensions.
const (
	KindQuickLook = "quick-look"
	KindFinder    = "finder"
	KindShare     = "share"
	KindSafari    = "safari"
)

// What an extension is set to. Default is one the person never chose about:
// what macOS then does is not known.
const (
	StateOn      = "on"
	StateOff     = "off"
	StateDefault = "default"
	StateUnknown = "unknown"
)

// MaxRows is the most extensions one list holds.
const MaxRows = 1000

type point struct {
	id, kind string
	// switchable is false for Safari, which does not follow pluginkit.
	switchable bool
}

var points = []point{
	{"com.apple.quicklook.preview", KindQuickLook, true},
	{"com.apple.quicklook.thumbnail", KindQuickLook, true},
	{"com.apple.FinderSync", KindFinder, true},
	{"com.apple.share-services", KindShare, true},
	{"com.apple.Safari.web-extension", KindSafari, false},
	{"com.apple.Safari.extension", KindSafari, false},
	{"com.apple.Safari.content-blocker", KindSafari, false},
}

// Extension is one identifier at one point. Name, Version, ID and App are
// strangers' words: the caller cuts and cleans them before it shows them.
type Extension struct {
	ID, Point, Kind string
	Name, Version   string
	Developer       string
	// App is the outermost app that holds the extension, or "".
	App       string
	State     string
	CanSwitch bool
}

// Listing is what List read.
type Listing struct {
	Extensions []Extension
	// Skipped is the number of lines of the tool that were not understood.
	Skipped int
	// Failed and Points say how many points could not be read, of how many.
	Failed, Points int
	// Cut says that there were more than MaxRows.
	Cut bool
}

// ErrRefused is wrapped by every refusal before the tool is run.
var ErrRefused = errors.New("extensions: refused")

// callLimit is the longest time of one call. A test shortens it.
var callLimit = 10 * time.Second

// outputLimit is the most one list may be.
const outputLimit = 1 << 20

// euid is replaced by a test.
var euid = os.Geteuid

// run runs the tool, vetted again each time.
func run(ctx context.Context, args ...string) (owner.Output, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "extensions", Binaries: []string{Pluginkit}})
	if err != nil {
		return owner.Output{}, fmt.Errorf("%w: %w", owner.ErrNotStarted, err)
	}
	return owner.Run(ctx, b, args, []string{"LANG=C", "LC_ALL=C"}, callLimit, owner.ListLimit)
}

// read lists one point. A run that was cut or failed gives no entries: half a
// list could show a superseded copy as the current one.
func read(ctx context.Context, p string) ([]entry, int, error) {
	out, err := run(ctx, "-m", "-A", "-v", "-p", p)
	switch {
	case err != nil:
		return nil, 0, err
	case out.Canceled:
		return nil, 0, context.Canceled
	case out.TimedOut:
		return nil, 0, errors.New("extensions: the system tool ran out of time")
	case out.StdoutCut || len(out.Stdout) > outputLimit:
		return nil, 0, errors.New("extensions: the system tool wrote too much")
	case out.Signaled || out.Incomplete || out.Exit != 0:
		return nil, 0, fmt.Errorf("extensions: the system tool failed with status %d", out.Exit)
	}
	entries, skipped := parse(out.Stdout)
	return slices.DeleteFunc(entries, func(e entry) bool { return !present(e) }), skipped, nil
}

// present says whether an entry can be what it says: something is at its path,
// and its Info.plist names no other identifier. One that cannot be read stays.
func present(e entry) bool {
	if _, err := os.Lstat(e.path); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false
	}
	id := bundleInfo(e.path).ID
	return id == "" || id == e.id
}

// List reads every point. signer replaces the real reader of signatures; nil is
// the real one. A point that cannot be read is counted and the others are
// listed. The error is a refusal or the end of ctx.
func List(ctx context.Context, signer scanner.BundleSigner) (Listing, error) {
	l := Listing{Extensions: []Extension{}, Points: len(points)}
	if euid() == 0 {
		return l, fmt.Errorf("%w: extensions are not listed as root", ErrRefused)
	}
	signing := &scanner.Signing{Set: signer}
	for _, p := range points {
		entries, skipped, err := read(ctx, p.id)
		if cerr := ctx.Err(); cerr != nil {
			return l, cerr
		}
		if err != nil {
			l.Failed++
			continue
		}
		l.Skipped += skipped
		for _, e := range current(entries) {
			if cerr := ctx.Err(); cerr != nil {
				return l, cerr
			}
			if len(l.Extensions) == MaxRows {
				l.Cut = true
				break
			}
			if x, ok := describe(p, e, signing); ok {
				l.Extensions = append(l.Extensions, x)
			}
		}
	}
	return l, nil
}

// current gives one entry for each identifier, in the order of the
// identifiers: the one that is not superseded, else the highest version.
func current(entries []entry) []entry {
	best := map[string]entry{}
	for _, e := range entries {
		b, seen := best[e.id]
		old, was := e.tag == '=', b.tag == '='
		if !seen || was && !old || was == old && compareVersions(e.version, b.version) > 0 {
			best[e.id] = e
		}
	}
	out := make([]entry, 0, len(best))
	for _, e := range best {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.id, b.id) })
	return out
}

func state(tag byte) string {
	switch tag {
	case '+':
		return StateOn
	case ' ':
		return StateDefault
	case '-':
		return StateOff
	}
	return StateUnknown
}

// Signature reads who signed the extension at path, and says whether it is
// Apple's, which is not listed: one below /System, or Apple's name with a
// signature that Apple's own carry. The name alone proves nothing.
func Signature(id, path string, signing *scanner.Signing) (codesig.Facts, error, bool) {
	if strings.HasPrefix(path, "/System/") && filepath.Clean(path) == path {
		return codesig.Facts{}, nil, true
	}
	facts, err := signing.Bundle(path)
	return facts, err, scanner.IsApples(id, facts, err)
}

// describe makes the row of an entry. It reports false for one of Apple's.
func describe(p point, e entry, signing *scanner.Signing) (Extension, bool) {
	facts, err, apple := Signature(e.id, e.path, signing)
	if apple {
		return Extension{}, false
	}
	info := bundleInfo(e.path)
	x := Extension{ID: e.id, Point: p.id, Kind: p.kind, Name: info.Name, Version: info.Version,
		Developer: scanner.DeveloperText(facts, err), App: appOf(e.path), State: state(e.tag),
		CanSwitch: p.switchable && ValidID(e.id)}
	// Safari keeps its own state and does not follow pluginkit.
	if p.kind == KindSafari {
		x.State = StateUnknown
	}
	if scanner.ShownText(x.Name, len(x.Name)) == "" {
		x.Name = e.id
	}
	if x.Version == "" && e.version != "(null)" {
		x.Version = e.version
	}
	return x, true
}

func bundleInfo(path string) scanner.BundleInfo {
	d, err := fsx.OpenRoot(filepath.Dir(path))
	if err != nil {
		return scanner.BundleInfo{}
	}
	defer d.Close()
	return scanner.ReadBundleInfo(d, filepath.Base(path))
}

// appOf is the outermost .app in path, or "".
func appOf(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasSuffix(strings.ToLower(p), ".app") {
			return strings.Join(parts[:i+1], "/")
		}
	}
	return ""
}

// ValidID says whether id has the shape of a bundle identifier, the only shape
// that is given to the tool. A leading '-' would be read as an option.
func ValidID(id string) bool {
	if id == "" || len(id) > 255 || id[0] == '-' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Set turns the extension id of a point on or off and reads its state again.
// The state is what was read, never what was asked for: the tool can end with
// status 0 and have changed nothing. An error that wraps ErrRefused or
// owner.ErrNotStarted means that nothing was run. A cancelled ctx runs nothing;
// a change that has started is not stopped.
func Set(ctx context.Context, id, pointID string, on bool) (string, error) {
	i := slices.IndexFunc(points, func(p point) bool { return p.id == pointID })
	switch {
	case euid() == 0:
		return StateUnknown, fmt.Errorf("%w: extensions are not changed as root", ErrRefused)
	case !ValidID(id):
		return StateUnknown, fmt.Errorf("%w: not the shape of an identifier", ErrRefused)
	case i < 0 || !points[i].switchable:
		return StateUnknown, fmt.Errorf("%w: this kind cannot be switched", ErrRefused)
	}
	if err := ctx.Err(); err != nil {
		return StateUnknown, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	verb := "ignore"
	if on {
		verb = "use"
	}
	whole := context.WithoutCancel(ctx)
	out, err := run(whole, "-e", verb, "-i", id)
	if errors.Is(err, owner.ErrNotStarted) {
		return StateUnknown, err
	}
	if err == nil && (out.TimedOut || out.Exit != 0) {
		err = fmt.Errorf("extensions: the change ended with status %d", out.Exit)
	}
	entries, _, rerr := read(whole, pointID)
	if rerr != nil {
		return StateUnknown, rerr
	}
	for _, e := range current(entries) {
		if e.id == id {
			return state(e.tag), err
		}
	}
	return StateUnknown, err
}
