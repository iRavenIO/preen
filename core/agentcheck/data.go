package agentcheck

// The content of the agent-rules data file, and the checks on it. The file is
// signed, but the limits on where Preen may read stay in the code: no data
// file can make the check read keys or passwords.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

// Limits of the data file.
const (
	MaxDataBody = 512 << 10
	MaxRules    = 500
	MaxPlaces   = 200
	MaxPrograms = 100

	maxPatternLen  = 200
	maxPatternSegs = 9 // a skill of an installed plugin
	maxRegexLen    = 4096
	maxReasonLen   = 300
	maxNameLen     = 64
)

// The two roots a place may be below.
const (
	RootHome    = "home"
	RootProject = "project"
)

const projectAgent = "Projects"

// Data is the content of one agent-rules data file.
type Data struct {
	Version int64   `json:"version"`
	Rules   []Rule  `json:"rules"`
	Places  []Place `json:"places"`
	// Programs are the names of the agents' programs, as a job starts them.
	Programs []string `json:"programs"`
	// Look are more words for the rules of the history of actions.
	Look *look.Extra `json:"look,omitempty"`
}

// programName is a plain name: no slash, no wildcard, no blank.
var programName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// ParseData reads and checks the body of a data file. Any fault refuses the
// whole file.
func ParseData(body []byte) (Data, error) {
	var d Data
	if len(body) > MaxDataBody {
		return Data{}, errors.New("agentcheck: data: the file is too large")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return Data{}, fmt.Errorf("agentcheck: data: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Data{}, errors.New("agentcheck: data: more data after the object")
	}
	switch {
	case d.Version <= 0:
		return Data{}, errors.New("agentcheck: data: version must be above zero")
	case d.Look.Check() != nil:
		return Data{}, fmt.Errorf("agentcheck: data: look: %w", d.Look.Check())
	case len(d.Rules) == 0 || len(d.Rules) > MaxRules:
		return Data{}, fmt.Errorf("agentcheck: data: need 1 to %d rules", MaxRules)
	case len(d.Places) == 0 || len(d.Places) > MaxPlaces:
		return Data{}, fmt.Errorf("agentcheck: data: need 1 to %d places", MaxPlaces)
	case len(d.Programs) == 0 || len(d.Programs) > MaxPrograms:
		return Data{}, fmt.Errorf("agentcheck: data: need 1 to %d programs", MaxPrograms)
	}
	names := map[string]bool{}
	for i, p := range d.Programs {
		k := strings.ToLower(p)
		if len(p) > maxNameLen || !programName.MatchString(p) || names[k] {
			return Data{}, fmt.Errorf("agentcheck: data: program %d: not a plain name, or given twice", i)
		}
		names[k] = true
	}
	for i, r := range d.Rules {
		if !plainText(r.ID, maxNameLen) || !plainText(r.Kind, maxNameLen) || !plainText(r.Reason, maxReasonLen) ||
			len(r.Regex) > maxRegexLen || len(r.Literal) > maxRegexLen {
			return Data{}, fmt.Errorf("agentcheck: data: rule %d: a field is empty, too long or holds a hidden character", i)
		}
	}
	if _, err := compile(d.Rules); err != nil {
		return Data{}, err
	}
	if err := checkPlaces(d.Places); err != nil {
		return Data{}, err
	}
	return d, nil
}

func plainText(s string, max int) bool {
	return s != "" && len(s) <= max && escapeString(s) == s
}

// agentName allows letters, digits, spaces and a few signs.
func agentName(s string) bool {
	if s == "" || len(s) > maxNameLen || strings.TrimSpace(s) != s {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(" .+-()", c) >= 0) {
			return false
		}
	}
	return true
}

func checkPlaces(places []Place) error {
	seen := map[string]bool{}
	for i, p := range places {
		if err := CheckPlace(p); err != nil {
			return fmt.Errorf("agentcheck: place %d (%q): %w", i, p.Pattern, err)
		}
		k := p.Root + "/" + strings.ToLower(p.Pattern)
		if seen[k] {
			return fmt.Errorf("agentcheck: place %d (%q): given twice", i, p.Pattern)
		}
		seen[k] = true
	}
	return nil
}

// secretNames are folders and files that hold keys or passwords. A name that
// starts with ".env" counts too.
var secretNames = []string{".ssh", ".gnupg", ".aws", ".kube", ".docker", ".netrc", ".npmrc", "keychains",
	// Where agents and tools keep their sign-in.
	".credentials.json", "credentials.json", "auth.json", "oauth_creds.json", ".git-credentials", ".pypirc"}

// browserNames are the folders of browser profiles. They are refused in a
// place; the walk does not skip them, as some are also ordinary words.
var browserNames = []string{"google", "chrome", "chromium", "firefox", "mozilla", ".mozilla", "bravesoftware",
	"brave-browser", "microsoft edge", "vivaldi", "arc", "opera", "com.operasoftware.opera", "safari", "cookies", "orion"}

// secretStore says whether a name on disk is a secret store. Letter case does
// not count, as on the usual file system of a Mac.
func secretStore(name string) bool {
	l := strings.ToLower(name)
	if strings.HasPrefix(l, ".env") {
		return true
	}
	for _, s := range secretNames {
		if l == s {
			return true
		}
	}
	return false
}

// InSecretStore says whether any part of a path is a folder or file that holds
// keys or passwords, so that a caller can refuse it as a folder to search.
func InSecretStore(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if secretStore(seg) {
			return true
		}
	}
	return false
}

// openSegments are the wildcard names a place may use although they could also
// match a secret store: the walk skips those by name.
var openSegments = map[string]bool{"*": true, "**": true, "*.md": true, "*.mdc": true, "*.json": true, "*.toml": true, "*.txt": true,
	"*.sh": true, "*.py": true, "*.js": true, "*.ts": true}

// globsMeet says whether some name matches both patterns ('*' and '?').
func globsMeet(a, b string) bool {
	memo := map[[2]int]bool{}
	var meet func(i, j int) bool
	meet = func(i, j int) bool {
		if v, ok := memo[[2]int{i, j}]; ok {
			return v
		}
		var r bool
		switch {
		case i == len(a) && j == len(b):
			r = true
		case i < len(a) && a[i] == '*':
			r = meet(i+1, j) || j < len(b) && meet(i, j+1)
		case j < len(b) && b[j] == '*':
			r = meet(i, j+1) || i < len(a) && meet(i+1, j)
		case i < len(a) && j < len(b) && (a[i] == b[j] || a[i] == '?' || b[j] == '?'):
			r = meet(i+1, j+1)
		}
		memo[[2]int{i, j}] = r
		return r
	}
	return meet(0, 0)
}

// CheckPlace refuses a place that could lead outside its root or to a secret.
func CheckPlace(p Place) error {
	if p.Root != RootHome && p.Root != RootProject {
		return errors.New("root must be home or project")
	}
	// The name is only shown. It comes from the data file, so that a new agent
	// needs no new Preen.
	if !agentName(p.Agent) || (p.Agent == projectAgent) != (p.Root == RootProject) {
		return errors.New("the agent's name is not usable, or does not fit the root")
	}
	if !fileKinds[p.Kind] {
		return errors.New("unknown file kind")
	}
	s := p.Pattern
	if s == "" || len(s) > maxPatternLen {
		return errors.New("the pattern is empty or too long")
	}
	// Only plain printable ASCII: other letters can fold to a refused name on
	// the file system. Classes and escapes would hide what a pattern matches.
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e || c == '\\' || c == '[' || c == ']' {
			return errors.New("the pattern holds a character that is not allowed")
		}
	}
	if path.IsAbs(s) || path.Clean(s) != s {
		return errors.New("the pattern must be relative and clean")
	}
	segs := strings.Split(strings.ToLower(s), "/")
	if len(segs) > maxPatternSegs {
		return errors.New("the pattern is too deep")
	}
	deep := 0
	for i, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || seg == "~" {
			return errors.New("the pattern holds an empty, \".\", \"..\" or \"~\" part")
		}
		if i == 0 && hasMeta(seg) {
			return errors.New("the first part must be a plain name")
		}
		if seg == "**" {
			deep++
		} else if strings.Contains(seg, "**") {
			return errors.New("** must be a whole part")
		}
		if !hasMeta(seg) {
			if secretStore(seg) {
				return errors.New("the pattern names a secret store")
			}
			for _, b := range browserNames {
				if seg == b {
					return errors.New("the pattern names a browser profile")
				}
			}
			continue
		}
		if openSegments[seg] {
			continue
		}
		for _, list := range [][]string{{".env*"}, secretNames, browserNames} {
			for _, n := range list {
				if globsMeet(seg, n) {
					return errors.New("the pattern could match a secret store")
				}
			}
		}
	}
	if deep > 1 {
		return errors.New("at most one ** in a pattern")
	}
	// Below Library only the settings folder of one named app.
	if segs[0] == "library" && (len(segs) < 4 || segs[1] != "application support" || hasMeta(segs[2])) {
		return errors.New("below Library only Application Support/<app>/ is allowed")
	}
	return nil
}
