package act

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// Options say what the person picked. No path is among them: a finding is
// named by its id and the plan takes the path from the scan.
type Options struct {
	// Home is the person's home folder.
	Home string
	// Picks names Suspicious findings to act on (Malware and Adware are
	// picked by default). Keeps names findings to keep.
	Picks, Keeps []string
	// Delete makes the picked findings Delete permanently instead of
	// Quarantine, for this run only.
	Delete bool
	// OnlyPicks says that the caller names every finding to act on: nothing
	// is picked by default. A finding the person unticked stays out.
	OnlyPicks bool
}

const firefoxLine = "Remove it in Firefox's Add-ons page."
const settingsLine = "Turn it off in System Settings, General, Login Items."

var plistInParens = regexp.MustCompile(`\((/[^()\n]*\.plist)\)`)

var (
	usedMu sync.Mutex
	used   = map[string]bool{}
)

// protectedPrefixes are the places macOS seals or guards. A finding there is
// never acted on here.
var protectedPrefixes = []string{"/System", "/usr", "/bin", "/sbin", "/Library/Apple", "/private/var/db", "/cores"}

func sealed(p string) bool {
	for _, d := range protectedPrefixes {
		if hasDirPrefix(p, d) {
			return true
		}
	}
	return false
}

// BuildPlan makes a plan from a scan result.
func BuildPlan(res scan.Result, o Options) (*Plan, error) {
	home, err := filepath.EvalSymlinks(o.Home)
	if err != nil || !filepath.IsAbs(home) {
		return nil, errors.New("The home folder could not be resolved.")
	}
	byID := map[string]scan.Finding{}
	for _, f := range res.Findings {
		byID[f.ID] = f
	}
	picks, keeps := map[string]bool{}, map[string]bool{}
	for _, id := range o.Picks {
		if _, ok := byID[id]; !ok {
			return nil, fmt.Errorf("No finding has the id %s.", id)
		}
		picks[id] = true
	}
	for _, id := range o.Keeps {
		if _, ok := byID[id]; !ok {
			return nil, fmt.Errorf("No finding has the id %s.", id)
		}
		if picks[id] {
			return nil, fmt.Errorf("The finding %s is both picked and kept. Choose one.", id)
		}
		keeps[id] = true
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	t := now()
	p := &Plan{ID: id, Home: home, Created: t, Expires: t.Add(PlanLife), Delete: o.Delete}
	chk, cerr := paths.NewChecker()
	for _, f := range res.Findings {
		switch {
		case keeps[f.ID]:
			p.Items = append(p.Items, keepItem(f))
		case picks[f.ID] || !o.OnlyPicks && (f.Group == scan.GroupMalware || f.Group == scan.GroupAdware):
			choice := Quarantine
			if o.Delete {
				choice = Delete
			}
			it := baseItem(f, choice)
			if cerr != nil {
				refuse(&it, ReasonProtected, "Preen could not read its list of protected places.")
			} else {
				planTarget(&it, f, home, chk)
			}
			p.Items = append(p.Items, it)
		}
	}
	p.Digest = digestOf(p)
	return p, nil
}

func baseItem(f scan.Finding, c Choice) Item {
	it := Item{FindingID: f.ID, Path: f.Path, Family: f.Family, RuleID: f.RuleID, Group: string(f.Group),
		Choice: c, Offers: []Choice{Quarantine, Delete, Keep}, FindingSHA256: f.SHA256, Size: f.Size, Key: f.Key}
	if f.NoFile || f.Path == "" {
		it.Offers = []Choice{Keep}
	}
	return it
}

func refuse(it *Item, r Reason, line string) {
	it.Refused, it.Line = r, line
}

// keepItem plans a Keep. A finding with a file and a hash is kept by hash and
// path. A finding with no file, or a folder with no hash, is kept by its key. A
// file that has no hash (it could not be read) is not kept at all.
func keepItem(f scan.Finding) Item {
	it := baseItem(f, Keep)
	switch {
	case f.SHA256 != "" && f.Path != "" && !f.NoFile:
	case f.NoFile || f.Path == "":
		if f.Key != "" {
			it.FindingSHA256 = ""
		} else {
			refuse(&it, ReasonNoFile, "Preen cannot keep a finding that has no file or key to name. "+firefoxLine)
		}
	default:
		var st unix.Stat_t
		switch {
		case unix.Lstat(f.Path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR:
			refuse(&it, ReasonNoHash, "Preen could not read it, so it cannot be kept by content.")
		case f.Key == "":
			refuse(&it, ReasonNoHash, "It has no hash and no key, so it cannot be kept.")
		default:
			it.FindingSHA256 = ""
		}
	}
	return it
}

func hasDirPrefixFold(p, dir string) bool {
	lp, ld := strings.ToLower(p), strings.ToLower(dir)
	return lp == ld || strings.HasPrefix(lp, ld+"/")
}

// ext names the browser that owns an extension target.
type ext struct{ owner, name string }

// chromiumBrowsers is the list the scan uses (protect/scan/extensions.go):
// the folder of each browser under ~/Library/Application Support, its bundle
// id and its name.
var chromiumBrowsers = []struct {
	rel         []string
	owner, name string
}{
	{[]string{"Google", "Chrome"}, "com.google.Chrome", "Google Chrome"},
	{[]string{"Microsoft Edge"}, "com.microsoft.edgemac", "Microsoft Edge"},
	{[]string{"BraveSoftware", "Brave-Browser"}, "com.brave.Browser", "Brave"},
	{[]string{"Arc", "User Data"}, "company.thebrowser.Browser", "Arc"},
}

// extensionOf recognises the folder of a browser extension: <profile>/Extensions/<id>
// of a Chromium browser, or <profile>/extensions/<id>.xpi of Firefox. Inside the
// protected browser folders it is the only thing Preen may act on; for every
// such target the caller checks that the browser does not run.
func extensionOf(target, home string) *ext {
	support := filepath.Join(home, "Library", "Application Support")
	rest := func(base string) ([]string, bool) {
		if !hasDirPrefixFold(target, base) || len(target) <= len(base) {
			return nil, false
		}
		return strings.Split(target[len(base)+1:], "/"), true
	}
	for _, b := range chromiumBrowsers {
		if parts, ok := rest(filepath.Join(append([]string{support}, b.rel...)...)); ok {
			if len(parts) == 3 && strings.EqualFold(parts[1], "Extensions") && parts[0] != "" && parts[2] != "" && !strings.HasPrefix(parts[2], ".") {
				return &ext{b.owner, b.name}
			}
		}
	}
	if parts, ok := rest(filepath.Join(support, "Firefox")); ok {
		if len(parts) == 4 && strings.EqualFold(parts[0], "Profiles") && strings.EqualFold(parts[2], "extensions") && parts[1] != "" &&
			strings.HasSuffix(strings.ToLower(parts[3]), ".xpi") && len(parts[3]) > 4 && !strings.HasPrefix(parts[3], ".") {
			return &ext{"org.mozilla.firefox", "Firefox"}
		}
	}
	return nil
}

// placeRefusal applies the place rules to a target: the same for a plan and
// for Restore. Nothing is looked at on disk but the protected lists.
func placeRefusal(target, home string, chk *paths.Checker) (Reason, string, *ext) {
	q := quarantineRootOf(home)
	switch {
	case hasDirPrefixFold(target, q) || hasDirPrefixFold(q, target):
		return ReasonProtected, "It is in Preen's own quarantine.", nil
	case sealed(target):
		return ReasonProtected, "It is on the system's sealed volume.", nil
	case !hasDirPrefix(target, home) || target == home:
		return ReasonNeedsHelper, "It is outside your home folder. The helper will handle it.", nil
	}
	x := extensionOf(target, home)
	if v := chk.CheckResolved(target); !v.Allowed {
		if x != nil && (v.Reason == paths.ReasonSubtreeInside) {
			return "", "", x
		}
		return ReasonProtected, "It is in a place Preen never touches.", nil
	}
	return "", "", x
}

// changedLine is said when another file stands where the scan found one, and
// scanChangedLine when the scan itself could not hold on to one version.
const (
	changedLine     = "It changed after the scan, so nothing was planned."
	scanChangedLine = "It changed during the scan, so nothing was planned. Scan again."
)

// asScanned refuses an item that is not what the scan found, for the person
// and for root alike: another file may stand at its path now. flagged is the
// finding's path with its folder resolved.
//
// A finding with a hash names the file the hash was read from. That file must
// still have that content. A finding with no hash (a file that could not be read or
// is too large, a bundle, an extension known by its id) must still be the object
// the scan saw. With neither, nothing says what the scan judged.
//
// What lies inside the target goes into the plan too, so that the run looks at
// it again before the move.
func asScanned(it *Item, f scan.Finding, flagged string) (Reason, string) {
	if f.SHA256 == "" {
		return asSeen(it, f.Seen, flagged)
	}
	hashed := flagged
	if f.HashOf != "" && f.HashOf != f.Path {
		rel, ok := strings.CutPrefix(f.HashOf, f.Path+"/")
		if !ok || filepath.Clean(f.HashOf) != f.HashOf {
			return ReasonChanged, changedLine
		}
		hashed = filepath.Join(flagged, rel)
	}
	if hashed == it.Target {
		// A folder has no hash of its own, so it is never taken for a file.
		if it.SHA256 != f.SHA256 {
			return ReasonChanged, changedLine
		}
		return "", ""
	}
	h, id, r, line := hashInner(hashed)
	if r != "" {
		return r, line
	}
	if h != f.SHA256 {
		return ReasonChanged, changedLine
	}
	it.InnerPath, it.InnerID, it.InnerSHA256 = hashed, id, h
	return "", ""
}

// asSeen compares the object at the finding's path with the one the scan saw.
func asSeen(it *Item, seen scan.Seen, flagged string) (Reason, string) {
	if seen == (scan.Seen{}) {
		return ReasonChanged, scanChangedLine
	}
	id := it.ItemID
	if flagged != it.Target {
		var r Reason
		var line string
		if id, r, line = innerIdent(flagged); r != "" {
			return r, line
		}
	}
	want := Ident{Dev: seen.Dev, Ino: seen.Ino, Type: seen.Type, BirthSec: seen.BirthSec, BirthNsec: seen.BirthNsec,
		Size: seen.Size, MtimeSec: seen.MtimeSec, MtimeNsec: seen.MtimeNsec, UID: id.UID} // the scan notes no owner
	if !sameFile(id, want) {
		return ReasonChanged, changedLine
	}
	if flagged != it.Target {
		it.InnerPath, it.InnerID, it.InnerSHA256 = flagged, id, ""
	}
	return "", ""
}

// hashTarget puts the hash of a file target into the item. A file nobody may
// read passes without one when the scan could not read it either: asScanned then
// holds it to the object the scan saw, so a file mode does not protect malware.
func hashTarget(pfd int, it *Item, f scan.Finding) bool {
	h, err := hashAt(pfd, it.Name, it.ItemID)
	if err != nil {
		return f.SHA256 == "" && errors.Is(err, os.ErrPermission)
	}
	it.SHA256 = h
	return true
}

// browserLine refuses a target of a browser that runs.
func browserLine(x *ext, verb string) (Reason, string) {
	run, err := browserRunning(x.owner)
	switch {
	case err != nil:
		return ReasonBrowserOpen, "Preen could not tell whether " + x.name + " runs. Quit " + x.name + " to " + verb + "."
	case run:
		return ReasonBrowserOpen, "Quit " + x.name + " to " + verb + "."
	}
	return "", ""
}

// planTarget fills in the target, its identity, its processes and its launch
// agent, or refuses the item.
func planTarget(it *Item, f scan.Finding, home string, chk *paths.Checker) {
	if f.NoFile || f.Path == "" {
		refuse(it, ReasonNoFile, firefoxLine)
		return
	}
	if !filepath.IsAbs(f.Path) || filepath.Clean(f.Path) != f.Path || strings.ContainsRune(f.Path, 0) {
		refuse(it, ReasonProtected, "Its path is not one Preen can use safely.")
		return
	}
	rp, err := filepath.EvalSymlinks(filepath.Dir(f.Path))
	if err != nil {
		refuse(it, ReasonChanged, "Its folder is gone.")
		return
	}
	full := filepath.Join(rp, filepath.Base(f.Path))
	target := outermostBundle(full)
	it.Target, it.Parent, it.Name = target, filepath.Dir(target), filepath.Base(target)

	r, line, x := placeRefusal(target, home, chk)
	if r != "" {
		refuse(it, r, line)
		return
	}
	if x != nil {
		it.Browser, it.BrowserName = x.owner, x.name
		if r, line := browserLine(x, "remove it"); r != "" {
			refuse(it, r, line)
			return
		}
	}
	laDir := filepath.Join(home, "Library", "LaunchAgents")
	if it.Choice == Delete && strings.EqualFold(it.Parent, laDir) && strings.HasSuffix(strings.ToLower(it.Name), ".plist") {
		// A startup plist is never deleted permanently.
		it.Choice = Quarantine
		it.Note = "A startup plist is never deleted permanently, so it goes to the quarantine."
	}
	pfd, err := openAbs(it.Parent)
	if err != nil {
		if errors.Is(err, errLink) {
			refuse(it, ReasonLink, "A folder above it is a link, so nothing was followed.")
		} else {
			refuse(it, ReasonChanged, "Its folder cannot be opened.")
		}
		return
	}
	defer unix.Close(pfd)
	pst, err := fstat(pfd)
	if err != nil {
		refuse(it, ReasonChanged, "Its folder cannot be read.")
		return
	}
	st, err := statAt(pfd, it.Name)
	if err != nil {
		refuse(it, ReasonChanged, "It is gone.")
		return
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		refuse(it, ReasonLink, "It is a link, so Preen did not follow it.")
		return
	case unix.S_IFREG, unix.S_IFDIR:
	default:
		refuse(it, ReasonProtected, "It is neither a file nor a folder.")
		return
	}
	me := personUID()
	if st.Uid != me || pst.Uid != me {
		refuse(it, ReasonNeedsHelper, "Another user or root owns it. The helper will handle it.")
		return
	}
	it.ParentID, it.ItemID = identOf(&pst), identOf(&st)
	if it.Choice == Quarantine {
		qdev, ok := nearestDev(quarantineRootOf(home))
		if !ok || !sameVolume(it.ItemID.Dev, qdev) {
			refuse(it, ReasonOtherVolume, "It is on another volume than the quarantine, so it stays.")
			return
		}
	}
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		it.Size = st.Size
		if !hashTarget(pfd, it, f) {
			refuse(it, ReasonChanged, "It could not be read.")
			return
		}
	} else if d, err := fsx.OpenRoot(it.Parent); err == nil {
		if u, err := d.Measure(context.Background(), it.Name, nil); err == nil {
			it.Size = u.Nominal
		}
		d.Close()
	}
	if r, line := asScanned(it, f, full); r != "" {
		refuse(it, r, line)
		return
	}
	if it.Choice == Delete {
		if err := removable(context.Background(), it); err != nil {
			refuse(it, ReasonNotRemovable, notRemovableLine)
			return
		}
	}
	for _, pid := range f.PIDs {
		info, err := lookup(pid, true)
		if err != nil {
			refuse(it, ReasonStopFailed, "A running program of it could not be read.")
			return
		}
		if !info.Exists || info.Zombie {
			continue
		}
		pr := Proc{PID: pid, Start: info.Start, Path: info.Path}
		if r, line := procRefusal(info, pr, f.Path, target); r != "" {
			refuse(it, r, line)
			return
		}
		it.Procs = append(it.Procs, pr)
	}
	planAgent(it, f, home)
}

const notRemovableLine = "Part of it cannot be removed (a locked file or a folder you cannot change), so none of it is deleted."

// removable walks the target the way an uninstall does and fails when any
// part cannot be removed. It changes nothing.
func removable(ctx context.Context, it *Item) error {
	d, err := fsx.OpenRoot(it.Parent)
	if err != nil {
		return err
	}
	defer d.Close()
	want := fsx.Identity{Dev: it.ItemID.Dev, Ino: it.ItemID.Ino, Type: it.ItemID.Type, Birth: time.Unix(it.ItemID.BirthSec, it.ItemID.BirthNsec)}
	_, err = d.CheckRemovable(ctx, it.Name, want, personUID(), paths.ProtectedName)
	return err
}

// outermostBundle gives the outermost app bundle that holds the path, or the
// path itself. A folder is a bundle only when its name ends in .app, the path
// lies under its Contents folder and Contents/Info.plist is a plain file in it.
func outermostBundle(p string) string {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, c := range parts {
		if len(c) > 4 && strings.HasSuffix(strings.ToLower(c), ".app") && i+1 < len(parts) && parts[i+1] == "Contents" {
			b := "/" + strings.Join(parts[:i+1], "/")
			if hasInfoPlist(b) {
				return b
			}
		}
	}
	return p
}

func hasInfoPlist(bundle string) bool {
	fd, err := openAbs(bundle)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	cfd, err := openChild(fd, "Contents")
	if err != nil {
		return false
	}
	defer unix.Close(cfd)
	st, err := statAt(cfd, "Info.plist")
	return err == nil && st.Mode&unix.S_IFMT == unix.S_IFREG
}

// nearestDev gives the device of the folder, or of its nearest folder above
// that exists.
func nearestDev(p string) (uint64, bool) {
	for {
		var st unix.Stat_t
		if unix.Lstat(p, &st) == nil {
			return uint64(uint32(st.Dev)), true
		}
		n := filepath.Dir(p)
		if n == p {
			return 0, false
		}
		p = n
	}
}

// procRefusal says whether a running program may be stopped by this engine.
func procRefusal(info ProcInfo, pr Proc, findingPath, target string) (Reason, string) {
	if info.UID != personUID() {
		return ReasonNeedsHelper, "A program of another user runs it. The helper must stop it."
	}
	if pr.Path == "" {
		return ReasonStopFailed, "The path of a running program could not be read."
	}
	if sealed(pr.Path) {
		return ReasonApple, "Apple's own programs are never stopped."
	}
	if pr.Path != findingPath && !hasDirPrefix(pr.Path, target) {
		return ReasonChanged, "A running program is not the one that was scanned."
	}
	f, err := sigOf(pr.Path)
	if err != nil {
		return ReasonStopFailed, "Preen could not check who signed a running program, so it did not stop it."
	}
	if f.Kind == codesig.Apple {
		return ReasonApple, "Apple's own programs are never stopped."
	}
	return "", ""
}

// planAgent finds the launch agent of the person that starts the finding.
func planAgent(it *Item, f scan.Finding, home string) {
	dir := filepath.Join(home, "Library", "LaunchAgents")
	var agents []string
	add := func(p string) {
		for _, a := range agents {
			if a == p {
				return
			}
		}
		agents = append(agents, p)
	}
	if strings.EqualFold(filepath.Dir(it.Target), dir) && strings.HasSuffix(strings.ToLower(it.Name), ".plist") {
		add(it.Target)
	}
	for _, m := range plistInParens.FindAllStringSubmatch(f.StartedBy, -1) {
		if strings.EqualFold(filepath.Dir(m[1]), dir) && filepath.Clean(m[1]) == m[1] {
			add(m[1])
		}
	}
	covered := 0
	for _, a := range agents {
		if it.Agent != "" {
			break
		}
		afd, err := openAbs(dir)
		if err != nil {
			break
		}
		ast, aerr := statAt(afd, filepath.Base(a))
		pst, perr := fstat(afd)
		unix.Close(afd)
		if aerr != nil || perr != nil {
			continue
		}
		if ast.Mode&unix.S_IFMT != unix.S_IFREG || ast.Uid != personUID() || pst.Uid != personUID() {
			refuse(it, ReasonLink, "A launch agent that starts it is a link or not yours, so Preen left everything in place.")
			return
		}
		it.Agent, it.AgentParent, it.AgentID = a, identOf(&pst), identOf(&ast)
		covered++
	}
	starters := 0
	for _, s := range strings.Split(f.StartedBy, "; ") {
		if strings.TrimSpace(s) != "" {
			starters++
		}
	}
	if starters > covered {
		it.Note = settingsLine
	}
}
