package serve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/extensions"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/scanner"
)

// The extensions of apps and of browsers.
// The list only reads. The one change is to turn an extension of an app on or
// off, for a row of the newest list. No identifier comes from the window, and
// no name goes into a log or the text of an error.

const (
	codeExtensionsAsRoot  = "extensions-as-root"
	codeExtensionsFailed  = "extensions-failed"
	codeUnknownExtension  = "unknown-extension"
	extensionsAsRoot      = "extensions are not listed or changed as root"
	extensionsBusy        = "an extension is being changed"
	extensionsNotSwitched = "this extension cannot be turned on or off here"
)

// The words of the note.
const (
	extensionsNoApps    = "Preen could not read the extensions of apps."
	extensionsSomeApps  = "Some extensions of apps could not be read."
	extensionsNoBrowser = "Preen could not read the extensions of browsers."
	extensionsUnchecked = "Preen could not check every extension against its rules, so one without a mark is not proven clean."
)

const (
	kindBrowser       = "browser"
	maxExtensionText  = 200
	maxExtensionShort = 64
	// The window refuses a longer text in bytes.
	maxExtensionBytes = 480
	maxExtensionPath  = 1000
)

// cutText cleans a stranger's text and cuts it to chars characters and to the
// bytes the window takes, between two characters.
func cutText(s string, chars int) string {
	s = scanner.ShownText(s, chars)
	n := min(len(s), maxExtensionBytes)
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// extensionPick is what is behind the id of a row that can be switched. A row
// that cannot has no identifier.
type extensionPick struct{ id, point string }

type extensionBody struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Developer string `json:"developer"`
	App       string `json:"app"`
	Browser   string `json:"browser"`
	Profile   string `json:"profile"`
	State     string `json:"state"`
	CanSwitch bool   `json:"can_switch"`
	Flag      string `json:"flag"`
}

type extensionsListEvent struct {
	Type       string          `json:"type"`
	RequestID  string          `json:"request_id"`
	Extensions []extensionBody `json:"extensions"`
	Note       string          `json:"note"`
}

type extensionSetDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Item      string `json:"item"`
	State     string `json:"state"`
}

// extensionsRefused answers a request with a field it does not take, or one
// made as root.
func (s *server) extensionsRefused(req request, raw map[string]json.RawMessage, fields ...string) bool {
	for k := range raw {
		if k != "type" && k != "request_id" && !slices.Contains(fields, k) {
			s.sendError(req.RequestID, codeBadRequest, req.Type+" does not take the field "+fmt.Sprintf("%q", k))
			return true
		}
	}
	if s.uid() == 0 {
		s.sendError(req.RequestID, codeExtensionsAsRoot, extensionsAsRoot)
		return true
	}
	return false
}

// extensionsList answers extensions_list. The new list replaces the one before.
func (s *server) extensionsList(req request, raw map[string]json.RawMessage) {
	if s.extensionsRefused(req, raw) {
		return
	}
	id := req.RequestID
	ctx, ok := s.start(id, "extensions_list")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		defer s.finish(id)
		ev, picks, err := s.readExtensions(ctx)
		switch {
		case ctx.Err() != nil:
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.diag("extensions_list: %v", err)
			s.sendError(id, codeExtensionsFailed, "the extensions could not be read")
			return
		}
		ev.Type, ev.RequestID = "extensions_list", id
		s.extMu.Lock()
		s.extLast = picks
		s.extMu.Unlock()
		s.send(ev)
	}()
}

func (s *server) readExtensions(ctx context.Context) (extensionsListEvent, map[string]extensionPick, error) {
	ev := extensionsListEvent{Extensions: []extensionBody{}}
	// Random, so that an id of another session or list is never one of this.
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ev, nil, err
	}
	picks := map[string]extensionPick{}
	var notes []string
	cut := false
	add := func(b extensionBody, p extensionPick) {
		if len(ev.Extensions) == extensions.MaxRows {
			cut = true
			return
		}
		b.ID = fmt.Sprintf("e%s-%d", hex.EncodeToString(nonce[:]), len(ev.Extensions))
		if b.Name = cutText(b.Name, maxExtensionText); b.Name == "" {
			b.Name = "No name"
		}
		b.Version = cutText(b.Version, maxExtensionShort)
		b.Profile = cutText(b.Profile, maxExtensionText)
		b.Developer = cutText(b.Developer, len(b.Developer))
		// A path that had to be changed would name another place.
		if len(b.App) > maxExtensionPath || b.App != scanner.ShownText(b.App, maxExtensionPath) {
			b.App = ""
		}
		if !b.CanSwitch {
			p = extensionPick{}
		}
		picks[b.ID] = p
		ev.Extensions = append(ev.Extensions, b)
	}

	var browsers scan.ExtensionList
	home, err := s.home()
	if err == nil {
		o := scan.Options{Home: home, Version: s.version}
		// An extension the person kept is not flagged again. A list that cannot
		// be read flags more, never less.
		st, kerr := ignore.OpenAt(home)
		var m ignore.Matcher
		if kerr == nil {
			m, kerr = st.Matcher()
		}
		if kerr != nil {
			s.diag("extensions_list: keep list: %v", kerr)
			notes = append(notes, protectKeepUnreadNote)
		} else {
			o.Ignore = m
		}
		browsers, err = s.browserExtensions(ctx, o)
	}
	if ctx.Err() != nil {
		return ev, nil, ctx.Err()
	}
	if err != nil {
		s.diag("extensions_list: browsers: %v", err)
		notes = append(notes, extensionsNoBrowser)
	}
	// Copies of one Safari identifier give one flag, the worst.
	safari := map[string]string{}
	for _, x := range browsers.Extensions {
		if x.Browser == "Safari" && flagRank(x.Flag) > flagRank(safari[x.ID]) {
			safari[x.ID] = x.Flag
		}
	}

	var apps extensions.Listing
	err = extensionsVet(extensions.Pluginkit)
	if err == nil {
		apps, err = extensions.List(ctx, s.extSigner)
	}
	if ctx.Err() != nil {
		return ev, nil, ctx.Err()
	}
	switch {
	case err != nil || apps.Points > 0 && apps.Failed == apps.Points:
		s.diag("extensions_list: apps: %d points failed: %v", apps.Failed, err)
		notes = append(notes, extensionsNoApps)
	case apps.Failed > 0:
		s.diag("extensions_list: apps: %d points failed", apps.Failed)
		notes = append(notes, extensionsSomeApps)
	}
	// Lines that were not understood are extensions that may be missing.
	if apps.Skipped > 0 && !slices.Contains(notes, extensionsSomeApps) && !slices.Contains(notes, extensionsNoApps) {
		notes = append(notes, extensionsSomeApps)
	}
	listed := map[string]bool{}
	for _, x := range apps.Extensions {
		b := extensionBody{Kind: x.Kind, Name: x.Name, Version: x.Version, Developer: x.Developer, App: x.App,
			State: x.State, CanSwitch: x.CanSwitch}
		if x.Kind == extensions.KindSafari {
			listed[x.ID] = true
			b.Kind, b.Browser, b.Flag = kindBrowser, "Safari", safari[x.ID]
		}
		add(b, extensionPick{x.ID, x.Point})
	}
	// What the scan finds in an app that pluginkit does not name.
	signing := &scanner.Signing{Set: s.extSigner}
	for _, x := range browsers.Extensions {
		if x.Browser != "Safari" || listed[x.ID] {
			continue
		}
		if ctx.Err() != nil {
			return ev, nil, ctx.Err()
		}
		facts, serr, apple := extensions.Signature(x.ID, x.Path, signing)
		if apple {
			continue
		}
		// Only now: a copy of Apple's must not hide another with its name.
		listed[x.ID] = true
		app, _, _ := strings.Cut(x.Path, "/Contents/PlugIns/")
		add(extensionBody{Kind: kindBrowser, Name: x.Name, Version: x.Version, Developer: scanner.DeveloperText(facts, serr),
			App: app, Browser: "Safari", State: extensions.StateUnknown, Flag: safari[x.ID]}, extensionPick{})
	}
	for _, x := range browsers.Extensions {
		if x.Browser != "Safari" {
			add(extensionBody{Kind: kindBrowser, Name: x.Name, Version: x.Version, Browser: x.Browser, Profile: x.Profile,
				State: extensions.StateUnknown, Flag: x.Flag}, extensionPick{})
		}
	}
	notes = append(notes, browserNotes(browsers.NotRead)...)
	if browsers.Unchecked {
		notes = append(notes, extensionsUnchecked)
	}
	if cut || apps.Cut {
		notes = append(notes, fmt.Sprintf("Only the first %d extensions are shown.", extensions.MaxRows))
	}
	ev.Note = strings.Join(notes, " ")
	return ev, picks, nil
}

// flagRank orders the flags of the rules: the higher, the worse.
func flagRank(flag string) int {
	return slices.Index([]string{"", "pup", "adware", "malware"}, flag)
}

// browserNotes says in plain words which browsers were not read in full. It
// names the browsers only, never a folder.
func browserNotes(notRead []string) []string {
	var denied, other []string
	for _, b := range []struct{ name, folder string }{
		{"Safari", "/Applications"}, {"Chrome", "/Library/Application Support/Google/Chrome"},
		{"Edge", "/Library/Application Support/Microsoft Edge"},
		{"Brave", "/Library/Application Support/BraveSoftware/Brave-Browser"},
		{"Arc", "/Library/Application Support/Arc/User Data"},
		{"Firefox", "/Library/Application Support/Firefox/Profiles"},
	} {
		no, some := false, false
		for _, p := range notRead {
			if strings.Contains(p, b.folder) {
				some = true
				no = no || strings.HasSuffix(p, "(no permission)")
			}
		}
		switch {
		case no:
			denied = append(denied, b.name)
		case some:
			other = append(other, b.name)
		}
	}
	var out []string
	if len(denied) > 0 {
		out = append(out, "macOS did not let Preen read some folders of "+strings.Join(denied, ", ")+", so some extensions may be missing.")
	}
	if len(other) > 0 {
		out = append(out, "Some extensions of "+strings.Join(other, ", ")+" could not be read.")
	}
	return out
}

// extensionSet answers extension_set. One change runs at a time.
func (s *server) extensionSet(req request, raw map[string]json.RawMessage) {
	if s.extensionsRefused(req, raw, "item", "on") {
		return
	}
	id := req.RequestID
	var item string
	var on *bool
	if json.Unmarshal(raw["item"], &item) != nil || json.Unmarshal(raw["on"], &on) != nil || on == nil {
		s.sendError(id, codeBadRequest, "extension_set takes an item and on")
		return
	}
	s.extMu.Lock()
	pick, known := s.extLast[item]
	busy := s.extBusy
	if known && pick.id != "" && !busy {
		s.extBusy = true
	}
	s.extMu.Unlock()
	switch {
	case !known:
		s.sendError(id, codeUnknownExtension, "there is no such extension in the last list: list them again")
		return
	case pick.id == "":
		s.sendError(id, codeBadRequest, extensionsNotSwitched)
		return
	case busy:
		s.sendError(id, codeBusy, extensionsBusy)
		return
	}
	idle := func() {
		s.extMu.Lock()
		s.extBusy = false
		s.extMu.Unlock()
	}
	ctx, ok := s.start(id, "extension_set")
	if !ok {
		idle()
		return
	}
	go func() {
		defer s.wg.Done()
		state, err := extensions.StateUnknown, extensionsVet(extensions.Pluginkit)
		refused := err != nil
		if err == nil {
			state, err = extensions.Set(ctx, pick.id, pick.point, *on)
			refused = errors.Is(err, extensions.ErrRefused) || errors.Is(err, owner.ErrNotStarted)
		}
		if err != nil {
			s.diag("extension_set: %v", err)
		}
		cancelled := ctx.Err() != nil
		idle()
		s.finish(id)
		switch {
		case refused && cancelled:
			s.sendError(id, codeCancelled, "the request was cancelled")
		case refused:
			s.sendError(id, codeExtensionsFailed, "the extension could not be changed")
		default:
			s.send(extensionSetDoneEvent{Type: "extension_set_done", RequestID: id, Item: item, State: state})
		}
	}()
}
