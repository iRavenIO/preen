package updates

// Which apps can be checked. The Info.plist of an app is a
// stranger's file: it is reached through folder handles with no link followed,
// read to a bound and parsed in memory, and what is taken from it is cut and
// cleaned.

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plistx"
	"github.com/iRavenIO/preen/core/scanner"
)

// Source says where the updates of an app come from.
type Source string

const (
	SourceSparkle Source = "sparkle"
	SourceStore   Source = "store"
	// SourceElectron is an app with an app-update.yml and no Sparkle feed.
	SourceElectron Source = "electron"
	SourceNone     Source = "none"
)

// Bounds of the list.
const (
	MaxApps = 500

	maxInfo  = 1 << 20
	maxName  = 200
	maxID    = 255
	preenID  = "dev.koushamad.preen"
	keyBytes = 32
)

// App is one installed app.
type App struct {
	Path     string
	Name     string
	BundleID string
	Version  string // CFBundleShortVersionString
	Build    string // CFBundleVersion, the one that is compared
	// Feed is SUFeedURL of a Sparkle app, empty when it cannot be used.
	Feed string
	// PublicKey is SUPublicEDKey when it is 32 bytes in base64, else empty.
	PublicKey string
	Source    Source
}

type lister struct {
	signing *scanner.Signing
	out     []App
	cut     bool
}

// listApps reads the apps of /Applications, one folder below it, and
// ~/Applications, as far as roots holds them.
func listApps(ctx context.Context, roots []apps.Root, signer scanner.BundleSigner) ([]App, bool, error) {
	l := &lister{signing: &scanner.Signing{Set: signer}}
	for _, r := range roots {
		depth := 0
		switch r.Name {
		case apps.RootApplications:
			depth = 1
		case apps.RootHomeApplications:
		default:
			continue
		}
		d, err := fsx.OpenRoot(r.Path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, false, errors.New("updates: " + r.Name + " cannot be read")
		}
		err = l.folder(ctx, d, r.Path, depth)
		d.Close()
		if err != nil {
			return nil, false, err
		}
	}
	return l.out, l.cut, nil
}

// folder reads the apps in d, and depth folders below it. Only a failure of
// the end of ctx or of listing d is returned.
func (l *lister) folder(ctx context.Context, d *fsx.Dir, path string, depth int) error {
	names, err := d.Names()
	if err != nil {
		return errors.New("updates: a folder of apps cannot be listed")
	}
	for _, n := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, _, err := d.Lstat(n)
		// A link is no app of this folder; a hidden name is not shown.
		if err != nil || id.Type != unix.S_IFDIR || strings.HasPrefix(n, ".") {
			continue
		}
		isApp := len(n) > 4 && strings.EqualFold(n[len(n)-4:], ".app")
		if !isApp && depth == 0 {
			continue
		}
		child, err := d.OpenDir(n)
		if err != nil {
			continue
		}
		if !isApp {
			// A folder that cannot be listed holds nothing to check.
			err = l.folder(ctx, child, filepath.Join(path, n), depth-1)
			child.Close()
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			continue
		}
		a, keep := l.app(child, filepath.Join(path, n), n[:len(n)-4])
		child.Close()
		if !keep {
			continue
		}
		if len(l.out) == MaxApps {
			l.cut = true
			return nil
		}
		l.out = append(l.out, a)
	}
	return nil
}

// app reads one bundle. It reports false for Apple's and for Preen.
func (l *lister) app(d *fsx.Dir, path, folderName string) (App, bool) {
	a := App{Path: path, Name: scanner.ShownText(folderName, maxName), Source: SourceNone}
	contents, err := d.OpenDir("Contents")
	if err != nil {
		return a, true
	}
	defer contents.Close()
	info := readInfo(contents)
	str := func(key string) string {
		s, _ := info[key].(string)
		return strings.TrimSpace(s)
	}
	a.BundleID = scanner.ShownText(str("CFBundleIdentifier"), maxID)
	for _, k := range []string{"CFBundleDisplayName", "CFBundleName"} {
		if s := scanner.ShownText(str(k), maxName); s != "" {
			a.Name = s
			break
		}
	}
	a.Version = scanner.ShownText(str("CFBundleShortVersionString"), maxVersion)
	a.Build = scanner.ShownText(str("CFBundleVersion"), maxVersion)

	low := strings.ToLower(a.BundleID)
	if low == preenID || strings.HasPrefix(low, preenID+".") {
		return a, false
	}
	// The name alone proves nothing, and only an app with Apple's name has
	// its signature read.
	if strings.HasPrefix(low, "com.apple.") {
		facts, err := l.signing.Bundle(path)
		if scanner.IsApples(a.BundleID, facts, err) {
			return a, false
		}
	}

	if id, _, err := contents.Lstat("_MASReceipt"); err == nil && id.Type == unix.S_IFDIR {
		a.Source = SourceStore
		return a, true
	}
	if feed := strings.Trim(str("SUFeedURL"), `"' `); feed != "" {
		a.Source = SourceSparkle
		if len(feed) <= maxURL && !strings.ContainsFunc(feed, unicode.IsControl) {
			a.Feed = feed
		}
		key := str("SUPublicEDKey")
		if b, err := base64.StdEncoding.DecodeString(key); err == nil && len(b) == keyBytes {
			a.PublicKey = key
		}
	} else if feed, ok := readAppUpdate(contents); ok {
		a.Source, a.Feed = SourceElectron, feed
	}
	return a, true
}

// readInfo gives the keys of Info.plist in contents, or nil when there is none
// that can be used: a link, not a file, too large or not a property list.
func readInfo(contents *fsx.Dir) map[string]any {
	f, err := contents.OpenFile("Info.plist")
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxInfo+1))
	if err != nil || len(data) > maxInfo {
		return nil
	}
	v, err := plistx.Parse(data)
	if err != nil {
		return nil
	}
	m, _ := v.(map[string]any)
	return m
}
