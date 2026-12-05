package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/firewall"
	"gitlab.com/koushamad/preen/core/helper/fwlists"
)

func init() { commands = append(commands, newFirewallCmd) }

// The rule file and the pf folder of the helper. Tests point them at a temp
// folder.
var (
	fwFile = "/Library/Application Support/Preen/firewall.json"
	fwDir  = "/Library/Application Support/Preen/firewall"
)

// fwNow is the clock of --for. Tests change it.
var fwNow = time.Now

// The shortest and the longest --for.
const (
	fwForMin = 30 * time.Minute
	fwForMax = 24 * time.Hour
)

// untilText is the end time of a timed allow as list shows it:
// "until 2026-12-05 14:30", in local time.
func untilText(until int64) string {
	return "until " + time.Unix(until, 0).Local().Format("2006-01-02 15:04")
}

// fwListPlaces gives where the helper reads each built-in list. Tests point it
// at a temp folder.
var fwListPlaces = func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, true) }

// fwList is one built-in list as status and list show it.
type fwList struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	On        bool   `json:"on"`
	Available bool   `json:"available"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Licence   string `json:"licence"`
	Domains   int    `json:"domains"`
	Version   int64  `json:"version"`
	Country   string `json:"country,omitempty"`
}

// fwLists gives every built-in list in catalogue order, on or off as the
// helper takes it (the person's choice, else the catalogue default), with
// the data the helper would load for it. A list whose file does not load has
// no data. The person's own lists are in the helper's folder, which only root
// reads, so they are not shown here.
func (a *app) fwLists(st firewall.State) []fwList {
	data := fwlists.Lists(fwListPlaces, a.version)()
	out := make([]fwList, 0, len(firewall.ListIDs()))
	for _, id := range firewall.ListIDs() {
		l := fwList{ID: id, Category: firewall.CategoryOf(id), On: st.ListOn(id)}
		if g, ok := firewall.GeographyList(id); ok {
			// A geography list has no data file: it blocks one country.
			l.Name, l.Country = g.Name, g.Country
		} else if d, ok := data[id]; ok {
			l.Available, l.Name, l.Source, l.Licence, l.Domains, l.Version = true, d.Name, d.Source, d.Licence, len(d.Domains), d.Version
		}
		out = append(out, l)
	}
	return out
}

// listLine is one list in one line: "trackers (ads): on, 12,345 names
// (name, licence)", "trackers (ads): on, no data yet", or "geo-kp
// (geography): off, the country KP".
func listLine(l fwList) string {
	state := "off"
	if l.On {
		state = "on"
	}
	head := l.ID + " (" + l.Category + ")"
	if l.Country != "" {
		return head + ": " + state + ", the country " + l.Country
	}
	if !l.Available {
		return head + ": " + state + ", no data yet"
	}
	return fmt.Sprintf("%s: %s, %s names (%s, %s)", head, state, groupDigits(l.Domains), l.Name, l.Licence)
}

// groupDigits writes n with a comma between each group of three digits.
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// The lines every change prints.
const (
	fwNothingChanged = "Nothing was changed. Add --apply to save it."
	fwHelperApplies  = "Preen's helper applies it within 15 seconds."
)

// errFwSame ends an Edit that would save the state the file already holds.
var errFwSame = errors.New("firewall: the state is already so")

func newFirewallCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "firewall",
		Short: "Show and change Preen's firewall rules",
		Long: "Show and change the rules of Preen's firewall. The rule file belongs to root, so every command needs\n" +
			"sudo. A change is a dry run without --apply: it says what it would do and saves nothing, and then needs\n" +
			"no root. This command only saves the rule file and never runs pfctl: Preen's helper applies a saved\n" +
			"change within 15 seconds, and nothing is enforced while the helper is off.\n\n" +
			"  sudo preen firewall status                      on or off, enforced or not, the rules and lists\n" +
			"  sudo preen firewall list                        every rule\n" +
			"  sudo preen firewall add --action A --kind K --value V [--apply]\n" +
			"                                                  add one rule\n" +
			"  sudo preen firewall remove ID [--apply]         remove one rule\n" +
			"  sudo preen firewall on|off [--apply]            turn the firewall on or off",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	cmd.AddCommand(a.newFwStatusCmd(), a.newFwListCmd(), a.newFwAddCmd(), a.newFwRemoveCmd(),
		a.newFwSwitchCmd(true), a.newFwSwitchCmd(false))
	return cmd
}

// fwLoad reads the rule file. A file that fails a check is an error, never an
// empty rule list.
func fwLoad() (firewall.State, error) {
	st, err := firewall.Load(fwFile)
	if err != nil {
		return firewall.State{}, &exitCode{exitFailed, err}
	}
	return st, nil
}

// fwEdit saves a change through the store's lock and checks.
func fwEdit(edit func(firewall.State) (firewall.State, error)) (firewall.State, error) {
	return firewall.Edit(fwFile, edit)
}

// ruleLine is one rule in one line: the id when it has one, then action,
// kind, value and direction, the app and the note when set, and "off" for a
// rule that is turned off.
func ruleLine(r firewall.Rule) string {
	parts := []string{}
	if r.ID != "" {
		parts = append(parts, r.ID)
	}
	parts = append(parts, string(r.Action), string(r.Kind), r.Value, string(r.Direction))
	if r.App != nil && r.App.Name != "" {
		parts = append(parts, "app "+strconv.Quote(r.App.Name))
	}
	if r.Note != "" {
		parts = append(parts, strconv.Quote(r.Note))
	}
	if r.Off {
		parts = append(parts, "off")
	}
	if r.Until > 0 {
		parts = append(parts, untilText(r.Until))
	}
	return strings.Join(parts, " ")
}

// listsOn gives the built-in lists that are on, in catalogue order.
func listsOn(st firewall.State) []string {
	on := []string{}
	for _, id := range firewall.ListIDs() {
		if st.ListOn(id) {
			on = append(on, id)
		}
	}
	return on
}

func (a *app) newFwStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Say whether the firewall is on and enforced (needs root)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall status")
			}
			st, err := fwLoad()
			if err != nil {
				return err
			}
			ps, perr := firewall.PF{Dir: fwDir}.State()
			enforced := perr == nil && ps.Token != ""
			on := listsOn(st)
			lists := a.fwLists(st)
			if asJSON {
				return writeJSON(a.stdout, struct {
					Enabled  bool     `json:"enabled"`
					Enforced bool     `json:"enforced"`
					Rules    int      `json:"rules"`
					ListsOn  []string `json:"lists_on"`
					Lists    []fwList `json:"lists"`
				}{st.Enabled, enforced, len(st.Rules), on, lists})
			}
			if st.Enabled {
				fmt.Fprintln(a.stdout, "Firewall: on")
			} else {
				fmt.Fprintln(a.stdout, "Firewall: off")
			}
			if enforced {
				fmt.Fprintln(a.stdout, "Enforced by pf: yes")
			} else if st.Enabled {
				fmt.Fprintln(a.stdout, "Enforced by pf: no (Preen's helper sets pf; switch it on in the window)")
			} else {
				fmt.Fprintln(a.stdout, "Enforced by pf: no")
			}
			fmt.Fprintf(a.stdout, "Rules: %d\n", len(st.Rules))
			if len(on) == 0 {
				fmt.Fprintln(a.stdout, "Lists on: none")
			} else {
				fmt.Fprintln(a.stdout, "Lists on: "+strings.Join(on, ", "))
			}
			for _, l := range lists {
				fmt.Fprintln(a.stdout, listLine(l))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	return cmd
}

func (a *app) newFwListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the firewall rules (needs root)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall list")
			}
			st, err := fwLoad()
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(a.stdout, st.Rules)
			}
			if len(st.Rules) == 0 {
				fmt.Fprintln(a.stdout, "No rules.")
			} else {
				w := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
				for _, r := range st.Rules {
					app, note, until := "", "", ""
					if r.App != nil {
						app = r.App.Name
					}
					if r.Note != "" {
						note = strconv.Quote(r.Note)
					}
					if r.Until > 0 {
						until = untilText(r.Until)
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Action, r.Kind, r.Value, r.Direction, app, note, until)
				}
				if err := w.Flush(); err != nil {
					return err
				}
			}
			for _, l := range a.fwLists(st) {
				fmt.Fprintln(a.stdout, listLine(l))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON list")
	return cmd
}

func (a *app) newFwAddCmd() *cobra.Command {
	var action, kind, value, direction, bundle, appName, note string
	var apply bool
	var forTime time.Duration
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add one firewall rule (a dry run unless --apply)",
		Long: "Add one rule. --action is block or allow; --kind is domain, host, ip, range, port, country, city or app;\n" +
			"--direction is out (the default), in or both. --for 30m to 24h makes an allow rule for a domain or\n" +
			"an ip end after that time; the helper then removes it. Without --apply it only says what it would\n" +
			"add and needs no root.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r := firewall.Rule{Action: firewall.Action(action), Kind: firewall.Kind(kind), Value: value,
				Direction: firewall.Direction(direction), Note: note}
			if bundle != "" || appName != "" {
				r.App = &firewall.App{BundleID: bundle, Name: appName}
			}
			if cmd.Flags().Changed("for") {
				if forTime < fwForMin || forTime > fwForMax {
					return usageErr("--for is 30m to 24h")
				}
				r.Until = fwNow().Add(forTime).Unix()
			}
			// Normalized wants an id; the real one is made when it is saved.
			r.ID = firewall.NewID()
			n, err := r.Normalized()
			if err != nil {
				return usageErr("%s", strings.TrimPrefix(err.Error(), "firewall: "))
			}
			if !apply {
				n.ID = ""
				fmt.Fprintln(a.stdout, "Would add: "+ruleLine(n))
				fmt.Fprintln(a.stdout, fwNothingChanged)
				return nil
			}
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall add ... --apply")
			}
			if _, err := fwEdit(func(st firewall.State) (firewall.State, error) { return st.Add(n) }); err != nil {
				return &exitCode{exitFailed, err}
			}
			fmt.Fprintf(a.stdout, "Added %s.\n", n.ID)
			fmt.Fprintln(a.stdout, fwHelperApplies)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&action, "action", "", "block or allow")
	f.StringVar(&kind, "kind", "", "domain, host, ip, range, port, country, city or app")
	f.StringVar(&value, "value", "", "the name, address, range, port, country code or city (CC/Name)")
	f.StringVar(&direction, "direction", string(firewall.Out), "out, in or both")
	f.StringVar(&bundle, "app", "", "the bundle id of the app the rule is about")
	f.StringVar(&appName, "app-name", "", "the name of that app")
	f.StringVar(&note, "note", "", "a note for you")
	f.DurationVar(&forTime, "for", 0, "end an allow rule for a domain or an ip after this time, 30m to 24h")
	f.BoolVar(&apply, "apply", false, "save the rule")
	return cmd
}

func (a *app) newFwRemoveCmd() *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   "remove ID",
		Short: "Remove one firewall rule (needs root; a dry run unless --apply)",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall remove "+shellWord(id))
			}
			unknown := usageErr("no rule has the id %s; nothing was changed", id)
			if !apply {
				st, err := fwLoad()
				if err != nil {
					return err
				}
				for _, r := range st.Rules {
					if r.ID == id {
						fmt.Fprintln(a.stdout, "Would remove: "+ruleLine(r))
						fmt.Fprintln(a.stdout, fwNothingChanged)
						return nil
					}
				}
				return unknown
			}
			_, err := fwEdit(func(st firewall.State) (firewall.State, error) {
				out, ok := st.Remove(id)
				if !ok {
					return st, firewall.ErrNoRule
				}
				return out, nil
			})
			if errors.Is(err, firewall.ErrNoRule) {
				return unknown
			}
			if err != nil {
				return &exitCode{exitFailed, err}
			}
			fmt.Fprintf(a.stdout, "Removed %s.\n", id)
			fmt.Fprintln(a.stdout, fwHelperApplies)
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "remove the rule")
	return cmd
}

// newFwSwitchCmd makes "on" or "off".
func (a *app) newFwSwitchCmd(on bool) *cobra.Command {
	word := "off"
	if on {
		word = "on"
	}
	var apply bool
	cmd := &cobra.Command{
		Use:   word,
		Short: "Turn the firewall " + word + " (a dry run unless --apply)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !apply {
				fmt.Fprintf(a.stdout, "Would turn the firewall %s.\n", word)
				fmt.Fprintln(a.stdout, fwNothingChanged)
				return nil
			}
			if !a.isRoot() {
				return needsSudo(cmd, "preen firewall "+word+" --apply")
			}
			_, err := fwEdit(func(st firewall.State) (firewall.State, error) {
				if st.Enabled == on {
					return st, errFwSame
				}
				st.Enabled = on
				return st, nil
			})
			if errors.Is(err, errFwSame) {
				fmt.Fprintf(a.stdout, "The firewall is already %s.\n", word)
				return nil
			}
			if err != nil {
				return &exitCode{exitFailed, err}
			}
			fmt.Fprintf(a.stdout, "The firewall is %s.\n", word)
			fmt.Fprintln(a.stdout, fwHelperApplies)
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "save the change")
	return cmd
}
