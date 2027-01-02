// Package updates finds newer versions of other apps: which apps
// can be checked, their Sparkle feeds, which version counts, and the download
// and checks of one new app (Prepare). It installs nothing. It asks a server
// only when Check, Prepare or a method of Client is called.
package updates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/scanner"
)

// State is what a check found for one app.
type State string

const (
	StateNewer       State = "newer"
	StateCurrent     State = "current"
	StateNotSecure   State = "not-secure"
	StateFailed      State = "failed"
	StateStore       State = "store"
	StateCannotCheck State = "cannot-check"
	// StateNeedsNewerMacOS: a higher version exists only for a newer macOS.
	StateNeedsNewerMacOS State = "needs-newer-macos"
	// StateNewerInApp: a higher version exists that Preen may not or cannot
	// install.
	StateNewerInApp State = "newer-in-app"
	// StateNotForThisMac: a higher version exists only for another macOS or
	// processor.
	StateNotForThisMac State = "not-for-this-mac"
	// StateOwnUpdater: the feed of an Electron app names a higher version and no
	// archive that Preen can check. The app's own updater installs it.
	StateOwnUpdater State = "own-updater"
)

// feedsAtOnce is how many feeds are asked at the same time.
const feedsAtOnce = 4

// Release is the version a feed offers.
type Release struct {
	Version   string // what a person reads
	Build     string
	Archive   string // HTTPS address, or empty
	Length    int64  // as the feed says, 0 when it does not
	Signature string // EdDSA in base64, or empty
	// SHA512 is the sum of the archive in base64, of an Electron app only. It
	// stands where a Sparkle app has Signature.
	SHA512 string
	// Major says the developer calls it a major upgrade for this app.
	Major bool
}

// Result is one app and what was found.
type Result struct {
	App
	State State
	// Release is set for newer, newer-in-app, needs-newer-macos and
	// not-for-this-mac. Only the one of newer holds an archive to install.
	Release *Release
	// Developer is who signed the installed app, set for newer when it has a
	// valid Developer ID.
	Developer string
}

// List is the answer of a check.
type List struct {
	Apps []Result
	// Cut says there were more apps than MaxApps.
	Cut bool
}

// system is what a check reads from this Mac.
type system struct {
	euid   int
	roots  []apps.Root
	signer scanner.BundleSigner // nil is the real reader
	macOS  string
	arm64  bool
}

// Check lists the apps of the person whose home is home and asks the feeds.
// progress, which may be nil, is told after each feed; it is called by one
// goroutine at a time. An error is a refusal, the end of ctx, or a Mac that
// cannot be read: a feed that fails is a state of its app.
func Check(ctx context.Context, client *Client, home string, progress func(done, total int)) (List, error) {
	if os.Geteuid() == 0 {
		return List{}, ErrRoot
	}
	roots, err := apps.RootsFor(home)
	if err != nil {
		return List{}, fmt.Errorf("updates: %w", err)
	}
	mac, arm, err := thisMac()
	if err != nil {
		return List{}, err
	}
	sys := system{euid: os.Geteuid(), roots: roots, macOS: mac, arm64: arm}
	return check(ctx, client, sys, progress)
}

// thisMac gives the version of macOS and whether the processor is Apple's.
func thisMac() (string, bool, error) {
	mac, err := unix.Sysctl("kern.osproductversion")
	if err != nil || mac == "" {
		return "", false, errors.New("updates: the version of macOS cannot be read")
	}
	// The engine may run translated, so its own build says nothing.
	arm, err := unix.SysctlUint32("hw.optional.arm64")
	return mac, err == nil && arm == 1, nil
}

func check(ctx context.Context, client *Client, sys system, progress func(done, total int)) (List, error) {
	if sys.euid == 0 {
		return List{}, ErrRoot
	}
	found, cut, err := listApps(ctx, sys.roots, sys.signer)
	if err != nil {
		return List{}, err
	}
	list := List{Apps: make([]Result, len(found)), Cut: cut}
	// Each address is asked once, however many apps name it.
	byFeed := map[string][]int{}
	var feeds []string
	for i, a := range found {
		r := &list.Apps[i]
		r.App, r.State = a, StateCannotCheck
		switch {
		case a.Source == SourceStore:
			r.State = StateStore
		case a.Source != SourceSparkle && a.Source != SourceElectron:
		case a.Feed == "":
			r.State = StateFailed
		case strings.HasPrefix(strings.ToLower(a.Feed), "http:"):
			r.State = StateNotSecure
		case a.Source == SourceSparkle && a.Build == "" || a.Source == SourceElectron && a.Version == "":
		default:
			if byFeed[a.Feed] == nil {
				feeds = append(feeds, a.Feed)
			}
			byFeed[a.Feed] = append(byFeed[a.Feed], i)
		}
	}
	mac := threeParts(sys.macOS)
	// A proxy ends the check as a whole, before any name is resolved.
	if len(feeds) > 0 && client.proxied() {
		return List{}, ErrProxy
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		done    int
		proxied atomic.Bool
	)
	next := make(chan string)
	for range min(feedsAtOnce, len(feeds)) {
		wg.Go(func() {
			for feed := range next {
				// One address is read once and understood as each app's own
				// kind of feed.
				body, from, err := client.get(ctx, feed)
				var items []Item
				var feedErr error
				if err == nil {
					items, feedErr = ParseFeed(body, from)
				}
				// One that was set during the check ends it too.
				if errors.Is(err, ErrProxy) {
					proxied.Store(true)
				}
				// Each index belongs to one feed, so to one goroutine.
				for _, i := range byFeed[feed] {
					r := &list.Apps[i]
					switch {
					case errors.Is(err, ErrNotSecure):
						r.State = StateNotSecure
					case err != nil:
						r.State = StateFailed
					case r.Source == SourceElectron:
						v, ok := latestVersion(body)
						switch {
						case !ok:
							r.State = StateFailed
						case Compare(v, r.Version) > 0:
							r.State, r.Release = StateOwnUpdater, &Release{Version: v}
							if rel := electronRelease(body, feed, sys.arm64); rel != nil {
								r.State, r.Release = StateNewer, rel
							}
						default:
							r.State = StateCurrent
						}
					case feedErr != nil:
						r.State = StateFailed
					default:
						r.State, r.Release = choose(items, r.Build, mac, sys.arm64)
					}
				}
				mu.Lock()
				done++
				if progress != nil && ctx.Err() == nil {
					progress(done, len(feeds))
				}
				mu.Unlock()
			}
		})
	}
send:
	for _, f := range feeds {
		select {
		case next <- f:
		case <-ctx.Done():
			break send
		}
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return List{}, err
	}
	if proxied.Load() {
		return List{}, ErrProxy
	}
	if err := developers(ctx, sys.signer, list.Apps); err != nil {
		return List{}, err
	}
	return list, nil
}

// developers names who signed each app that can be updated, from a quick read.
func developers(ctx context.Context, signer scanner.BundleSigner, apps []Result) error {
	signing := &scanner.Signing{Set: signer}
	for i := range apps {
		r := &apps[i]
		if r.State != StateNewer {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := signing.Bundle(r.Path)
		if err == nil && f.Kind == codesig.DeveloperID && f.Valid {
			r.Developer = scanner.ShownText(f.SignedBy, maxName)
		}
	}
	return nil
}

func readFeed(ctx context.Context, client *Client, address string) ([]Item, error) {
	body, from, err := client.get(ctx, address)
	if err != nil {
		return nil, err
	}
	return ParseFeed(body, from)
}

// threeParts writes the version of macOS as Sparkle does, "14.2.0".
func threeParts(v string) string {
	for strings.Count(v, ".") < 2 {
		v += ".0"
	}
	return v
}

// fits says whether this processor can run the item. A requirement that is not
// known is not met. Sparkle cuts the list at commas and spaces and ignores case.
func fits(hardware string, arm64 bool) bool {
	cut := func(r rune) bool { return r == ',' || unicode.IsSpace(r) }
	for _, h := range strings.FieldsFunc(hardware, cut) {
		if !strings.EqualFold(h, "arm64") || !arm64 {
			return false
		}
	}
	return true
}

// informationOnly says whether the developer only wants a page shown to an app
// at the build installed.
func informationOnly(it *Item, installed string) bool {
	if !it.Info {
		return false
	}
	if len(it.InfoVersions) == 0 && len(it.InfoBelow) == 0 {
		return true
	}
	return slices.Contains(it.InfoVersions, installed) ||
		slices.ContainsFunc(it.InfoBelow, func(v string) bool { return Compare(installed, v) < 0 })
}

// choose picks the release that counts for an app at the build installed. An
// app is current only when no item outside channels names a higher version.
func choose(items []Item, installed, mac string, arm64 bool) (State, *Release) {
	// The highest item of each kind among the higher ones.
	var minor, major, inApp, later, notHere *Item
	keep := func(into **Item, it *Item) {
		if *into == nil || Compare(it.Build, (*into).Build) > 0 {
			*into = it
		}
	}
	usable, unnamed := false, false
	for i := range items {
		it := &items[i]
		switch {
		case it.Channel || it.OtherSystem:
			continue
		case it.Build == "":
			unnamed = true
			continue
		}
		usable = true
		if Compare(it.Build, installed) <= 0 {
			continue
		}
		switch {
		case !fits(it.Hardware, arm64) || it.MaxOS != "" && Compare(mac, it.MaxOS) > 0:
			keep(&notHere, it)
		case it.MinOS != "" && Compare(it.MinOS, mac) > 0:
			keep(&later, it)
		case !it.Full || informationOnly(it, installed) || it.MinFrom != "" && Compare(installed, it.MinFrom) < 0:
			keep(&inApp, it)
		case it.MajorFrom != "" && Compare(installed, it.MajorFrom) < 0:
			keep(&major, it)
		default:
			keep(&minor, it)
		}
	}
	switch {
	// An update that is no major upgrade comes first, as in Sparkle.
	case minor != nil:
		return StateNewer, release(minor)
	case major != nil:
		r := release(major)
		r.Major = true
		return StateNewer, r
	case inApp != nil:
		return StateNewerInApp, named(inApp)
	case later != nil:
		return StateNeedsNewerMacOS, named(later)
	case notHere != nil:
		return StateNotForThisMac, named(notHere)
	// A feed with no release to compare with says nothing, and neither does
	// one with an item whose version is unknown: never "up to date".
	case !usable || unnamed:
		return StateFailed, nil
	}
	return StateCurrent, nil
}

// named is the release of an item that is not installed: its versions only.
func named(it *Item) *Release {
	r := release(it)
	r.Archive, r.Signature, r.Length = "", "", 0
	return r
}

func release(it *Item) *Release {
	v := scanner.ShownText(it.Short, maxVersion)
	if v == "" {
		v = scanner.ShownText(it.Build, maxVersion)
	}
	return &Release{Version: v, Build: scanner.ShownText(it.Build, maxVersion), Archive: it.Archive,
		Length: it.Length, Signature: it.Signature}
}
