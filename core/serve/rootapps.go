package serve

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// The root uninstall in the relay. The root
// scan of the applications module goes through the same call as every other
// root scan. Its items are not shown as they come: serve first joins each bundle
// to the person's own row of the same app, by its path and identity (device,
// inode, creation time), and only then shows what belongs together.

// applicationsModule is the module whose root items are linked.
const applicationsModule = "applications"

// adminAppBody says on the row of the person's own list that its app goes to the
// root helper: the bundle and Files under /Library with it.
type adminAppBody struct {
	// Files and Bytes count the files under /Library the helper offers with the
	// app; BundleBytes is the bundle's size on disk.
	Files       int      `json:"files"`
	Bytes       int64    `json:"bytes"`
	BundleBytes int64    `json:"bundle_bytes"`
	Stops       []string `json:"stops,omitempty"`
	Signature   string   `json:"signature,omitempty"`
	SignedBy    string   `json:"signed_by,omitempty"`
	// Text is the sentence of the row.
	Text string `json:"text"`
}

// linkedApp is an app whose root bundle was joined to the person's row.
type linkedApp struct {
	personID string // the id of the person's bundle item; also the window's id of the root bundle
	appKey   string
	name     string
	bundleID string
	path     string // the person's item path, which the plan compares
	ident    fsx.Identity
	stops    []string
	bundle   *rootItem // its id is personID
	offered  bool      // the root bundle is offered and not blocked
	parts    []string  // the ids of the root parts that were shown
	// required are the root parts that go with the app and that a plan must take
	// whole: every part tied by the app's id, and not the ones only its name finds.
	required []*rootItem
}

// personApp is a bundle item of the person's own scan.
type personApp struct {
	it   scanner.Item
	body itemBody
	held bool
}

// appLink is what a scan keeps for the link of root apps to the person's rows.
type appLink struct {
	mu     sync.Mutex
	covers bool                  // the root scan covers the applications module
	apps   map[string]*personApp // by logical path
	order  []*personApp
}

// logicalSystemPath turns a path inside the fake system root of a test build into
// the path the system names. In a release build the root is "/" and nothing
// changes.
func logicalSystemPath(p string) string {
	root, err := paths.SystemRoot()
	if err != nil || root == "/" {
		return p
	}
	roots := []string{root}
	if res, err := filepath.EvalSymlinks(root); err == nil && res != root {
		roots = append(roots, res)
	}
	for _, r := range roots {
		if rest, ok := strings.CutPrefix(p, strings.TrimSuffix(r, "/")+"/"); ok {
			return "/" + rest
		}
	}
	return p
}

// personItem is told of every item of the person's own scan. It records the app
// bundles and says whether to hold the item back: while the root scan covers the
// applications module, every bundle row waits until its link is known, because
// the root part may add what the administrator does, take a block away or give
// one.
func (rs *rootScan) personItem(it scanner.Item, body itemBody) (held bool) {
	if rs == nil || !rs.ap.covers || it.Module != applicationsModule || it.Part != catalogue.PartBundle {
		return false
	}
	pa := &personApp{it: it, body: body}
	rs.ap.mu.Lock()
	defer rs.ap.mu.Unlock()
	if rs.ap.apps == nil {
		rs.ap.apps = map[string]*personApp{}
	}
	rs.ap.apps[logicalSystemPath(it.Path)] = pa
	rs.ap.order = append(rs.ap.order, pa)
	pa.held = true
	return true
}

func sameIdentity(it *rootItem, id fsx.Identity) bool {
	return it.ino != 0 && it.dev == id.Dev && it.ino == id.Ino && it.birth.Equal(id.Birth)
}

// flushRootApps ends the hold: it joins the root bundles to the person's rows,
// drops the root leftovers that the person's Launch Services knows, and sends
// what is to be shown (the rows held back, the root parts and leftovers). When the
// root part did not finish (ok is false), the rows go as they were and no root
// item of the module is shown. It returns the notes to add to scan_done.
func (s *server) flushRootApps(ctx context.Context, rs *rootScan, ok bool) []noteBody {
	sess := rs.sess
	sess.mu.Lock()
	pending := sess.pending
	sess.pending = nil
	sess.mu.Unlock()

	rs.ap.mu.Lock()
	held := []*personApp(nil)
	for _, pa := range rs.ap.order {
		if pa.held {
			held = append(held, pa)
		}
	}
	rs.ap.mu.Unlock()

	var notes []noteBody
	// The helper leaves the applications module out of a scan when it cannot read
	// the person's groups: then it sent no group of that module. No app goes the
	// root route in this scan.
	// A scan that did not ask for apps gets no group of apps either, and that says nothing about the groups of the person.
	if ok && containsString(rs.mods, applicationsModule) && s.appsModuleMissing(sess) {
		ok = false
		notes = append(notes, noteBody{Reason: "app-groups", Detail: "The administrator part could not read your groups, so no app is offered to it in this scan. Apps are removed without it."})
	}
	drop := func(it *rootItem) {
		sess.mu.Lock()
		delete(sess.items, it.id)
		sess.mu.Unlock()
	}
	if !ok {
		for _, it := range pending {
			drop(it)
		}
		s.sendHeld(rs, held, nil)
		sess.mu.Lock()
		sess.order = shownOrder(sess)
		sess.mu.Unlock()
		return notes
	}

	var (
		links     = map[string]*linkedApp{} // by logical bundle path
		noRow     int
		disagree  []string
		noLink    int
		leftovers []*rootItem
		parts     []*rootItem
	)
	for _, it := range pending {
		switch {
		case it.isLeftover():
			leftovers = append(leftovers, it)
		case it.isBundle():
			rs.ap.mu.Lock()
			pa := rs.ap.apps[logicalSystemPath(it.path)]
			rs.ap.mu.Unlock()
			switch {
			case pa == nil:
				noRow++
				drop(it)
			case !sameIdentity(it, pa.it.Identity):
				disagree = append(disagree, it.path)
				drop(it)
			default:
				la := &linkedApp{personID: pa.it.ID, appKey: pa.it.AppKey, name: pa.body.AppName, bundleID: pa.it.App, path: pa.it.Path,
					ident: pa.it.Identity, stops: append([]string(nil), it.stops...), bundle: it, offered: it.blocked == ""}
				links[logicalSystemPath(it.path)] = la
				sess.mu.Lock()
				// The root bundle is not a row of its own: it takes the id of the
				// person's row, and the session lists it under its app.
				delete(sess.items, it.id)
				it.id = pa.it.ID
				sess.links[la.personID] = la
				sess.mu.Unlock()
			}
		default:
			parts = append(parts, it)
		}
	}
	sess.mu.Lock()
	sess.order = shownOrder(sess)
	sess.mu.Unlock()

	// The root parts follow their bundle's link.
	shown := []shownRoot{}
	for _, it := range parts {
		la := links[logicalSystemPath(it.appPath)]
		if la == nil {
			noLink++
			drop(it)
			continue
		}
		la.parts = append(la.parts, it.id)
		if it.match != "name" {
			la.required = append(la.required, it)
		}
		shown = append(shown, shownRoot{it: it, appKey: la.appKey})
	}

	// Ruling 15: a root leftover of an id that the person's own Launch Services
	// knows is dropped, never shown and never planned.
	known, unsure := 0, 0
	ids := map[string]int{} // 0 not asked, 1 known, 2 cannot tell, 3 not known
	for _, it := range leftovers {
		id := it.app
		if _, asked := ids[id]; !asked {
			ids[id] = 0
			if ak, can := s.eng.(appKnownEngine); can && id != "" {
				k, err := ak.AppKnown(ctx, id)
				switch {
				case err != nil:
					ids[id] = 2
				case k:
					ids[id] = 1
				default:
					ids[id] = 3
				}
			} else {
				ids[id] = 2
			}
		}
		switch ids[id] {
		case 1:
			known++
			drop(it)
		case 2:
			unsure++
			drop(it)
		default:
			shown = append(shown, shownRoot{it: it})
		}
	}
	sess.mu.Lock()
	sess.order = shownOrder(sess)
	sess.mu.Unlock()

	if noRow > 0 {
		notes = append(notes, noteBody{Reason: "no-app-row", Detail: fmt.Sprintf("%d apps that need an administrator are not in your own list of apps, so they are not shown.", noRow)})
	}
	for _, p := range disagree {
		notes = append(notes, noteBody{Path: p, Reason: "app-identity", Detail: "The administrator's list and your own list disagree about this app (another folder, or it changed), so what only an administrator can remove is not shown under it."})
	}
	if noLink > 0 {
		notes = append(notes, noteBody{Reason: "no-app-link", Detail: fmt.Sprintf("%d files under /Library belong to an app that is not shown, so they are not shown either.", noLink)})
	}
	if known > 0 {
		notes = append(notes, noteBody{Reason: "app-known", Detail: fmt.Sprintf("%d leftovers of removed apps are not shown: macOS still knows the app for your account.", known)})
	}
	if unsure > 0 {
		notes = append(notes, noteBody{Reason: "app-unsure", Detail: fmt.Sprintf("%d leftovers of removed apps are not shown: Preen cannot tell whether macOS still knows the app.", unsure)})
	}

	// The facts of each linked app go to the person's row.
	by := map[string]*personApp{}
	rs.ap.mu.Lock()
	for _, pa := range rs.ap.order {
		by[pa.it.ID] = pa
	}
	rs.ap.mu.Unlock()
	var linkList []*linkedApp
	for _, la := range links {
		linkList = append(linkList, la)
	}
	sort.Slice(linkList, func(i, j int) bool { return linkList[i].personID < linkList[j].personID })
	partOf := map[string]*rootItem{}
	for _, sh := range shown {
		partOf[sh.it.id] = sh.it
	}
	for _, la := range linkList {
		pa := by[la.personID]
		if pa == nil {
			continue
		}
		b := &pa.body
		if !la.offered {
			// What the root scan blocks keeps its block, with the root's sentence.
			if b.Blocked == "" || b.Blocked == scanner.BlockedNeedsAdmin {
				b.Blocked, b.BlockedBy, b.ViaFinder, b.Note, b.NeedsHelper = la.bundle.blocked, la.bundle.raw.BlockedBy, false, "", false
			}
			continue
		}
		files, bytes := 0, int64(0)
		for _, id := range la.parts {
			if it := partOf[id]; it != nil && it.blocked == "" {
				files++
				bytes += it.size
			}
		}
		if b.Blocked == scanner.BlockedNeedsAdmin {
			b.Blocked, b.BlockedBy = "", ""
		}
		// The bundle goes as administrator: not through the Finder, and to the Trash
		// only.
		b.ViaFinder, b.Note, b.NeedsHelper, b.CanDeletePermanently = false, "", false, false
		text := "The app is removed as administrator."
		if files == 1 {
			text = "The app and 1 file are removed as administrator."
		} else if files > 1 {
			text = fmt.Sprintf("The app and %d files are removed as administrator.", files)
		}
		b.Administrator = &adminAppBody{Files: files, Bytes: bytes, BundleBytes: la.bundle.size, Stops: append([]string{}, la.stops...),
			Signature: la.bundle.signature, SignedBy: la.bundle.signedBy, Text: text}
	}
	s.sendHeld(rs, held, shown)
	return notes
}

// appsModuleMissing says that the helper sent groups for this scan and none of them
// belongs to the applications module.
func (s *server) appsModuleMissing(sess *rootSession) bool {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if len(sess.groups) == 0 {
		return false
	}
	cat := s.eng.Catalogue()
	if cat == nil {
		return false
	}
	known := 0
	for _, list := range [][]catalogue.Entry{cat.RootEntries(), cat.TiedRootEntries()} {
		for _, e := range list {
			if e.Module != applicationsModule {
				continue
			}
			known++
			if _, ok := sess.groups[e.Group]; ok {
				return false
			}
		}
	}
	return known > 0
}

// shownOrder is the order of the session's items that are still there.
func shownOrder(sess *rootSession) []string {
	var out []string
	for _, id := range sess.order {
		if _, ok := sess.items[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// shownRoot is a root item that is to be shown, with the key of the person's app
// it belongs to ("" for a leftover).
type shownRoot struct {
	it     *rootItem
	appKey string
}

// sendHeld sends the person's rows that were held back, and the root items that
// are to be shown, as ordinary item events.
func (s *server) sendHeld(rs *rootScan, held []*personApp, shown []shownRoot) {
	for _, pa := range held {
		s.send(itemEvent{Type: "item", RequestID: rs.reqID, Item: pa.body})
		rs.tick(pa.it.SizeOnDisk)
	}
	for _, sh := range shown {
		b := rootItemBody(sh.it, sh.it.raw)
		if sh.appKey != "" {
			b.AppKey = sh.appKey
		}
		s.send(itemEvent{Type: "item", RequestID: rs.reqID, Item: b})
		rs.tick(sh.it.size)
	}
}
