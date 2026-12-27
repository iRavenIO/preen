package scan

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// The list of the browser extensions. It is read by
// the functions of the scan, so that the two see the same extensions. Only the
// manifests, Firefox's extensions.json and the program of a Safari extension
// are read: no history, cookie or password.

// MaxListedExtensions is the most extensions one list holds.
const MaxListedExtensions = 2000

// Listed is one extension of a browser.
type Listed struct {
	Browser, Profile, ID, Name, Version string
	// Flag is the severity of the worst rule that matched, or "".
	Flag string
	// Path is the extension's own folder, of one of Safari only.
	Path string
}

// ExtensionList is what ListExtensions read.
type ExtensionList struct {
	Extensions []Listed
	// NotRead names the places that could not be read, as a Result does.
	NotRead []string
	// Unchecked says that rules did not load or a check was not finished, so no
	// flag does not mean clean.
	Unchecked bool
}

// ListExtensions reads the extensions of the person's browsers. It changes
// nothing.
func ListExtensions(ctx context.Context, o Options) (ExtensionList, error) {
	return listExtensions(ctx, o, seams{})
}

func listExtensions(ctx context.Context, o Options, sm seams) (ExtensionList, error) {
	o.Progress = nil
	s, err := newScanner(o, sm)
	if err != nil {
		return ExtensionList{}, err
	}
	if err := fsx.ApplyProcessPolicies(); err != nil {
		return ExtensionList{}, errors.New("Preen could not stop cloud files from being downloaded: " + err.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, TotalTimeout)
	defer cancel()
	s.ctx = ctx
	found := []Listed{}
	s.list = &found
	s.loadRules()
	s.scanExtensions()
	s.unflagKept(found)
	if err := ctx.Err(); err != nil {
		return ExtensionList{}, err
	}
	return ExtensionList{Extensions: found, NotRead: s.notRead,
		Unchecked: !s.preenOK || s.xpRules == 0 || len(s.incomplete) > 0 || len(s.partly) > 0}, nil
}

// unflagKept takes the flag off the rows whose finding the person kept, so the
// list says what the findings of a scan say.
func (s *scanner) unflagKept(found []Listed) {
	kept := map[string]bool{}
	for _, f := range s.findings() {
		if s.kept(f) {
			kept[f.ID] = true
		}
	}
	for i, key := range s.listKeys {
		if c := s.cands[key]; c != nil && len(c.matches) > 0 && kept[findingID(key, worst(c.matches).RuleID)] {
			found[i].Flag = ""
		}
	}
}

// listed adds an extension to the list, when a list is being made. key is the
// one its finding has.
func (s *scanner) listed(key string, l Listed, matches []rules.Match) {
	if s.list == nil || len(*s.list) >= MaxListedExtensions {
		return
	}
	worst := -1
	for _, m := range matches {
		if r := severityRank(m.Severity); worst < 0 || r < worst {
			worst, l.Flag = r, string(m.Severity)
		}
	}
	*s.list = append(*s.list, l)
	s.listKeys = append(s.listKeys, key)
}

// higherVersion gives the higher of a version and the version a file states.
// Parts between dots are compared as numbers where both are numbers.
func higherVersion(have string, stated any) string {
	v, _ := stated.(string)
	a, b := strings.Split(have, "."), strings.Split(v, ".")
	for i := 0; i < len(a) && i < len(b); i++ {
		x, errX := strconv.Atoi(a[i])
		y, errY := strconv.Atoi(b[i])
		switch {
		case errX == nil && errY == nil && x != y:
			if x > y {
				return have
			}
			return v
		case (errX != nil || errY != nil) && a[i] != b[i]:
			if a[i] > b[i] {
				return have
			}
			return v
		}
	}
	if len(b) > len(a) || have == "" {
		return v
	}
	return have
}

// maxLocaleBytes is the largest messages.json that is read for a name.
const maxLocaleBytes = 256 << 10

// isLocale says whether s can be the name of a locale folder: no dot and no
// slash, so that it names no other place.
func isLocale(s string) bool {
	if s == "" || len(s) > 35 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// localName resolves a __MSG_key__ name of a Chrome extension from the messages
// of its default locale, for the list only: the scan shows the id. vd is the
// folder of the version. Anything missing gives name as it is.
func localName(vd *fsx.Dir, name, locale any) any {
	n, _ := name.(string)
	l, _ := locale.(string)
	key, ok := strings.CutPrefix(n, "__MSG_")
	if !ok || !isLocale(l) {
		return name
	}
	if key, ok = strings.CutSuffix(key, "__"); !ok {
		return name
	}
	d := vd
	for _, part := range []string{"_locales", l} {
		next, err := d.OpenDir(part)
		if d != vd {
			d.Close()
		}
		if err != nil {
			return name
		}
		d = next
	}
	defer d.Close()
	f, err := d.OpenFile("messages.json")
	if err != nil {
		return name
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLocaleBytes+1))
	if err != nil || len(data) > maxLocaleBytes {
		return name
	}
	var messages map[string]struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &messages) != nil {
		return name
	}
	// Chrome does not tell the case of a key apart.
	for k, m := range messages {
		if strings.EqualFold(k, key) && m.Message != "" {
			return m.Message
		}
	}
	return name
}
