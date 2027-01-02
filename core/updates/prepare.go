package updates

// Prepare is one update as far as the new app, checked, in a work folder
// It does not quit,
// replace or touch the installed app. The archive and everything in it are a
// stranger's: nothing looks into the archive before its signature is checked
// with the key of the installed app.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/scanner"
)

// Reason says why an update was not prepared.
type Reason string

const (
	ReasonNeedsAdmin      Reason = "needs-admin"
	ReasonOtherVolume     Reason = "other-volume"
	ReasonChanged         Reason = "changed"
	ReasonNotSigned       Reason = "not-signed"
	ReasonNoKey           Reason = "no-key"
	ReasonNoArchive       Reason = "no-archive"
	ReasonKind            Reason = "kind"
	ReasonNoSpace         Reason = "no-space"
	ReasonDownload        Reason = "download"
	ReasonNotSecure       Reason = "not-secure"
	ReasonSignature       Reason = "signature"
	ReasonUnpack          Reason = "unpack"
	ReasonLicence         Reason = "licence"
	ReasonInstaller       Reason = "installer"
	ReasonNotFound        Reason = "not-found"
	ReasonUnsafeContent   Reason = "unsafe-content"
	ReasonTeam            Reason = "team"
	ReasonGatekeeper      Reason = "gatekeeper"
	ReasonVersion         Reason = "version"
	ReasonNeedsNewerMacOS Reason = "needs-newer-macos"
	ReasonProcessor       Reason = "processor"
	ReasonCancelled       Reason = "cancelled"
	ReasonFailed          Reason = "failed"
	// ReasonBroken: the installed app has a signature that no longer fits.
	ReasonBroken Reason = "broken"
	// ReasonWrongFile: the server did not give the file the feed names.
	ReasonWrongFile Reason = "wrong-file"
	ReasonLocked    Reason = "locked"
	ReasonProxy     Reason = "proxy"
)

// The flags of a file that nothing may change or move (sys/stat.h).
const immutable = 0x00000002 | 0x00020000 // UF_IMMUTABLE, SF_IMMUTABLE

// Error is the only error Prepare gives. It holds no path and no address.
type Error struct{ Reason Reason }

func (e *Error) Error() string { return "updates: not prepared: " + string(e.Reason) }

// Is makes a cancelled preparation the same as a cancelled context.
func (e *Error) Is(target error) bool {
	return e.Reason == ReasonCancelled && target == context.Canceled
}

func refuse(r Reason) error { return &Error{Reason: r} }

// signed is what a signature check gives.
type signed struct {
	facts codesig.Facts
	team  string
}

// facts are what Prepare reads from this Mac.
type facts struct {
	euid  int
	uid   uint32
	roots []apps.Root
	macOS string
	arm64 bool
	// free gives the free bytes of the volume of fd.
	free func(fd int) (uint64, error)
	// volume gives the volume of the folder at path with the device dev.
	volume     func(path string, dev uint64) uint64
	maxEntries int
}

// Deps is what Prepare works with. NewDeps gives the real ones; only a test
// makes others.
type Deps struct {
	client *Client
	verify func(ctx context.Context, path string) (signed, error)
	run    toolRun
	sys    facts
	home   string
	// stage is told where Prepare is, so that a test can act in between. It is
	// nil outside tests.
	stage func(name, path string)
}

var strict = codesig.New()

const maxEntries = 1_000_000

// NewDeps gives the real dependencies for the person whose home is home.
func NewDeps(home string) (Deps, error) {
	if os.Geteuid() == 0 {
		return Deps{}, ErrRoot
	}
	roots, err := apps.RootsFor(home)
	if err != nil {
		return Deps{}, refuse(ReasonFailed)
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return Deps{}, refuse(ReasonFailed)
	}
	mac, arm, err := thisMac()
	if err != nil {
		return Deps{}, refuse(ReasonFailed)
	}
	return Deps{
		client: New(),
		verify: func(ctx context.Context, path string) (signed, error) {
			f, err := strict.VerifyStrict(ctx, path)
			return signed{facts: f, team: f.Team()}, err
		},
		run:  runTool,
		home: resolved,
		sys: facts{euid: os.Geteuid(), uid: uint32(os.Getuid()), roots: roots, macOS: mac, arm64: arm,
			free: freeBytes, volume: func(_ string, dev uint64) uint64 { return dev }, maxEntries: maxEntries},
	}, nil
}

func freeBytes(fd int) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Fstatfs(fd, &s); err != nil {
		return 0, err
	}
	return s.Bavail * uint64(s.Bsize), nil
}

// Identity names one folder on disk.
type Identity struct{ Dev, Ino uint64 }

// Prepared is a new app that passed every check. Close removes it.
type Prepared struct {
	// Path is the new app, in the work folder.
	Path      string
	New       Identity
	Installed Identity
	// InstalledPath is where the installed app is, with its id and the name of
	// its folder.
	InstalledPath, BundleID, Name string

	installedTeam, newTeam string

	NewSigning       codesig.Facts
	InstalledSigning codesig.Facts

	NewVersion, NewBuild             string
	InstalledVersion, InstalledBuild string

	// NoKey says that the new app has no update key: Preen cannot update it the
	// next time.
	NoKey bool

	work *workDir
	run  toolRun
}

// Close removes the work folder. It is safe to call twice.
func (p *Prepared) Close() error {
	if p == nil || p.work == nil {
		return nil
	}
	return p.work.remove(p.run)
}

// Usable says whether the work folder of a kept update is still the one held.
func (p *Prepared) Usable() bool {
	return p != nil && p.work != nil && p.work.fd >= 0 && p.work.still()
}

// preparation is one run of Prepare.
type preparation struct {
	d    Deps
	app  App
	rel  Release
	work *workDir

	installed  signed
	identity   Identity
	intelOnly  bool // the installed app has no part for Apple silicon
	key        []byte
	archive    string // name in the work folder
	downloaded *os.File
	checked    unix.Stat_t // the archive as its signature was checked
	signature  []byte
	sum        []byte // SHA-512 of the archive, of an Electron app
	newPath    string
}

// Prepare downloads the release of app and checks it. progress, which may be
// nil, is told how much of the archive is there. Every error is an *Error, and
// after it nothing is left behind.
func Prepare(ctx context.Context, d Deps, app App, rel Release, progress func(done, total int64)) (*Prepared, error) {
	p := &preparation{d: d, app: app, rel: rel}
	out, err := p.all(ctx, progress)
	if p.downloaded != nil {
		p.downloaded.Close()
	}
	if err == nil && ctx.Err() != nil {
		err = refuse(ReasonCancelled)
	}
	if err != nil {
		if p.work != nil {
			// A folder that cannot be removed now is taken by Sweep.
			_ = p.work.remove(d.run)
		}
		if ctx.Err() != nil {
			return nil, refuse(ReasonCancelled)
		}
		var e *Error
		if !errors.As(err, &e) {
			return nil, refuse(ReasonFailed)
		}
		return nil, err
	}
	return out, nil
}

func (p *preparation) at(name, path string) {
	if p.d.stage != nil {
		p.d.stage(name, path)
	}
}

func (p *preparation) all(ctx context.Context, progress func(done, total int64)) (*Prepared, error) {
	steps := []struct {
		name string
		do   func() error
	}{
		{"installed", func() error { return p.checkInstalled(ctx) }},
		{"folder", p.makeWork},
		{"download", func() error { return p.download(ctx, progress) }},
		{"signature", p.checkSignature},
		{"unpack", func() error { return p.unpack(ctx) }},
	}
	for _, s := range steps {
		if ctx.Err() != nil {
			return nil, refuse(ReasonCancelled)
		}
		p.at(s.name, p.workPath())
		if err := s.do(); err != nil {
			return nil, err
		}
	}
	return p.checkNew(ctx)
}

func (p *preparation) workPath() string {
	if p.work == nil {
		return ""
	}
	return p.work.path
}

// listed says whether path is an app where listApps looks: in /Applications,
// one folder below it, or in ~/Applications.
func listed(roots []apps.Root, path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !isAppName(filepath.Base(path)) {
		return false
	}
	for _, r := range roots {
		depth := 0
		switch r.Name {
		case apps.RootApplications:
			depth = 2
		case apps.RootHomeApplications:
			depth = 1
		}
		rel, err := filepath.Rel(r.Path, path)
		if depth == 0 || err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			continue
		}
		parts := strings.Split(rel, "/")
		// The folder between is no app: nothing inside an app is updated.
		if len(parts) <= depth && (len(parts) == 1 || !isAppName(parts[0])) {
			return true
		}
	}
	return false
}

func isAppName(n string) bool { return len(n) > 4 && strings.EqualFold(n[len(n)-4:], ".app") }

// openApp opens the app at path with no link followed.
func openApp(path string) (*fsx.Dir, Identity, unix.Stat_t, error) {
	d, err := fsx.OpenRoot(path)
	if err != nil {
		return nil, Identity{}, unix.Stat_t{}, err
	}
	id, err := d.Identity()
	if err != nil {
		d.Close()
		return nil, Identity{}, unix.Stat_t{}, err
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil || st.Ino != id.Ino {
		d.Close()
		return nil, Identity{}, unix.Stat_t{}, errTool
	}
	return d, Identity{Dev: id.Dev, Ino: id.Ino}, st, nil
}

// info is what an Info.plist says, as far as an update asks.
type info struct {
	id, version, build, key, executable, minOS string
}

func infoOf(app *fsx.Dir) info {
	contents, err := app.OpenDir("Contents")
	if err != nil {
		return info{}
	}
	defer contents.Close()
	m := readInfo(contents)
	str := func(key string) string {
		s, _ := m[key].(string)
		return strings.TrimSpace(s)
	}
	out := info{
		id:      scanner.ShownText(str("CFBundleIdentifier"), maxID),
		version: scanner.ShownText(str("CFBundleShortVersionString"), maxVersion),
		build:   scanner.ShownText(str("CFBundleVersion"), maxVersion),
		// The name of the program is one name, never a path.
		executable: str("CFBundleExecutable"),
		minOS:      scanner.ShownText(str("LSMinimumSystemVersion"), maxVersion),
	}
	key := str("SUPublicEDKey")
	if b, err := base64.StdEncoding.DecodeString(key); err == nil && len(b) == keyBytes {
		out.key = key
	}
	return out
}

func archiveKind(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	switch path := strings.ToLower(u.Path); {
	case strings.HasSuffix(path, ".zip"):
		return "zip"
	case strings.HasSuffix(path, ".dmg"):
		return "dmg"
	}
	return ""
}

// Step a: the app may be replaced here, and is what the list said.
func (p *preparation) checkInstalled(ctx context.Context) error {
	sys := p.d.sys
	if sys.euid == 0 {
		return refuse(ReasonNeedsAdmin)
	}
	if !listed(sys.roots, p.app.Path) {
		return refuse(ReasonFailed)
	}
	dir, id, st, err := openApp(p.app.Path)
	if err != nil {
		return refuse(ReasonChanged)
	}
	defer dir.Close()
	p.identity = id
	if st.Uid != sys.uid {
		return refuse(ReasonNeedsAdmin)
	}
	// Said here: the change of places would only give "not permitted".
	if st.Flags&immutable != 0 {
		return refuse(ReasonLocked)
	}
	parent, err := unix.Open(filepath.Dir(p.app.Path), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse(ReasonChanged)
	}
	defer unix.Close(parent)
	if err := unix.Faccessat(parent, ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS); err != nil {
		return refuse(ReasonNeedsAdmin)
	}
	base, basePath, err := openBase(p.d.home, sys.uid, false)
	if err != nil {
		return refuse(ReasonFailed)
	}
	defer unix.Close(base)
	var bst unix.Stat_t
	if err := unix.Fstat(base, &bst); err != nil {
		return refuse(ReasonFailed)
	}
	if sys.volume(p.app.Path, id.Dev) != sys.volume(basePath, uint64(uint32(bst.Dev))) {
		return refuse(ReasonOtherVolume)
	}
	now := infoOf(dir)
	// Preen and Apple's apps are never the target, whatever a list said.
	if low := strings.ToLower(now.id); low == preenID || strings.HasPrefix(low, preenID+".") || strings.HasPrefix(low, "com.apple.") {
		return refuse(ReasonFailed)
	}
	if now.id == "" || now.id != p.app.BundleID || now.build != p.app.Build || now.key != p.app.PublicKey {
		return refuse(ReasonChanged)
	}
	p.installed, err = p.d.verify(ctx, p.app.Path)
	switch {
	case errors.Is(err, codesig.ErrChanged):
		return refuse(ReasonChanged)
	case err != nil:
		return refuse(ReasonFailed)
	case p.installed.facts.Kind == codesig.Broken:
		return refuse(ReasonBroken)
	case p.installed.facts.Kind != codesig.DeveloperID || !p.installed.facts.Valid || p.installed.team == "":
		return refuse(ReasonNotSigned)
	}
	if p.app.Source == SourceElectron {
		if now.version != p.app.Version {
			return refuse(ReasonChanged)
		}
		if p.sum, err = base64.StdEncoding.DecodeString(p.rel.SHA512); err != nil || len(p.sum) != sha512.Size {
			return refuse(ReasonNoArchive)
		}
	} else if p.key, err = base64.StdEncoding.DecodeString(now.key); err != nil || len(p.key) != ed25519.PublicKeySize {
		return refuse(ReasonNoKey)
	}
	if p.rel.Archive == "" || p.sum == nil && p.rel.Signature == "" || p.rel.Length < 1 || p.rel.Length > MaxArchive || p.rel.Build == "" {
		return refuse(ReasonNoArchive)
	}
	kind := archiveKind(p.rel.Archive)
	if kind == "" {
		return refuse(ReasonKind)
	}
	p.archive = "archive." + kind
	cpus := programCPUs(dir, now.executable)
	p.intelOnly = cpus.intel && !cpus.arm
	return nil
}

// Step b: the work folder, and room in it.
func (p *preparation) makeWork() error {
	w, err := newWork(p.d.home, p.d.sys.uid)
	if err != nil {
		return refuse(ReasonFailed)
	}
	p.work = w
	free, err := p.d.sys.free(w.fd)
	if err != nil {
		return refuse(ReasonFailed)
	}
	if free/4 < uint64(p.rel.Length) {
		return refuse(ReasonNoSpace)
	}
	return nil
}

// Step c: the archive, in a new file that stays open.
func (p *preparation) download(ctx context.Context, progress func(done, total int64)) error {
	fd, err := unix.Openat(p.work.fd, p.archive, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return refuse(ReasonFailed)
	}
	p.downloaded = os.NewFile(uintptr(fd), p.archive)
	var told func(int64)
	if progress != nil {
		told = func(done int64) { progress(done, p.rel.Length) }
	}
	err = p.d.client.Archive(ctx, p.rel.Archive, p.rel.Length, p.downloaded, told)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return refuse(ReasonNoSpace)
	case errors.Is(err, ErrNotSecure):
		return refuse(ReasonNotSecure)
	case errors.Is(err, ErrProxy):
		return refuse(ReasonProxy)
	// The connection is fine: a second try gets the same answer.
	case errors.Is(err, ErrLength), errors.Is(err, ErrStatus), errors.Is(err, ErrRefused), errors.Is(err, ErrTooLarge):
		return refuse(ReasonWrongFile)
	}
	return refuse(ReasonDownload)
}

// sameFile says whether the name of the archive still leads to the file held,
// with the length it had when its signature was checked.
func (p *preparation) sameFile(was unix.Stat_t) bool {
	var held, named unix.Stat_t
	if unix.Fstat(int(p.downloaded.Fd()), &held) != nil ||
		unix.Fstatat(p.work.fd, p.archive, &named, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return false
	}
	for _, s := range []unix.Stat_t{held, named} {
		if s.Dev != was.Dev || s.Ino != was.Ino || s.Size != was.Size {
			return false
		}
	}
	return p.work.still()
}

// Step d: the EdDSA signature over the whole archive, with the key of the
// installed app. An Electron app has no key: its archive must have the sum of
// the feed, and the checks of the new app decide.
func (p *preparation) checkSignature() error {
	bad := ReasonWrongFile
	if p.sum == nil {
		bad = ReasonSignature
		sig, err := base64.StdEncoding.DecodeString(p.rel.Signature)
		if err != nil || len(sig) != ed25519.SignatureSize {
			return refuse(ReasonSignature)
		}
		p.signature = sig
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(p.downloaded.Fd()), &st); err != nil || st.Size != p.rel.Length {
		return refuse(ReasonChanged)
	}
	good, err := p.verifyArchive(st, "mapped")
	switch {
	case err != nil:
		return err
	case !good:
		return refuse(bad)
	}
	p.checked = st
	return nil
}

// verifyArchive checks the signature over the file held, which has to be what
// st says before and after.
func (p *preparation) verifyArchive(st unix.Stat_t, stage string) (bool, error) {
	data, err := unix.Mmap(int(p.downloaded.Fd()), 0, int(st.Size), unix.PROT_READ, unix.MAP_PRIVATE)
	if err != nil {
		return false, refuse(ReasonFailed)
	}
	defer unix.Munmap(data)
	p.at(stage, p.work.path)
	good, whole := p.verifyMapped(data)
	if !whole || !p.sameFile(st) {
		return false, refuse(ReasonChanged)
	}
	return good, nil
}

// verifyMapped checks the signature. A file that got shorter under the map
// faults at the lost part: that is told as not whole, and ends nothing else.
func (p *preparation) verifyMapped(data []byte) (good, whole bool) {
	old := debug.SetPanicOnFault(true)
	defer func() {
		debug.SetPanicOnFault(old)
		if recover() != nil {
			good, whole = false, false
		}
	}()
	if p.sum != nil {
		got := sha512.Sum512(data)
		return bytes.Equal(got[:], p.sum), true
	}
	return ed25519.Verify(p.key, data, p.signature), true
}

// checkNew is steps g to j: the new app, checked like Gatekeeper does it.
func (p *preparation) checkNew(ctx context.Context) (*Prepared, error) {
	path := p.newPath
	p.at("walk", path)
	dir, id, _, err := openApp(path)
	if err != nil {
		return nil, refuse(ReasonChanged)
	}
	defer dir.Close()
	if err := safeTree(ctx, path, p.d.sys.maxEntries); err != nil {
		return nil, err
	}
	p.at("verify", path)
	new, err := p.d.verify(ctx, path)
	switch {
	case errors.Is(err, codesig.ErrChanged):
		return nil, refuse(ReasonChanged)
	case err != nil:
		return nil, refuse(ReasonFailed)
	// It has a signature, so "not signed" would not be true.
	case new.facts.Kind == codesig.Broken:
		return nil, refuse(ReasonGatekeeper)
	case new.facts.Kind != codesig.DeveloperID || !new.facts.Valid:
		return nil, refuse(ReasonNotSigned)
	case new.team != p.installed.team:
		return nil, refuse(ReasonTeam)
	}
	p.at("gatekeeper", path)
	if _, err := p.d.run(ctx, unpackLimit, spctl, "--assess", "--type", "execute", path); err != nil {
		return nil, refuse(ReasonGatekeeper)
	}
	p.at("version", path)
	now := infoOf(dir)
	if now.id != p.app.BundleID {
		return nil, refuse(ReasonChanged)
	}
	// The feed of an Electron app names the version that people read, no build.
	got, was := now.build, p.app.Build
	if p.sum != nil {
		got, was = now.version, p.app.Version
	}
	if got == "" || got != p.rel.Build || Compare(got, was) <= 0 {
		return nil, refuse(ReasonVersion)
	}
	if now.minOS != "" && Compare(threeParts(now.minOS), threeParts(p.d.sys.macOS)) > 0 {
		return nil, refuse(ReasonNeedsNewerMacOS)
	}
	cpus := programCPUs(dir, now.executable)
	runs := cpus.intel
	if p.d.sys.arm64 {
		runs = cpus.arm || cpus.intel && p.intelOnly
	}
	if !runs {
		return nil, refuse(ReasonProcessor)
	}
	// The work took minutes: both apps must still be the ones that were checked.
	p.at("last", path)
	if again, err := identityAt(path); err != nil || again != id {
		return nil, refuse(ReasonChanged)
	}
	old, again, _, err := openApp(p.app.Path)
	if err != nil {
		return nil, refuse(ReasonChanged)
	}
	defer old.Close()
	if was := infoOf(old); was.version != p.app.Version && p.sum != nil || again != p.identity || was.build != p.app.Build || was.id != p.app.BundleID || was.key != p.app.PublicKey {
		return nil, refuse(ReasonChanged)
	}
	return &Prepared{
		Path: path, New: id, Installed: p.identity,
		InstalledPath: p.app.Path, BundleID: p.app.BundleID, Name: appName(p.app.Path),
		installedTeam: p.installed.team, newTeam: new.team,
		NewSigning: new.facts, InstalledSigning: p.installed.facts,
		NewVersion: now.version, NewBuild: now.build,
		InstalledVersion: p.app.Version, InstalledBuild: p.app.Build,
		NoKey: p.sum == nil && now.key == "",
		work:  p.work, run: p.d.run,
	}, nil
}

// identityAt gives the identity of the app at path, opened again.
func identityAt(path string) (Identity, error) {
	d, id, _, err := openApp(path)
	if err != nil {
		return Identity{}, err
	}
	d.Close()
	return id, nil
}
