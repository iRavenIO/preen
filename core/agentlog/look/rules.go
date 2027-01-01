package look

// Rules for dangerous actions that are data. Reading a command and taking it
// apart stays code; which program with which arguments is dangerous comes from
// the data file as far as this form carries it: a program, and whole arguments
// or beginnings of arguments that must or must not be there. There are no
// regular expressions.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Rule is one rule of the data file. An entry of AllOf, AnyOf and NoneOf is a
// whole argument, or the beginning of one when it ends in "*".
//
// Subcommand names what the program is told to do: one of its entries has to
// stand where the first word after the program stands that is no option. An
// entry may be several words ("npm publish"). The word after an option of
// ValueOptions may be the value of that option and is then passed over.
type Rule struct {
	ID           string   `json:"id"`
	Programs     []string `json:"programs"`
	AllOf        []string `json:"all_of,omitempty"`
	AnyOf        []string `json:"any_of,omitempty"`
	NoneOf       []string `json:"none_of,omitempty"`
	Subcommand   []string `json:"subcommand,omitempty"`
	ValueOptions []string `json:"value_options,omitempty"`
	Level        string   `json:"level"`
	Words        string   `json:"words"`
}

// The levels of a rule.
const (
	levelCaution = "caution"
	levelHigh    = "high"
)

// The limits of the rules.
const (
	maxRules   = 200
	maxEntries = 20
	maxRuleID  = 64
)

// builtins are the ids of the rules of the code; true is one that can say a
// caution, so that the data file may silence it. The ids do not change.
var builtins = map[string]bool{
	"admin.script": true, "admin.sudo": true,
	"big-delete.device-write": false, "big-delete.disk-erase": false, "big-delete.empty-variable": true,
	"big-delete.folder": false, "big-delete.new-filesystem": false,
	"file-sent.upload": true, "hidden-code.encoded": false,
	"history-rewritten.push": true, "history-rewritten.push-lease": true,
	"no-questions.limited": true, "no-questions.unasked": false,
	"own-rules.write":        true,
	"run-download.installer": true, "run-download.unknown": false,
	"secret-read.command": true, "secret-read.file": true, "secret-sent.upload": false,
	"security-off.disk-encryption": false, "security-off.download-mark": false, "security-off.firewall": false,
	"security-off.gatekeeper": false, "security-off.git-commit-unchecked": true, "security-off.git-hooks-off": true,
	"security-off.git-push-unchecked": true, "security-off.packet-filter": false, "security-off.privacy": false,
	"security-off.quarantine": true, "security-off.security-product": false, "security-off.sip": false,
	"starts-itself.crontab": false, "starts-itself.launch-agent": false, "starts-itself.login-items": true,
	"starts-itself.service": false, "starts-itself.shell-file": true,
	"unclear.unsplit":        true,
	"work-dropped.git-clean": true, "work-dropped.git-reset": true, "work-dropped.git-restore": true,
}

// categories are the rule names of the marks of the code, which a data rule
// may not take.
var categories = []string{SecretRead, SecretSent, FileSent, RunDownload, BigDelete, WorkDropped, HistoryRewritten,
	Admin, SecurityOff, OwnRules, StartsItself, NoQuestions, HiddenCode, Unclear}

// argument says whether s can stand in all_of, any_of or none_of.
func argument(s string) bool {
	s = strings.TrimSuffix(s, "*")
	if s == "" || len(s) > maxExtraText || strings.TrimSpace(s) != s {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e || r == '*' })
}

// checkSubcommand says what is wrong with the subcommand of a rule.
func (r *Rule) checkSubcommand() error {
	if len(r.Subcommand) > maxEntries || len(r.ValueOptions) > maxEntries {
		return fmt.Errorf("rule %s: at most %d entries a list", r.ID, maxEntries)
	}
	if len(r.ValueOptions) > 0 && len(r.Subcommand) == 0 {
		return fmt.Errorf("rule %s: value_options without a subcommand", r.ID)
	}
	for _, s := range r.Subcommand {
		for _, w := range strings.Split(s, " ") {
			if !argument(w) || strings.HasSuffix(w, "*") || strings.HasPrefix(w, "-") {
				return fmt.Errorf("rule %s: %q is not a subcommand", r.ID, s)
			}
		}
	}
	for _, o := range r.ValueOptions {
		if !argument(o) || !strings.HasPrefix(o, "-") || strings.ContainsAny(o, "*= ") {
			return fmt.Errorf("rule %s: %q is not the name of an option", r.ID, o)
		}
	}
	return nil
}

func (e *Extra) checkRules() error {
	if len(e.Rules) > maxRules || len(e.Off) > maxRules {
		return fmt.Errorf("more than %d rules", maxRules)
	}
	ids := map[string]bool{}
	for i, r := range e.Rules {
		_, built := builtins[r.ID]
		switch {
		case len(r.ID) > maxRuleID || !guardName.MatchString(r.ID) || built || slices.Contains(categories, r.ID) || ids[r.ID]:
			return fmt.Errorf("rule %d: the id is not a plain name of its own", i)
		case len(r.Programs) == 0 || max(len(r.Programs), len(r.AllOf), len(r.AnyOf), len(r.NoneOf)) > maxEntries:
			return fmt.Errorf("rule %s: needs 1 to %d programs and at most %d entries a list", r.ID, maxEntries, maxEntries)
		case r.Level != levelCaution && r.Level != levelHigh:
			return fmt.Errorf("rule %s: the level is caution or high", r.ID)
		case !plain(r.Words) || !strings.HasSuffix(r.Words, "."):
			return fmt.Errorf("rule %s: the words are not one plain sentence", r.ID)
		}
		for _, p := range r.Programs {
			if len(p) > maxExtraText || !progName.MatchString(p) {
				return fmt.Errorf("rule %s: program %q is not a plain name", r.ID, p)
			}
		}
		for _, a := range slices.Concat(r.AllOf, r.AnyOf, r.NoneOf) {
			if !argument(a) {
				return fmt.Errorf("rule %s: %q is not an argument or the beginning of one", r.ID, a)
			}
		}
		if err := r.checkSubcommand(); err != nil {
			return err
		}
		ids[r.ID] = true
	}
	for _, id := range e.Off {
		if !builtins[id] {
			return errors.New("off names a rule that is not there or is never a caution")
		}
	}
	return nil
}

func (w *Words) addRules(e *Extra) {
	w.rules = map[string][]*Rule{}
	for i := range e.Rules {
		r := e.Rules[i]
		for _, p := range r.Programs {
			w.rules[p] = append(w.rules[p], &r)
		}
	}
	w.off = map[string]bool{}
	for _, id := range e.Off {
		w.off[id] = true
	}
}

// hasArg says whether an argument of args is the one the entry names.
func hasArg(args []string, entry string) bool {
	start, begins := strings.CutSuffix(entry, "*")
	return slices.ContainsFunc(args, func(a string) bool {
		return a == entry || begins && strings.HasPrefix(a, start)
	})
}

// told says whether args tell the program to do what the rule names.
func (r *Rule) told(args []string) bool {
	if len(r.Subcommand) == 0 {
		return true
	}
	value := false
	for i, a := range args {
		if strings.HasPrefix(a, "-") {
			value = slices.Contains(r.ValueOptions, a)
			continue
		}
		if slices.ContainsFunc(r.Subcommand, func(s string) bool {
			words := strings.Split(s, " ")
			return len(args)-i >= len(words) && slices.Equal(args[i:i+len(words)], words)
		}) {
			return true
		}
		if !value {
			return false
		}
		value = false
	}
	return false
}

func (r *Rule) matches(args []string) bool {
	has := func(entry string) bool { return hasArg(args, entry) }
	return r.told(args) && !slices.ContainsFunc(r.AllOf, func(e string) bool { return !has(e) }) &&
		(len(r.AnyOf) == 0 || slices.ContainsFunc(r.AnyOf, has)) &&
		!slices.ContainsFunc(r.NoneOf, has)
}

// dataRules notes what the rules of the data file say about this program.
func (p *program) dataRules() {
	for _, r := range p.j.w.rules[p.name] {
		if r.matches(p.args) {
			p.j.data = Add(p.j.data, Mark{Rule: r.ID, High: r.Level == levelHigh, Why: r.Words})
		}
	}
}
