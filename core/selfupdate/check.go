package selfupdate

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/plistx"
)

const (
	pkgutil   = "/usr/sbin/pkgutil"
	spctl     = "/usr/sbin/spctl"
	installer = "/usr/sbin/installer"
	launchctl = "/bin/launchctl"

	// BundleID is the identifier of Preen.
	BundleID = "dev.koushamad.preen"

	shortLimit  = 2 * time.Minute
	unpackLimit = 10 * time.Minute
	maxPlist    = 1 << 20
)

// Reason says why a package is refused. It is a word of the protocol.
type Reason string

const (
	ReasonSignature Reason = "signature" // not signed by Preen's developer
	ReasonNotary    Reason = "notary"    // Apple did not check it
	ReasonContent   Reason = "content"   // it holds something else than Preen
	ReasonVersion   Reason = "version"   // it is not newer than the running one
	ReasonPlace     Reason = "place"     // Preen does not run from /Applications
	ReasonKeep      Reason = "keep"      // the present version could not be kept
	ReasonInstall   Reason = "install"   // Apple's installer failed
)

// Refusal is a package that is not installed.
type Refusal struct{ Reason Reason }

func (r *Refusal) Error() string { return "selfupdate: " + string(r.Reason) }

func refuse(r Reason) error { return &Refusal{r} }

// ReasonOf gives the reason of a refusal; false for another error.
func ReasonOf(err error) (Reason, bool) {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Reason, true
	}
	return "", false
}

// Tools are what a check and an install ask the system. The zero value is the
// real system; tests set their own.
type Tools struct {
	// Run runs one program of the system by its one path and gives all it
	// wrote. An error means that it did not end with status 0.
	Run func(ctx context.Context, limit time.Duration, path string, args ...string) (string, error)
	// Team verifies the app with everything in it and gives the team that
	// signed it.
	Team func(ctx context.Context, app string) (string, error)
}

func (t Tools) run(ctx context.Context, limit time.Duration, path string, args ...string) (string, error) {
	if t.Run != nil {
		return t.Run(ctx, limit, path, args...)
	}
	return realRun(ctx, limit, path, args...)
}

func (t Tools) team(ctx context.Context, app string) (string, error) {
	if t.Team != nil {
		return t.Team(ctx, app)
	}
	return realTeam(ctx, app)
}

func realRun(ctx context.Context, limit time.Duration, path string, args ...string) (string, error) {
	b, err := owner.Resolve(catalogue.Tool{ID: "selfupdate", Binaries: []string{path}})
	if err != nil {
		return "", err
	}
	out, err := owner.Run(ctx, b, args, []string{"LANG=C", "LC_ALL=C"}, limit, owner.LogLimit)
	if err != nil {
		return "", err
	}
	text := string(out.Stdout) + "\n" + string(out.Stderr)
	if out.Exit != 0 || out.TimedOut || out.Canceled || out.Signaled {
		return text, errors.New("selfupdate: " + filepath.Base(path) + " failed")
	}
	return text, nil
}

func realTeam(ctx context.Context, app string) (string, error) {
	f, err := codesig.New().VerifyStrict(ctx, app)
	if err != nil {
		return "", err
	}
	if f.Kind != codesig.DeveloperID || !f.Valid {
		return "", errors.New("selfupdate: the app is not signed for distribution")
	}
	return f.Team(), nil
}

var teamForm = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// Check looks at the package pkg, which nobody else may be able to write. dir
// is an empty folder of the caller, where the package is unpacked. It gives
// the version of the app inside, which is newer than current.
//
// Two questions go to macOS: pkgutil says who signed the package, and spctl
// whether Apple notarised it. Then the app inside is verified like any app. A
// package is never run before all three agree.
func Check(ctx context.Context, t Tools, pkg, dir, team, current string) (string, error) {
	if !teamForm.MatchString(team) {
		return "", refuse(ReasonSignature)
	}
	out, err := t.run(ctx, shortLimit, pkgutil, "--check-signature", pkg)
	if err != nil || !signedBy(out, team) {
		return "", cause(ctx, ReasonSignature)
	}
	// The source is asked for by name: with Gatekeeper off spctl accepts
	// everything, but then gives another source.
	out, err = t.run(ctx, unpackLimit, spctl, "--assess", "--type", "install", "--verbose=4", pkg)
	if err != nil || !hasLine(out, "source=Notarized Developer ID") {
		return "", cause(ctx, ReasonNotary)
	}
	into := filepath.Join(dir, "unpacked")
	if _, err := t.run(ctx, unpackLimit, pkgutil, "--expand-full", pkg, into); err != nil {
		return "", cause(ctx, ReasonContent)
	}
	payload := filepath.Join(into, "Preen.pkg", "Payload")
	names, err := os.ReadDir(payload)
	if err != nil || len(names) != 1 || names[0].Name() != "Preen.app" || !names[0].IsDir() {
		return "", refuse(ReasonContent)
	}
	app := filepath.Join(payload, "Preen.app")
	if got, err := t.team(ctx, app); err != nil || got != team {
		return "", cause(ctx, ReasonSignature)
	}
	id, version, err := Info(app)
	if err != nil || id != BundleID {
		return "", refuse(ReasonContent)
	}
	if !Newer(version, current) {
		return "", refuse(ReasonVersion)
	}
	return version, nil
}

// cause is the reason, or the end of ctx when that came first.
func cause(ctx context.Context, r Reason) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return refuse(r)
}

func hasLine(out, want string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}

// signedBy reads the certificate chain that pkgutil lists. The first one
// signed the package: an installer certificate of the team. The team stands
// last in its name, in brackets, where Apple puts it.
func signedBy(out, team string) bool {
	n := 0
	good := false
	for _, l := range strings.Split(out, "\n") {
		name, ok := strings.CutPrefix(strings.TrimSpace(l), "1. ")
		if !ok {
			continue
		}
		n++
		good = strings.HasPrefix(name, "Developer ID Installer: ") && strings.HasSuffix(name, " ("+team+")")
	}
	return n == 1 && good
}

// Info reads the identifier and the version of an app. No link is followed.
func Info(app string) (id, version string, err error) {
	fd, err := unix.Open(filepath.Join(app, "Contents", "Info.plist"), unix.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", "", err
	}
	f := os.NewFile(uintptr(fd), "Info.plist")
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return "", "", errors.New("selfupdate: no Info.plist")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPlist+1))
	if err != nil || len(data) > maxPlist {
		return "", "", errors.New("selfupdate: the Info.plist cannot be read")
	}
	v, err := plistx.Parse(data)
	if err != nil {
		return "", "", err
	}
	m, _ := v.(map[string]any)
	id, _ = m["CFBundleIdentifier"].(string)
	version, _ = m["CFBundleShortVersionString"].(string)
	return id, version, nil
}
