package look

// The words that come with the signed data file. The lists in the code are the
// floor: a data file adds to them and cannot take one away. The exceptions are
// the list of well-known installers, which makes the check quieter and is
// replaced as a whole, and `off`, which silences a built-in caution. Nothing
// silences a high mark.

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Installer is a well-known install script, by host and start of path.
type Installer struct {
	Host string `json:"host"`
	Path string `json:"path"`
}

// SecretPlace is a file or folder below home that holds a secret.
type SecretPlace struct {
	At   string `json:"at"`
	What string `json:"what"`
}

// Extra is the "look" object of the data file.
type Extra struct {
	// Installers, when the file has the key, replaces the list of the code.
	Installers     []Installer   `json:"installers,omitempty"`
	BrowserFolders []string      `json:"browser_folders,omitempty"`
	BrowserFiles   []string      `json:"browser_files,omitempty"`
	SignInFiles    []string      `json:"sign_in_files,omitempty"`
	SecretPlaces   []SecretPlace `json:"secret_places,omitempty"`
	Guards         []string      `json:"guards,omitempty"`
	AgentPrograms  []string      `json:"agent_programs,omitempty"`
	// Rules are rules for dangerous actions that the data file adds.
	Rules []Rule `json:"rules,omitempty"`
	// Off are the ids of built-in rules whose caution is silenced.
	Off []string `json:"off,omitempty"`
}

// The limits of the object.
const (
	maxExtra     = 100
	maxExtraText = 200
	minName      = 3
)

var (
	hostName  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	guardName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
	progName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
)

// plain says whether a text is short printable ASCII with no wildcard.
func plain(s string) bool {
	if s == "" || len(s) > maxExtraText || strings.TrimSpace(s) != s {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e || strings.IndexByte("\\*?[]", c) >= 0 {
			return false
		}
	}
	return true
}

// below says whether a path is a clean, relative place that stays where it is.
func below(s string) bool {
	return plain(s) && !path.IsAbs(s) && path.Clean(s) == s && s != "." &&
		!slices.ContainsFunc(strings.Split(s, "/"), func(p string) bool { return p == ".." || p == "~" })
}

// Check refuses an object with any entry that is not usable.
func (e *Extra) Check() error {
	if e == nil {
		return nil
	}
	for _, n := range []int{len(e.Installers), len(e.BrowserFolders), len(e.BrowserFiles), len(e.SignInFiles),
		len(e.SecretPlaces), len(e.Guards), len(e.AgentPrograms)} {
		if n > maxExtra {
			return fmt.Errorf("a list holds more than %d entries", maxExtra)
		}
	}
	for _, i := range e.Installers {
		if len(i.Host) > maxExtraText || !hostName.MatchString(i.Host) {
			return fmt.Errorf("installer %q: not a lower-case host name", i.Host)
		}
		if i.Path == "" || i.Path == "/" {
			// Every script of the host would be well known.
			if !slices.ContainsFunc(installers, func(o Installer) bool { return o.Path == "" && o.Host == i.Host }) {
				return fmt.Errorf("installer %q: needs a path", i.Host)
			}
		} else if !plain(i.Path) || !strings.HasPrefix(i.Path, "/") || strings.Contains(i.Path, "..") {
			return fmt.Errorf("installer %q: the path is not usable", i.Host)
		}
	}
	places := slices.Concat(e.BrowserFolders, e.SignInFiles)
	for _, s := range e.SecretPlaces {
		places = append(places, s.At)
		if !plain(s.What) {
			return errors.New("a secret place has no usable description")
		}
	}
	for _, s := range places {
		if !below(s) {
			return fmt.Errorf("%q is not a relative place", s)
		}
	}
	for _, s := range e.BrowserFiles {
		if !below(s) || strings.Contains(s, "/") {
			return fmt.Errorf("%q is not a file name", s)
		}
	}
	for _, s := range e.Guards {
		if len(s) < minName || len(s) > maxExtraText || !guardName.MatchString(s) {
			return fmt.Errorf("guard %q: not a plain lower-case name", s)
		}
	}
	for _, s := range e.AgentPrograms {
		if len(s) > maxExtraText || !progName.MatchString(s) {
			return fmt.Errorf("agent program %q: not a plain name", s)
		}
	}
	return e.checkRules()
}

// Words are the lists the rules read. A value is made once and not changed, so
// that it may be used by several readers at once.
type Words struct {
	installers    []Installer
	browsers      []string
	browserFiles  map[string]bool
	signIns       []string
	secrets       []SecretPlace
	guards        []string
	agentPrograms []string
	// rules holds the data rules by the program they are for.
	rules map[string][]*Rule
	off   map[string]bool
}

// floor is what the code alone knows.
var floor = NewWords(nil)

// NewWords adds the object of a checked data file to the lists of the code.
func NewWords(e *Extra) *Words {
	w := &Words{installers: installers, browsers: browsers, browserFiles: browserFiles,
		signIns: signIns, secrets: homeSecrets, guards: guards, agentPrograms: agentPrograms}
	if e == nil {
		return w
	}
	if e.Installers != nil {
		w.installers = slices.Clone(e.Installers)
	}
	w.browsers = slices.Concat(browsers, e.BrowserFolders)
	w.browserFiles = maps.Clone(browserFiles)
	for _, f := range e.BrowserFiles {
		w.browserFiles[f] = true
	}
	w.signIns = slices.Concat(signIns, e.SignInFiles)
	w.secrets = slices.Concat(homeSecrets, e.SecretPlaces)
	w.guards = slices.Concat(guards, e.Guards)
	w.addRules(e)
	w.agentPrograms = slices.Concat(agentPrograms, e.AgentPrograms)
	return w
}
