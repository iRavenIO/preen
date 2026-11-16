package catalogue

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// The two files of the applications module. Like tools.yaml they sit next to
// the entry files, are not entries files, and may be absent.
const (
	appLocationsFile  = "app-locations.yaml"
	protectedAppsFile = "protected-apps.yaml"
)

// appsModule is the module whose items come from the app scanner and not from
// entries. When the catalogue has an app-locations table, its groups need no
// entry.
const appsModule = "applications"

// Parts of an app that a location can hold.
const (
	PartSupport     = "support"
	PartCaches      = "caches"
	PartContainer   = "container"
	PartScripts     = "scripts"
	PartSavedState  = "saved-state"
	PartLogs        = "logs"
	PartWebData     = "web-data"
	PartLaunchAgent = "launch-agent"
	// PartPreferences is an app's preference file. It is allowed in one place
	// only: PreferencesLocation, with the one form described there.
	PartPreferences = "preferences"
	// PartBundle is the part of an app bundle item. It is not a part of any
	// location: the loader refuses it in app-locations.yaml. Only the scanner
	// offers a bundle, from the app index.
	PartBundle = "bundle"
)

// PreferencesLocation is the one protected folder a row of the app-locations
// table may name. ~/Library/Preferences is subtree protected for every other
// purpose. The row is accepted only when its part is PartPreferences and its
// forms are exactly one id-suffix form with the suffix ".plist": a regular file
// directly in the folder named <id>.plist. The loader is not what protects a
// single file: the scanner, the planner and the executor check each file with
// paths.CheckPreference. Everything else about the folder stays refused, and
// no pattern of an ordinary entry may reach into it.
const PreferencesLocation = "~/Library/Preferences"

// Forms of a name inside a location.
const (
	FormID                = "id"                 // <id>
	FormName              = "name"               // <name>
	FormIDSuffix          = "id-suffix"          // <id><suffix>
	FormContainerMetadata = "container-metadata" // a folder whose metadata names the id
)

var (
	appParts = map[string]bool{
		PartSupport: true, PartCaches: true, PartContainer: true, PartScripts: true,
		PartSavedState: true, PartLogs: true, PartWebData: true, PartLaunchAgent: true,
		PartPreferences: true,
	}
	appForms = map[string]bool{
		FormID: true, FormName: true, FormIDSuffix: true, FormContainerMetadata: true,
	}
	// A bundle id has at least two parts of letters, digits, dash and
	// underscore, separated by dots. Case is kept as written.
	bundleIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)
	// A prefix is one or more whole parts, and its trailing dot is checked apart.
	idPrefixRE = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)
)

// AppForm is one way a name inside a location can carry an app's id.
type AppForm struct {
	Kind   string
	Suffix string // FormIDSuffix only
}

// AppLocation is one row of the table of places an app keeps its data.
type AppLocation struct {
	Location  string // literal ~/Library/... path, one level deep is searched
	Part      string
	Forms     []AppForm
	Leftovers bool // whether the leftover search looks here
}

// ProtectedApp is an app whose bundle and parts are never-auto.
type ProtectedApp struct {
	ID   string
	Kind string
}

type appData struct {
	locations []AppLocation
	protected []ProtectedApp
	protByID  map[string]string // lower case id -> kind
	neverIDs  map[string]bool   // lower case exact ids
	neverPre  []string          // lower case prefixes, each ending in a dot
	genericID map[string]bool   // lower case exact ids
	genericPr []string          // lower case prefixes, each ending in a dot
}

type rawAppLocation struct {
	Location  string `yaml:"location"`
	Part      string `yaml:"part"`
	Leftovers bool   `yaml:"leftovers"`
	Forms     []struct {
		Form   string `yaml:"form"`
		Suffix string `yaml:"suffix"`
	} `yaml:"forms"`
}

type rawAppLocations struct {
	Locations []rawAppLocation `yaml:"locations"`
}

type rawProtectedApps struct {
	Protected []struct {
		ID   string `yaml:"id"`
		Kind string `yaml:"kind"`
	} `yaml:"protected"`
	NeverLeftover *rawIDList `yaml:"never_leftover"`
	Generic       *rawIDList `yaml:"generic"`
}

// rawIDList is a list of exact bundle ids and of id prefixes.
type rawIDList struct {
	IDs      []string `yaml:"ids"`
	Prefixes []string `yaml:"prefixes"`
}

// decodeStrict reads one YAML document with unknown keys refused.
func decodeStrict(fsys fs.FS, name string, into any) (bool, error) {
	data, err := fs.ReadFile(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: %s: %v", ErrDecode, name, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("%w: %s: %v", ErrDecode, name, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("%w: %s: more than one YAML document", ErrDecode, name)
	}
	return true, nil
}

// loadApps reads and checks app-locations.yaml and protected-apps.yaml. A
// missing file means an empty table.
func loadApps(fsys fs.FS, opts Options) (appData, error) {
	var d appData
	locs, err := loadAppLocations(fsys, opts)
	if err != nil {
		return d, err
	}
	d.locations = locs
	if err := loadProtectedApps(fsys, &d); err != nil {
		return d, err
	}
	return d, nil
}

func loadAppLocations(fsys fs.FS, opts Options) ([]AppLocation, error) {
	var raw rawAppLocations
	if ok, err := decodeStrict(fsys, appLocationsFile, &raw); err != nil || !ok {
		return nil, err
	}
	var out []AppLocation
	seen := map[string]bool{}
	for _, r := range raw.Locations {
		bad := func(format string, args ...any) error {
			return fmt.Errorf("%w: %s: location %q: %s", ErrApps, appLocationsFile, r.Location, fmt.Sprintf(format, args...))
		}
		loc := r.Location
		switch {
		case !strings.HasPrefix(loc, "~/Library/") || strings.ContainsRune(loc, 0) || strings.ContainsAny(loc, "*?[]{}\\"):
			return nil, bad("must be a literal path below ~/Library/")
		case path.Clean(loc) != loc:
			return nil, bad("is not a clean path")
		}
		if seen[strings.ToLower(loc)] {
			return nil, bad("is listed twice")
		}
		seen[strings.ToLower(loc)] = true
		exp, err := opts.Expand(loc)
		if err != nil {
			return nil, bad("%v", err)
		}
		if r.Part == PartBundle {
			return nil, bad("part %s is not a part of a location: bundles come from the app index", PartBundle)
		}
		if !appParts[r.Part] {
			return nil, bad("part %q is not one of the known parts", r.Part)
		}
		// The single exception to the protected-path check: the preferences row,
		// compared exactly. The part preferences is allowed nowhere else, and
		// the folder is allowed with no other part and no other forms. Every
		// other location goes through the check as before.
		isPref := loc == PreferencesLocation
		prefShape := r.Part == PartPreferences && isPreferencesForms(r)
		switch {
		case r.Part == PartPreferences && !isPref:
			return nil, bad("part %s is allowed only for %s", PartPreferences, PreferencesLocation)
		case isPref && !prefShape:
			return nil, bad("%s is allowed only with part %s and the one form id-suffix .plist", PreferencesLocation, PartPreferences)
		case !prefShape:
			if err := opts.CheckParent(exp); err != nil {
				return nil, bad("%v", err)
			}
		}
		if len(r.Forms) == 0 {
			return nil, bad("forms is empty")
		}
		l := AppLocation{Location: loc, Part: r.Part, Leftovers: r.Leftovers}
		formSeen := map[AppForm]bool{}
		for _, f := range r.Forms {
			af := AppForm{Kind: f.Form, Suffix: f.Suffix}
			switch {
			case !appForms[f.Form]:
				return nil, bad("form %q is not one of the known forms", f.Form)
			case f.Form == FormName && r.Part != PartSupport && r.Part != PartLogs:
				return nil, bad("form name is allowed only for the parts support and logs")
			case f.Form == FormIDSuffix && (!strings.HasPrefix(f.Suffix, ".") || len(f.Suffix) < 2 || strings.ContainsAny(f.Suffix, "/\x00")):
				return nil, bad("suffix %q must start with a dot and hold no slash", f.Suffix)
			case f.Form != FormIDSuffix && f.Suffix != "":
				return nil, bad("form %s takes no suffix", f.Form)
			case formSeen[af]:
				return nil, bad("form %s is listed twice", f.Form)
			}
			formSeen[af] = true
			l.Forms = append(l.Forms, af)
		}
		out = append(out, l)
	}
	return out, nil
}

// isPreferencesForms reports whether the row's forms are exactly the one the
// preferences location allows: id-suffix with the suffix ".plist".
func isPreferencesForms(r rawAppLocation) bool {
	return len(r.Forms) == 1 && r.Forms[0].Form == FormIDSuffix && r.Forms[0].Suffix == ".plist"
}

func loadProtectedApps(fsys fs.FS, d *appData) error {
	var raw rawProtectedApps
	if ok, err := decodeStrict(fsys, protectedAppsFile, &raw); err != nil || !ok {
		return err
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: %s", ErrApps, protectedAppsFile, fmt.Sprintf(format, args...))
	}
	d.protByID = map[string]string{}
	for _, p := range raw.Protected {
		key := strings.ToLower(p.ID)
		switch {
		case !bundleIDRE.MatchString(p.ID):
			return bad("protected id %q does not have the shape of a bundle id", p.ID)
		case strings.TrimSpace(p.Kind) == "" || !idRE.MatchString(p.Kind):
			return bad("protected id %q: kind %q must match [a-z0-9.-]+", p.ID, p.Kind)
		}
		if _, dup := d.protByID[key]; dup {
			return bad("protected id %q is listed twice", p.ID)
		}
		d.protByID[key] = p.Kind
		d.protected = append(d.protected, ProtectedApp{ID: p.ID, Kind: p.Kind})
	}
	var err error
	if d.neverIDs, d.neverPre, err = loadIDList(raw.NeverLeftover, "never_leftover", bad); err != nil {
		return err
	}
	d.genericID, d.genericPr, err = loadIDList(raw.Generic, "generic", bad)
	return err
}

// loadIDList checks one list of exact ids and prefixes and returns them in
// lower case. A missing list, or one without ids or prefixes, is empty.
func loadIDList(raw *rawIDList, name string, bad func(string, ...any) error) (map[string]bool, []string, error) {
	ids := map[string]bool{}
	if raw == nil {
		return ids, nil, nil
	}
	for _, id := range raw.IDs {
		key := strings.ToLower(id)
		if !bundleIDRE.MatchString(id) {
			return nil, nil, bad("%s id %q does not have the shape of a bundle id", name, id)
		}
		if ids[key] {
			return nil, nil, bad("%s id %q is listed twice", name, id)
		}
		ids[key] = true
	}
	var pres []string
	seenPre := map[string]bool{}
	for _, p := range raw.Prefixes {
		key := strings.ToLower(p)
		if !strings.HasSuffix(p, ".") {
			return nil, nil, bad("%s prefix %q must end with a dot", name, p)
		}
		if !idPrefixRE.MatchString(strings.TrimSuffix(p, ".")) {
			return nil, nil, bad("%s prefix %q does not have the shape of a bundle id prefix", name, p)
		}
		if seenPre[key] {
			return nil, nil, bad("%s prefix %q is listed twice", name, p)
		}
		seenPre[key] = true
		pres = append(pres, key)
	}
	return ids, pres, nil
}

// AppLocations returns copies of the rows of the app-locations table, in file
// order. A catalogue without the file has none.
func (c *Catalogue) AppLocations() []AppLocation {
	out := make([]AppLocation, len(c.apps.locations))
	for i, l := range c.apps.locations {
		l.Forms = append([]AppForm(nil), l.Forms...)
		out[i] = l
	}
	return out
}

// ProtectedApps returns the protected app records, in file order.
func (c *Catalogue) ProtectedApps() []ProtectedApp {
	return append([]ProtectedApp(nil), c.apps.protected...)
}

// ProtectedApp reports whether the bundle id belongs to a protected kind of
// app, and which kind. Ids are compared ignoring case.
func (c *Catalogue) ProtectedApp(id string) (kind string, ok bool) {
	kind, ok = c.apps.protByID[strings.ToLower(id)]
	return kind, ok
}

// NeverLeftover reports whether an id is never offered as a leftover: an
// exact id of the list, or one that starts with a listed prefix. Ids are
// compared ignoring case.
func (c *Catalogue) NeverLeftover(id string) bool {
	return inIDList(id, c.apps.neverIDs, c.apps.neverPre)
}

// GenericID reports whether an id is one that many apps ship unchanged, such
// as a framework default or an example id, so it must never be trusted as an
// exact match for one app. Ids are compared ignoring case.
func (c *Catalogue) GenericID(id string) bool {
	return inIDList(id, c.apps.genericID, c.apps.genericPr)
}

func inIDList(id string, ids map[string]bool, prefixes []string) bool {
	key := strings.ToLower(id)
	if ids[key] {
		return true
	}
	for _, p := range prefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// HoldsNeverAuto returns the titles, sorted and without repeats, of every
// never-auto entry of any module that has a path pattern which can match a
// path strictly inside the folder rel. rel is written ~/a/b with components
// below the home. A pattern can reach inside when it is deeper than rel and
// its leading components can match the components of rel, a wildcard
// counting as a possible match. Excludes are not looked at, so the answer errs
// toward saying a folder holds something. A rel that is not a clean path gets
// every title of an entry with a path pattern. Entries without path patterns
// are ignored.
func (c *Catalogue) HoldsNeverAuto(rel string) []string {
	var comps []string
	if rel != "~" {
		rest, ok := strings.CutPrefix(rel, "~/")
		comps = strings.Split(rest, "/")
		if !ok || path.Clean(rest) != rest || rest == "" {
			comps = nil // not a clean path: assume the whole home
		}
	}
	folder := Pattern{comps: comps}
	seen := map[string]bool{}
	var out []string
	for _, e := range c.entries {
		if e.Scope == ScopeRoot || e.Risk != RiskNeverAuto || seen[e.Title] {
			continue
		}
		for _, p := range e.Paths {
			if len(p.comps) > len(comps) && prefixIntersects(p, folder, len(comps)) {
				seen[e.Title] = true
				out = append(out, e.Title)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
