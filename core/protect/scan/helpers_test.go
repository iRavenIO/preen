package scan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/protect/rules"
)

const testHome = "/Users/tester"

// macho makes a harmless file that starts like a Mach-O program. It is never
// code: only a magic number and text.
func macho(text string) []byte { return []byte("\xcf\xfa\xed\xfe" + text) }

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type fx struct {
	t    *testing.T
	root string
}

func newFx(t *testing.T) *fx {
	t.Helper()
	r, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	x := &fx{t: t, root: r}
	x.dir(testHome)
	return x
}

func (x *fx) disk(p string) string { return filepath.Join(x.root, p) }

func (x *fx) dir(p string) string {
	x.t.Helper()
	if err := os.MkdirAll(x.disk(p), 0o755); err != nil {
		x.t.Fatal(err)
	}
	return x.disk(p)
}

func (x *fx) put(p string, data []byte, mode os.FileMode) {
	x.t.Helper()
	x.dir(filepath.Dir(p))
	if err := os.WriteFile(x.disk(p), data, mode); err != nil {
		x.t.Fatal(err)
	}
	if err := os.Chmod(x.disk(p), mode); err != nil {
		x.t.Fatal(err)
	}
}

func (x *fx) link(p, target string) {
	x.t.Helper()
	x.dir(filepath.Dir(p))
	if err := os.Symlink(target, x.disk(p)); err != nil {
		x.t.Fatal(err)
	}
}

// signs is a fake signer: the first key that ends the path wins.
type signs map[string]Sig

func (m signs) signer() Signer {
	return func(path string, bundle bool) (Sig, error) {
		for k, v := range m {
			if strings.HasSuffix(path, k) {
				return v, nil
			}
		}
		return Sig{Kind: codesig.Unsigned}, nil
	}
}

var (
	valid = Sig{Kind: codesig.DeveloperID, Valid: true, Team: "ABCDE12345"}
	unsig = Sig{Kind: codesig.Unsigned}
)

// topts is what a test hands to a scan: the options and the test hooks.
type topts struct {
	Options
	seams
}

func (x *fx) opts(entries ...rules.PreenEntry) topts {
	if entries == nil {
		entries = []rules.PreenEntry{}
	}
	return topts{
		Options: Options{Home: testHome, Version: "1.0.0"},
		// The race detector makes matching a large file many times slower.
		seams: seams{Root: x.root, PreenEntries: entries, XProtectDir: xpDir(x.t), Budget: 10 * time.Minute,
			Processes: func() ([]Proc, int, error) { return nil, 0, nil },
			Signer:    signs{}.signer(),
			// No test reads the real login items.
			LoginItems: func(context.Context) ([]loginItem, int, error) { return nil, 0, nil }},
	}
}

func (x *fx) scan(o topts) Result {
	x.t.Helper()
	r, err := run(context.Background(), o.Options, o.seams)
	if err != nil {
		x.t.Fatal(err)
	}
	return r
}

func find(r Result, path string) *Finding {
	for i := range r.Findings {
		if r.Findings[i].Path == path {
			return &r.Findings[i]
		}
	}
	return nil
}

func hashRule(id, data string) rules.PreenEntry {
	return rules.PreenEntry{ID: id, Family: "TestFamily", Severity: "malware", Desc: "A harmless test sample.", Hash: sum([]byte(data))}
}

func launchPlist(label, program string, runAtLoad bool) []byte {
	// false makes an item that is switched off, so it has no reason to start.
	run := "<key>Disabled</key><true/>"
	if runAtLoad {
		run = "<key>RunAtLoad</key><true/>"
	}
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` +
		`<key>Label</key><string>` + label + `</string><key>ProgramArguments</key><array><string>` + program + `</string></array>` +
		run + `</dict></plist>`)
}

func bundlePlist(id string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string></dict></plist>`)
}

func nil2() []rules.PreenEntry { return []rules.PreenEntry{} }

// timedPlist is an item that runs on a timer only.
func timedPlist(label, program string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>` +
		`<key>Label</key><string>` + label + `</string><key>ProgramArguments</key><array><string>` + program + `</string></array>` +
		`<key>StartInterval</key><integer>60</integer></dict></plist>`)
}
