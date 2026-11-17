package startup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/paths"
)

// This file makes the rows of the two system folders, /Library/LaunchDaemons
// and /Library/LaunchAgents, for the root engine (design 5.2). It uses the
// same parse, tie rules, locks and launchd forms as the list of the person.
// Where the list assumes the person (the home folder, the engine's own user
// id, its own app index), the person is an input here. It only reads.

// Person is the person the system rows are made for. The root engine makes it
// from its own checked person, never from a request. Package startup cannot
// import package root, which imports it, so it has this small type of its own.
type Person struct {
	// UID is the person's user id. It names the launchd domain gui/<uid> of an
	// agent of /Library/LaunchAgents, and it is never the engine's own.
	UID uint32
	// Home is the person's home folder as the file system has it: absolute,
	// clean and with its links resolved. The list of installed apps is read
	// from the folders of this home.
	Home string
}

func (p Person) check() error {
	if p.UID == 0 {
		return errors.New("startup: the person is not a user")
	}
	if !filepath.IsAbs(p.Home) || filepath.Clean(p.Home) != p.Home {
		return errors.New("startup: the person's home folder is not a clean absolute path")
	}
	return nil
}

// MaxSystemRows bounds the rows of one reading of the system folders. It is
// the bound the helper's reply has (design 5.2).
const MaxSystemRows = 1000

// maxSystemRows is MaxSystemRows; a test lowers it.
var maxSystemRows = MaxSystemRows

// signBudget is the time the signing step of one reading may take in all. Past
// it, the rows not yet checked get the signature unknown and one note says so.
// It comes on top of the bounds of package codesig (2 seconds per program), so a
// reading takes at most signBudget plus one program's 2 seconds for signing,
// and not the 400 seconds that 200 programs of 2 seconds would allow. A
// variable so that a test can lower it.
var signBudget = 20 * time.Second

// SystemList is what SystemRows gives.
type SystemList struct {
	// Rows are at most MaxSystemRows, in the order of the list of the person,
	// with ids r1, r2 and so on. The ids mean something only to the caller that
	// keeps the reading.
	Rows []Row
	// More counts the rows that were found and are not in Rows because of the
	// bound. It is never silent: Notes then says so.
	More int
	// Notes say in a sentence what could not be read or was left out.
	Notes []string
	// IndexIncomplete says why the list of installed apps is not complete.
	IndexIncomplete []string
}

// signer reads who signed a program. One signer is one reading.
type signer interface {
	Program(path string) (codesig.Facts, error)
}

// SystemRows reads the plists directly in /Library/LaunchDaemons and
// /Library/LaunchAgents and makes a row of each, as the person's list would,
// for a root engine: a plist the person cannot read is read too. A plist that
// is a link is not read. The launchd domain of an agent is gui/<uid> with the
// uid of the person. Each row with a program says who signed it. An error
// means no usable reading: the context ended, the person is not valid, or the
// folders or the list of apps could not be named at all. It changes nothing.
func SystemRows(ctx context.Context, p Person) (SystemList, error) {
	if err := p.check(); err != nil {
		return SystemList{}, err
	}
	if err := ctx.Err(); err != nil {
		return SystemList{}, err
	}
	ix, err := apps.BuildForEveryone(ctx, p.Home)
	if err != nil {
		return SystemList{}, err
	}
	cat, err := catalogue.Default()
	if err != nil {
		return SystemList{}, err
	}
	protected := func(id string) bool { _, ok := cat.ProtectedApp(id); return ok }
	return systemRowsWith(ctx, p, selfIdentity(), ix, protected, newSigner())
}

func systemRowsWith(ctx context.Context, p Person, self selfInfo, ix appView, protected func(string) bool, sg signer) (SystemList, error) {
	if err := p.check(); err != nil {
		return SystemList{}, err
	}
	var out SystemList
	var items []plistItem
	for _, f := range []struct{ logical, src string }{{"/Library/LaunchAgents", srcAllAgents}, {"/Library/LaunchDaemons", srcDaemons}} {
		plain, err := paths.SystemPath(f.logical)
		if err != nil {
			return SystemList{}, err
		}
		fr := readLaunchFolder(plain, f.src)
		items = append(items, fr.Items...)
		if fr.Note != "" {
			out.Notes = append(out.Notes, fr.Note)
		}
	}
	if err := ctx.Err(); err != nil {
		return SystemList{}, err
	}
	a := &asker{ctx: ctx, uid: p.UID, forPerson: true, person: p.UID}
	ld, lines, err := gather(a, items, nil, nil, gatherOpts{PlistsOnly: true})
	if err != nil {
		return SystemList{}, err
	}
	out.Notes = append(out.Notes, lines...)
	rows := buildRows(input{
		Items: items, LD: ld, Index: ix, Protected: protected, ProgramState: programStateOf,
		Resolve: programResolve, FindHelper: findLoginHelper, Self: self, PreenID: apps.PreenID,
	})
	out.IndexIncomplete = append([]string(nil), ix.Incomplete()...)
	if len(rows) > maxSystemRows {
		out.More = len(rows) - maxSystemRows
		rows = rows[:maxSystemRows]
		out.Notes = append(out.Notes, fmt.Sprintf("There are more than %d items in the two system folders, so only the first %d are listed and %d are not.", maxSystemRows, maxSystemRows, out.More))
	}
	skipped, err := signRows(ctx, rows, sg, signBudget)
	if err != nil {
		return SystemList{}, err
	}
	if skipped > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("Checking who signed the programs took longer than %d seconds, so %d programs were not checked and show unknown.", int(signBudget/time.Second), skipped))
	}
	if rows == nil {
		rows = []Row{}
	}
	out.Rows = rows
	return out, nil
}

// maxSignedBy bounds the name of the developer kept in a row, in characters.
const maxSignedBy = 120

// knownSignature says whether k is a kind of signature that a row may carry.
func knownSignature(k codesig.Kind) bool {
	switch k {
	case codesig.Apple, codesig.DeveloperID, codesig.AppStore, codesig.AdHoc, codesig.Unsigned, codesig.Broken, codesig.Unknown:
		return true
	}
	return false
}

// cleanName keeps a developer name that is plain text of bounded length, and
// drops anything else: the name comes from a certificate that anyone can make.
func cleanName(s string) string {
	n := 0
	for _, r := range s {
		switch {
		case r < 0x20, r >= 0x7f && r < 0xa0, r == 0xfffd, r >= 0x200b && r <= 0x200f,
			r == 0x2028, r == 0x2029, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			return ""
		}
		n++
	}
	if n > maxSignedBy {
		return ""
	}
	return strings.TrimSpace(s)
}

// signRows says who signed the program of each row. The program is the one the
// plist names, even for an interpreter job: it is not the script. The path is
// given as it is written: the signer refuses a link, and a link, a busy or
// spent signer, a timeout or any other error makes the signature unknown and
// leaves the row listed. The team id is never read. A row whose program is
// Apple's gains the lock apple, whatever its label.
func signRows(ctx context.Context, rows []Row, sg signer, budget time.Duration) (skipped int, err error) {
	began := time.Now()
	for i := range rows {
		r := &rows[i]
		if r.Program == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return skipped, err
		}
		r.Signature = string(codesig.Unknown)
		if r.ProgramState == ProgramMissing {
			continue
		}
		if time.Since(began) > budget {
			skipped++
			continue
		}
		f, err := sg.Program(r.Program)
		if err != nil || !knownSignature(f.Kind) {
			continue
		}
		r.Signature = string(f.Kind)
		r.SignedBy = cleanName(f.SignedBy)
		if f.Kind == codesig.Apple && !holdsLock(r.Locks, ReasonApple) {
			r.Locks = append([]string{ReasonApple}, r.Locks...)
			r.WhyNot = ReasonApple
		}
	}
	return skipped, nil
}

func holdsLock(locks []string, reason string) bool {
	for _, l := range locks {
		if l == reason {
			return true
		}
	}
	return false
}
