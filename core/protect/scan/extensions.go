package scan

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plistx"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// Limits of the browser extension scan.
const (
	// MaxExtensionFileBytes is the largest manifest.json or extensions.json
	// that is read.
	MaxExtensionFileBytes = 1 << 20
	// MaxExtensionProfiles is the most profile folders read for one browser.
	MaxExtensionProfiles = 64
	// MaxExtensionsPerProfile is the most extensions read in one profile.
	MaxExtensionsPerProfile = 500
	// MaxExtensionVersions is the most version folders read for one Chrome
	// extension.
	MaxExtensionVersions = 8
	// MaxSafariApps is the most apps looked at for Safari extensions in one
	// applications folder.
	MaxSafariApps = 4000
	// MaxAppexPerApp is the most app extensions read in one app.
	MaxAppexPerApp = 16
	// maxShownName is the longest extension name that is shown.
	maxShownName = 80
	// maxExtensionID is the longest extension id that is used.
	maxExtensionID = 200
)

// chromium is a browser with Chrome's profile layout. rel is its folder under
// ~/Library/Application Support.
type chromium struct {
	name string
	rel  []string
}

var chromiums = []chromium{
	{"Chrome", []string{"Google", "Chrome"}},
	{"Edge", []string{"Microsoft Edge"}},
	{"Brave", []string{"BraveSoftware", "Brave-Browser"}},
	{"Arc", []string{"Arc", "User Data"}},
}

// The extension points of a Safari extension, content blockers included.
var safariPoints = map[string]bool{
	"com.apple.Safari.web-extension":   true,
	"com.apple.Safari.extension":       true,
	"com.apple.Safari.content-blocker": true,
}

// scanExtensions reads the extensions of the person's browsers. Every folder is
// opened from the home with no link followed. An extension is reported only on
// a rule match: it is never Suspicious.
func (s *scanner) scanExtensions() {
	if s.ctx.Err() != nil {
		return
	}
	s.progress("Browser extensions")
	home, err := fsx.OpenRoot(s.disk(s.home))
	if err != nil {
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) {
			s.addNotRead(s.home, why(err))
		}
		return
	}
	defer home.Close()
	supportPath := filepath.Join(s.home, "Library/Application Support")
	if as := s.openIn(home, supportPath, "Library", "Application Support"); as != nil {
		for _, b := range chromiums {
			if s.ctx.Err() != nil {
				break
			}
			s.scanChromium(as, supportPath, b)
		}
		s.scanFirefox(as, supportPath)
		as.Close()
	}
	for _, dir := range []string{"/Applications", filepath.Join(s.home, "Applications")} {
		if s.ctx.Err() != nil {
			return
		}
		s.scanSafari(dir)
	}
}

// openIn opens the folders of names one below the other, from d, with no link
// followed. A folder that is not there gives nil and no word; any other failure
// gives nil and is listed under path. d is left open.
func (s *scanner) openIn(d *fsx.Dir, path string, names ...string) *fsx.Dir {
	cur := d
	for _, n := range names {
		next, err := cur.OpenDir(n)
		if cur != d {
			cur.Close()
		}
		if err != nil {
			if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) || errors.Is(err, fsx.ErrLink) {
				s.addNotRead(path, why(err))
			}
			return nil
		}
		cur = next
	}
	return cur
}

// readSmall reads a file of an extension, at most MaxExtensionFileBytes. A file
// over the cap, or one that cannot be read, is listed and gives false.
func (s *scanner) readSmall(d *fsx.Dir, name, path string) ([]byte, bool) {
	f, err := d.OpenFile(name)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			s.addNotRead(path, why(err))
		}
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxExtensionFileBytes+1))
	if err != nil {
		s.addNotRead(path, "cannot be read")
		return nil, false
	}
	if len(data) > MaxExtensionFileBytes {
		s.addNotRead(path, "larger than 1 MiB, not read")
		return nil, false
	}
	return data, true
}

// chromeID says whether a folder name is a Chrome extension id: 32 letters a
// to p.
func chromeID(n string) bool {
	if len(n) != 32 {
		return false
	}
	for i := 0; i < len(n); i++ {
		if n[i] < 'a' || n[i] > 'p' {
			return false
		}
	}
	return true
}

func chromeProfile(n string) bool {
	return n == "Default" || n == "Guest Profile" || n == "System Profile" || strings.HasPrefix(n, "Profile ")
}

// shownName is the name of an extension for the person. A manifest's name is
// untrusted: it is cut short, and display quotes whatever is not plain text. A
// missing name or a __MSG_ key shows the id.
func shownName(name any, id string) string {
	n, _ := name.(string)
	n = strings.TrimSpace(strings.TrimPrefix(n, "\ufeff"))
	if n == "" || strings.HasPrefix(n, "__MSG_") {
		n = id
	}
	if utf8.RuneCountInString(n) > maxShownName {
		r := []rune(n)
		n = string(r[:maxShownName]) + "..."
	}
	return display(n)
}

func (s *scanner) scanChromium(as *fsx.Dir, supportPath string, b chromium) {
	bpath := filepath.Join(append([]string{supportPath}, b.rel...)...)
	bd := s.openIn(as, bpath, b.rel...)
	if bd == nil {
		return
	}
	defer bd.Close()
	entries, err := bd.List()
	if err != nil {
		s.addNotRead(bpath, why(err))
		return
	}
	profiles := 0
	for _, e := range entries {
		if s.ctx.Err() != nil {
			return
		}
		ppath := filepath.Join(bpath, e.Name)
		switch e.Type {
		case unix.S_IFLNK:
			// A link is listed when its name is a profile's. Any other link
			// in the browser's folder is not a profile that Preen can tell.
			if chromeProfile(e.Name) {
				s.addNotRead(ppath, "a link, not followed")
			}
			continue
		case unix.S_IFDIR:
		default:
			continue
		}
		pd, err := bd.OpenDir(e.Name)
		if err != nil {
			if !errors.Is(err, unix.ENOENT) && chromeProfile(e.Name) {
				s.addNotRead(ppath, why(err))
			}
			continue
		}
		// A profile is any folder that holds an Extensions folder.
		if _, _, err := pd.Lstat("Extensions"); err != nil {
			if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) {
				s.addNotRead(ppath, why(err))
			}
			pd.Close()
			continue
		}
		if profiles++; profiles > MaxExtensionProfiles {
			pd.Close()
			s.addNotRead(bpath, "more than "+itoa(MaxExtensionProfiles)+" profiles, the rest were not read")
			return
		}
		s.chromeProfile(pd, b.name, e.Name, ppath)
		pd.Close()
	}
}

func (s *scanner) chromeProfile(pd *fsx.Dir, browser, profile, ppath string) {
	epath := filepath.Join(ppath, "Extensions")
	ed := s.openIn(pd, epath, "Extensions")
	if ed == nil {
		return
	}
	defer ed.Close()
	entries, err := ed.List()
	if err != nil {
		s.addNotRead(epath, why(err))
		return
	}
	n := 0
	for _, e := range entries {
		if s.ctx.Err() != nil {
			return
		}
		if !chromeID(e.Name) {
			continue
		}
		xpath := filepath.Join(epath, e.Name)
		switch e.Type {
		case unix.S_IFLNK:
			s.addNotRead(xpath, "a link, not followed")
			continue
		case unix.S_IFDIR:
		default:
			continue
		}
		if n++; n > MaxExtensionsPerProfile {
			s.addNotRead(epath, "more than "+itoa(MaxExtensionsPerProfile)+" extensions, the rest were not read")
			return
		}
		s.chromeExtension(ed, browser, profile, xpath, e.Name)
	}
}

// manifestName is the part of a manifest the scan reads.
type manifestName struct {
	Name any `json:"name"`
	// Version is for the list of extensions only.
	Version any `json:"version"`
	Locale  any `json:"default_locale"`
}

func (s *scanner) chromeExtension(ed *fsx.Dir, browser, profile, xpath, id string) {
	s.counts.Extensions++
	xd, err := ed.OpenDir(id)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			s.addNotRead(xpath, why(err))
		}
		return
	}
	defer xd.Close()
	// The id alone can match a name rule, even when no manifest can be read.
	res := s.set.MatchFileResult(rules.Facts{Path: xpath, BundleID: id})
	matches := res.Matches
	incomplete := res.Incomplete
	info := &fileInfo{read: true, seen: seenDir(xd)}
	var name any
	version := ""
	var shown any // the name for the list
	versions, err := xd.List()
	if err != nil {
		s.addNotRead(xpath, why(err))
	}
	seen := 0
	for _, v := range versions {
		if s.ctx.Err() != nil {
			return
		}
		vpath := filepath.Join(xpath, v.Name)
		switch v.Type {
		case unix.S_IFLNK:
			s.addNotRead(vpath, "a link, not followed")
			continue
		case unix.S_IFDIR:
		default:
			continue
		}
		if seen++; seen > MaxExtensionVersions {
			s.addNotRead(xpath, "more than "+itoa(MaxExtensionVersions)+" versions, the rest were not read")
			break
		}
		vd, err := xd.OpenDir(v.Name)
		if err != nil {
			if !errors.Is(err, unix.ENOENT) {
				s.addNotRead(vpath, why(err))
			}
			continue
		}
		data, ok := s.readSmall(vd, "manifest.json", filepath.Join(vpath, "manifest.json"))
		if ok && s.list != nil && shown == nil {
			var m manifestName
			if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &m) == nil && m.Name != nil {
				shown = localName(vd, m.Name, m.Locale)
			}
		}
		vd.Close()
		if !ok {
			continue
		}
		var m manifestName
		if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &m) == nil {
			if name == nil {
				name = m.Name
			}
			version = higherVersion(version, m.Version)
		}
		facts := rules.Facts{Path: xpath, Size: int64(len(data)), SHA256: sha256Of(data), BundleID: id}
		r := s.set.MatchFileResult(facts)
		incomplete = incomplete || r.Incomplete
		matches = unionMatches(matches, r.Matches)
		if info.sha == "" {
			info.size, info.sha = facts.Size, hexOf(facts.SHA256)
			info.hashOf = filepath.Join(vpath, "manifest.json")
		}
	}
	if incomplete {
		s.addIncomplete(xpath)
	}
	info.matches = matches
	s.listed(xpath, Listed{Browser: browser, Profile: profile, ID: id, Name: shownName(shown, id), Version: version}, matches)
	s.addExtension(xpath, xpath, id, browser+" extension ("+display(profile)+"): "+shownName(name, id), info)
}

// unionMatches adds the matches of b that a does not hold.
func unionMatches(a, b []rules.Match) []rules.Match {
	for _, m := range b {
		dup := false
		for _, o := range a {
			dup = dup || o.RuleID == m.RuleID
		}
		if !dup {
			a = append(a, m)
		}
	}
	return a
}

// addExtension notes an extension that a rule matched. An extension with no
// match is never reported.
//
// key tells the extension apart from every other one. file is the file or
// folder that is really there, or "" when the scan found none (the finding then
// has no file and nothing in it can be moved).
func (s *scanner) addExtension(key, file, id, startedBy string, info *fileInfo) {
	if len(info.matches) == 0 {
		return
	}
	c := s.cands[key]
	if c == nil {
		c = &cand{path: file, noFile: file == ""}
		s.cands[key] = c
	}
	c.info, c.matches, c.bundleID = info, info.matches, id
	c.startedBy = appendOnce(c.startedBy, startedBy)
}

// firefoxAddons is the part of extensions.json the scan reads.
type firefoxAddons struct {
	Addons []struct {
		ID            string `json:"id"`
		Location      string `json:"location"`
		Version       any    `json:"version"`
		DefaultLocale struct {
			Name any `json:"name"`
		} `json:"defaultLocale"`
	} `json:"addons"`
}

func usableID(id string) bool {
	if id == "" || id == "." || id == ".." || strings.HasPrefix(id, ".") || len(id) > maxExtensionID ||
		!utf8.ValidString(id) || strings.Contains(id, "/") {
		return false
	}
	for _, r := range id {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (s *scanner) scanFirefox(as *fsx.Dir, supportPath string) {
	fpath := filepath.Join(supportPath, "Firefox/Profiles")
	fd := s.openIn(as, fpath, "Firefox", "Profiles")
	if fd == nil {
		return
	}
	defer fd.Close()
	entries, err := fd.List()
	if err != nil {
		s.addNotRead(fpath, why(err))
		return
	}
	profiles := 0
	for _, e := range entries {
		if s.ctx.Err() != nil {
			return
		}
		ppath := filepath.Join(fpath, e.Name)
		switch e.Type {
		case unix.S_IFLNK:
			s.addNotRead(ppath, "a link, not followed")
			continue
		case unix.S_IFDIR:
		default:
			continue
		}
		if profiles++; profiles > MaxExtensionProfiles {
			s.addNotRead(fpath, "more than "+itoa(MaxExtensionProfiles)+" profiles, the rest were not read")
			return
		}
		pd, err := fd.OpenDir(e.Name)
		if err != nil {
			if !errors.Is(err, unix.ENOENT) {
				s.addNotRead(ppath, why(err))
			}
			continue
		}
		s.firefoxProfile(pd, e.Name, ppath)
		pd.Close()
	}
}

func (s *scanner) firefoxProfile(pd *fsx.Dir, profile, ppath string) {
	jpath := filepath.Join(ppath, "extensions.json")
	data, ok := s.readSmall(pd, "extensions.json", jpath)
	if !ok {
		return
	}
	var list firefoxAddons
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &list); err != nil {
		s.addNotRead(jpath, "not a valid extensions list")
		return
	}
	var xd *fsx.Dir
	xdTried := false
	defer func() { xd.Close() }()
	for i, a := range list.Addons {
		if s.ctx.Err() != nil {
			return
		}
		if i >= MaxExtensionsPerProfile {
			s.addNotRead(jpath, "more than "+itoa(MaxExtensionsPerProfile)+" extensions, the rest were not read")
			return
		}
		if !usableID(a.ID) {
			s.addNotRead(jpath, "an extension has an id that cannot be used")
			continue
		}
		s.counts.Extensions++
		xdir := filepath.Join(ppath, "extensions")
		if !xdTried {
			xdTried = true
			xd = s.openIn(pd, xdir, "extensions")
		}
		file, info := "", (*fileInfo)(nil)
		if xd != nil {
			file, info = s.firefoxFile(xd, xdir, a.ID)
		}
		if file == "" && !quietLocations[a.Location] {
			s.addNotRead(jpath, "the file of an extension is not in the profile: "+a.ID)
		}
		if info == nil {
			info = &fileInfo{read: true}
		}
		res := s.set.MatchFileResult(rules.Facts{Path: file, BundleID: a.ID})
		info.matches = unionMatches(info.matches, res.Matches)
		if res.Incomplete {
			s.addIncomplete(filepath.Join(ppath, "extensions", a.ID))
		}
		key := file
		if key == "" {
			key = "\x00firefox\x00" + ppath + "\x00" + a.ID
		}
		if !quietLocations[a.Location] {
			s.listed(key, Listed{Browser: "Firefox", Profile: profile, ID: a.ID, Name: shownName(a.DefaultLocale.Name, a.ID),
				Version: higherVersion("", a.Version)}, info.matches)
		}
		s.addExtension(key, file, a.ID, "Firefox extension ("+display(profile)+"): "+shownName(a.DefaultLocale.Name, a.ID), info)
	}
}

// quietLocations are the places of the add-ons that Firefox itself ships: no
// file of them is expected in the profile. Any other place (above all
// app-profile) must have its file there, or the entry is listed.
var quietLocations = map[string]bool{
	"app-system-defaults": true, "app-builtin": true, "app-system-addons": true,
	"app-system-share": true, "app-global": true,
}

// firefoxFile finds what an extension is in the profile, by handle: the .xpi
// that is named like its id, else an unpacked folder of that name. Only a file
// that is really there is returned. The .xpi is hashed, not opened.
func (s *scanner) firefoxFile(xd *fsx.Dir, xdir, id string) (string, *fileInfo) {
	base := id + ".xpi"
	if _, st, err := xd.Lstat(base); err == nil {
		switch uint32(st.Mode) & unix.S_IFMT {
		case unix.S_IFREG:
			p := filepath.Join(xdir, base)
			if info := s.readXPI(xd, base, p, id); info != nil {
				return p, info
			}
			return p, &fileInfo{read: true, seen: SeenOf(&st)} // it could not be read
		case unix.S_IFLNK:
			s.addNotRead(filepath.Join(xdir, base), "a link, not followed")
			return "", nil
		}
	}
	if _, st, err := xd.Lstat(id); err == nil && uint32(st.Mode)&unix.S_IFMT == unix.S_IFDIR {
		return filepath.Join(xdir, id), &fileInfo{read: true, seen: SeenOf(&st)}
	}
	return "", nil
}

// readXPI hashes one .xpi of a profile through the usual file reader. It gives
// nil when the file cannot be read, and then says so.
func (s *scanner) readXPI(xd *fsx.Dir, base, xpath, id string) *fileInfo {
	reason := ""
	var info *fileInfo
	f, err := xd.OpenFile(base)
	if err != nil {
		reason = why(err)
	} else {
		defer f.Close()
		if info = s.readFile(f, xpath, readOpts{installer: true, bundleID: id}); !info.read {
			reason = "cannot be read"
		}
	}
	if reason != "" {
		s.addNotRead(xpath, reason)
		return nil
	}
	return info
}

// scanSafari looks at the app extensions that Safari loads: the .appex folders
// inside the apps of one applications folder.
func (s *scanner) scanSafari(dir string) {
	d, err := fsx.OpenRoot(s.disk(dir))
	if err != nil {
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) {
			s.addNotRead(dir, why(err))
		}
		return
	}
	defer d.Close()
	entries, err := d.List()
	if err != nil {
		s.addNotRead(dir, why(err))
		return
	}
	apps := 0
	for _, e := range entries {
		if s.ctx.Err() != nil {
			return
		}
		if e.Type != unix.S_IFDIR || !strings.HasSuffix(strings.ToLower(e.Name), ".app") {
			continue
		}
		if apps++; apps > MaxSafariApps {
			s.addNotRead(dir, "more than "+itoa(MaxSafariApps)+" apps, the rest were not looked at for Safari extensions")
			return
		}
		s.safariApp(d, dir, e.Name)
	}
}

func (s *scanner) safariApp(d *fsx.Dir, dir, name string) {
	apath := filepath.Join(dir, name)
	ad, err := d.OpenDir(name)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			s.addNotRead(apath, why(err))
		}
		return
	}
	defer ad.Close()
	ppath := filepath.Join(apath, "Contents/PlugIns")
	pd := s.openIn(ad, ppath, "Contents", "PlugIns")
	if pd == nil {
		return
	}
	defer pd.Close()
	entries, err := pd.List()
	if err != nil {
		s.addNotRead(ppath, why(err))
		return
	}
	n := 0
	for _, e := range entries {
		if !strings.HasSuffix(strings.ToLower(e.Name), ".appex") {
			continue
		}
		xpath := filepath.Join(ppath, e.Name)
		switch e.Type {
		case unix.S_IFLNK:
			s.addNotRead(xpath, "a link, not followed")
			continue
		case unix.S_IFDIR:
		default:
			continue
		}
		if n++; n > MaxAppexPerApp {
			s.addNotRead(ppath, "more than "+itoa(MaxAppexPerApp)+" app extensions, the rest were not read")
			return
		}
		s.safariAppex(pd, name, e.Name, xpath)
	}
}

func (s *scanner) safariAppex(pd *fsx.Dir, app, name, xpath string) {
	xd, err := pd.OpenDir(name)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			s.addNotRead(xpath, why(err))
		}
		return
	}
	defer xd.Close()
	cd := s.openIn(xd, xpath, "Contents")
	if cd == nil {
		return
	}
	defer cd.Close()
	ipath := filepath.Join(xpath, "Contents/Info.plist")
	data, ok := s.readSmall(cd, "Info.plist", ipath)
	if !ok {
		return
	}
	v, err := plistx.Parse(data)
	m, _ := v.(map[string]any)
	if err != nil || m == nil {
		s.addNotRead(ipath, "not a valid Info.plist")
		return
	}
	ext, _ := m["NSExtension"].(map[string]any)
	point, _ := ext["NSExtensionPointIdentifier"].(string)
	if !safariPoints[point] {
		return
	}
	id, _ := m["CFBundleIdentifier"].(string)
	exe, _ := m["CFBundleExecutable"].(string)
	s.counts.Extensions++
	named, _ := m["CFBundleDisplayName"].(string)
	if named == "" {
		named, _ = m["CFBundleName"].(string)
	}
	version, _ := m["CFBundleShortVersionString"].(string)
	row := Listed{Browser: "Safari", ID: id, Name: shownName(named, id), Version: version, Path: xpath}
	started := "Safari extension (" + display(app) + ")"
	if !usableID(id) {
		s.addNotRead(xpath, "a Safari extension with no usable bundle id")
		return
	}
	// The bundle id alone can match a name rule, even when the program cannot
	// be read.
	idOnly := func() {
		r := s.set.MatchFileResult(rules.Facts{Path: xpath, BundleID: id})
		if r.Incomplete {
			s.addIncomplete(xpath)
		}
		s.listed(xpath, row, r.Matches)
		s.addExtension(xpath, xpath, id, started, &fileInfo{read: true, matches: r.Matches, seen: seenDir(xd)})
	}
	md, err := cd.OpenDir("MacOS")
	if err != nil {
		s.addNotRead(filepath.Join(xpath, "Contents/MacOS"), "its program could not be read: "+why(err))
		idOnly()
		return
	}
	defer md.Close()
	ppath := filepath.Join(xpath, "Contents/MacOS", exe)
	f, err := md.OpenFile(exe)
	if err != nil {
		s.addNotRead(xpath, "its program "+strconv.Quote(exe)+" could not be read: "+why(err))
		idOnly()
		return
	}
	defer f.Close()
	info := s.readFile(f, ppath, readOpts{force: true, bundleID: id, sigPath: xpath, sigBundle: true})
	if !info.read {
		s.addNotRead(ppath, "cannot be read")
	}
	// The finding is the .appex folder, its hash that of the program. A program
	// that changed while it was read leaves the finding with neither.
	info.hashOf = ppath
	if info.seen != (Seen{}) {
		info.seen = seenDir(xd)
	}
	r := s.set.MatchFileResult(rules.Facts{Path: xpath, BundleID: id})
	info.matches = unionMatches(info.matches, r.Matches)
	s.listed(xpath, row, info.matches)
	if len(info.matches) > 0 {
		// One Path for the extension in every case: the .appex folder.
		s.addExtension(xpath, xpath, id, started, info)
	}
}
