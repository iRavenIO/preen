package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
)

// The command line of the Files module: the options
// of a scan, the words for what the walk found and skipped, and the typed count
// that a large plan needs.

// filesFlags are the flags that only a scan of the files module takes.
type filesFlags struct {
	in         string
	minSize    string
	recentDays int
	// duplicates asks for the duplicate scan; withDups says a command needs it
	// without the flag (clean --dup-group).
	duplicates bool
	withDups   bool
	images     bool
}

func (f *filesFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.in, "in", "", "files: the folder to look in, inside your home folder (default: the home folder)")
	cmd.Flags().StringVar(&f.minSize, "min-size", "", "files: the least size of a large file, 10MB to 100GB (default 50MB)")
	cmd.Flags().IntVar(&f.recentDays, "recent-days", 0, "files: a file changed within this many days, 1 to 90, is refused (default 7)")
	cmd.Flags().BoolVar(&f.duplicates, "duplicates", false, "files: also look for files with the same content (reads file contents, so it is slower); the folder is set with --in")
	cmd.Flags().BoolVar(&f.images, "images", false, "files: also list the pictures, for the window to compare; the folder is set with --in")
}

// set says whether any of the flags was given.
func (f *filesFlags) set(cmd *cobra.Command) bool {
	fl := cmd.Flags()
	return fl.Changed("in") || fl.Changed("min-size") || fl.Changed("recent-days") || fl.Changed("duplicates") || fl.Changed("images") || f.withDups
}

// options turns the flags into the options of a scan. The folder is made
// absolute and clean; the engine checks it.
func (f *filesFlags) options(cmd *cobra.Command) (scanner.FilesOptions, error) {
	var o scanner.FilesOptions
	fl := cmd.Flags()
	o.Duplicates = f.duplicates || f.withDups
	o.Images = f.images
	if o.Images && o.Duplicates {
		return o, usageErr("%s", scanner.ImagesAlone)
	}
	if fl.Changed("in") {
		if strings.TrimSpace(f.in) == "" {
			return o, usageErr("--in needs a folder")
		}
		abs, err := filepath.Abs(f.in)
		if err != nil {
			return o, usageErr("--in %q: %v", f.in, err)
		}
		o.Folder = abs
	}
	if fl.Changed("min-size") {
		n, err := parseSize(f.minSize)
		if err != nil {
			return o, usageErr("--min-size %q: %v", f.minSize, err)
		}
		o.MinSize = n
	}
	if fl.Changed("recent-days") {
		if f.recentDays == 0 {
			return o, usageErr("--recent-days is from 1 to 90")
		}
		o.RecentDays = f.recentDays
	}
	return o, nil
}

// checkFilesFolder is the check a folder of `preen scan files --in` passes in the
// engine, with the same words: abs is absolute and
// clean, inside the home, on its volume, not hidden and not in a package.
func checkFilesFolder(abs string) error {
	if err := records.CheckFilesFolder(abs); err != nil {
		return usageErr("%v", fmt.Errorf("%w: %v", scanner.ErrFilesOption, strings.TrimPrefix(err.Error(), "records: ")))
	}
	return nil
}

// parseSize reads a size: a number of bytes, or a number with a unit. kB, MB, GB
// and TB are decimal, as every size this program prints; KiB, MiB, GiB and TiB
// are binary. The unit is not case sensitive and a space may stand before it.
func parseSize(s string) (int64, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if t == "" {
		return 0, errors.New("a size is needed")
	}
	i := 0
	for i < len(t) && (t[i] >= '0' && t[i] <= '9' || t[i] == '.') {
		i++
	}
	num, unit := t[:i], strings.TrimSpace(t[i:])
	if num == "" {
		return 0, errors.New("a size starts with a number, such as 50MB")
	}
	mult := map[string]float64{
		"": 1, "b": 1,
		"k": 1e3, "kb": 1e3, "m": 1e6, "mb": 1e6, "g": 1e9, "gb": 1e9, "t": 1e12, "tb": 1e12,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	}
	m, ok := mult[unit]
	if !ok {
		return 0, fmt.Errorf("unknown unit %q (use B, kB, MB, GB, TB, KiB, MiB, GiB or TiB)", unit)
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f < 0 || f*m > 1e15 {
		return 0, errors.New("not a size")
	}
	return int64(f*m + 0.5), nil
}

// scanModulesWith is scanModules with the options of the files module. The
// flags are for that module alone: given without it they stop the command.
func (a *app) scanModulesWith(ctx context.Context, e *engine.Engine, modules []string, ff *filesFlags, cmd *cobra.Command) (*scanner.Session, error) {
	picked := pickModules(e, modules)
	var opts scanner.ScanOptions
	if ff != nil && ff.set(cmd) {
		hasFiles := false
		for _, m := range picked {
			hasFiles = hasFiles || m == scanner.FilesModule
		}
		if !hasFiles {
			// The two come together, and they are what the person typed.
			if ff.withDups {
				return nil, usageErr("--dup-group and --keep are options of the files module; name it: preen %s files", cmd.Name())
			}
			return nil, usageErr("--in, --min-size, --recent-days, --duplicates and --images are options of the files module; name it: preen %s files", cmd.Name())
		}
		o, err := ff.options(cmd)
		if err != nil {
			return nil, err
		}
		opts.Files = o
	}
	sess, err := e.ScanWith(ctx, picked, opts, nil, a.stageHook())
	if err != nil {
		if errors.Is(err, scanner.ErrUnknownModule) || errors.Is(err, scanner.ErrFilesOption) {
			return nil, usageErr("%v", err)
		}
		return nil, fmt.Errorf("scan: %w", err)
	}
	return sess, nil
}

// filesWords says in a few words what a row of the files module needs to show
// beyond its size, date, risk and path.
func filesWords(it scanner.Item) []string {
	var w []string
	if it.Kind != "" && it.Kind != "other" {
		w = append(w, it.Kind)
	}
	if it.Live {
		w = append(w, "Has a Live Photo film")
	}
	switch {
	case it.Folder:
		w = append(w, "folder, one item")
	case it.Package:
		w = append(w, "package, one item")
	}
	if it.Source != "" {
		w = append(w, "from "+visible(it.Source))
	}
	if len(it.AlsoIn) > 0 {
		w = append(w, "also in "+strings.Join(it.AlsoIn, ", "))
	}
	if it.LastUsedSource == scanner.LastOpenedModified {
		w = append(w, "last used by modified date")
	}
	switch {
	case !it.FreesKnown:
		w = append(w, "frees: unknown")
	case it.Frees != it.SizeOnDisk:
		w = append(w, "frees "+formatSize(it.Frees)+" alone")
	}
	switch it.SharesBlocks {
	case scanner.SharesSome:
		w = append(w, "shares some of its blocks with another file")
	case scanner.SharesAll:
		w = append(w, "shares all its blocks with another file")
	}
	if it.HardLinks > 0 {
		w = append(w, plural(it.HardLinks, "other name")+" for the same file")
	}
	switch it.Synced {
	case scanner.SyncedUnknown:
		w = append(w, "cannot tell whether it is synced to the cloud: treated as synced, so it needs its own yes")
	case scanner.SyncedICloud:
		w = append(w, "in iCloud: removing it also removes it from your other devices")
	case scanner.SyncedFileProvider:
		w = append(w, "synced: removing it also removes it from the cloud and your other devices")
	}
	if it.Recent {
		w = append(w, fmt.Sprintf("changed within %d days: not offered for removal", it.RecentDays))
	}
	switch {
	case it.OpenBy != "":
		w = append(w, visible(it.OpenBy)+" has it open: not offered for removal")
	case it.OpenUnknown:
		w = append(w, "cannot tell whether an app has it open")
	}
	switch it.Locked {
	case scanner.LockedFlag:
		w = append(w, "locked: not offered for removal")
	case scanner.LockedOwner:
		w = append(w, "belongs to another user: not offered for removal")
	}
	switch {
	case it.Elsewhere != "" && it.ElsewhereInside:
		w = append(w, "holds an item that "+it.Elsewhere+" offers: not offered here")
	case it.Elsewhere != "":
		w = append(w, "offered in "+it.Elsewhere)
	}
	return w
}

// filesBlocked says whether a files row is one the plan will refuse for what the
// scan saw, so that the list marks it [-].
func filesBlocked(it scanner.Item) bool {
	return it.Recent || it.OpenBy != "" || it.OpenUnknown || it.Elsewhere != "" || it.Locked != ""
}

// noCopyLeftText says why a copy that was to be removed stayed.
const noCopyLeftText = "No copy that was to stay is still there as it was, so this one was left alone."

// filesNoteText words the notes of the files module. It returns false for any
// other note.
func filesNoteText(n scanner.RuleNote) (string, bool) {
	if n.RuleID != scanner.RuleLargeOld && n.RuleID != scanner.RuleDuplicates && n.RuleID != scanner.RuleSimilarPhotos && n.RuleID != scanner.RuleDownloads {
		return "", false
	}
	d := visible(n.Detail)
	where := visible(n.Path)
	if n.RuleID == scanner.RuleSimilarPhotos {
		return fmt.Sprintf("%s: similar photos: %s", where, d), true
	}
	switch n.Reason {
	case scanner.ReasonDupHardLinks, scanner.ReasonDupReadErrors, scanner.ReasonDupChanged, scanner.ReasonDupClones, scanner.ReasonDupResourceFork:
		return fmt.Sprintf("%s: duplicates: %s", where, d), true
	case scanner.ReasonDupReadCap:
		return fmt.Sprintf("%s: duplicates: %s (%s read)", where, d, formatSize(n.Bytes)), true
	case scanner.ReasonDupGroupDropped:
		return fmt.Sprintf("%s: duplicates: %s", where, d), true
	case scanner.ReasonDupNotRun:
		return fmt.Sprintf("%s: %s", where, d), true
	case scanner.ReasonHidden:
		return fmt.Sprintf("%s: %s", where, d), true
	case scanner.ReasonCloudFiles:
		return fmt.Sprintf("%s: %s (%s)", where, d, formatSize(n.Bytes)), true
	case scanner.ReasonBuildFolders:
		return fmt.Sprintf("%s: %s; see Developer", where, d), true
	case scanner.ReasonPhotosLibrary:
		return fmt.Sprintf("%s: a Photos library; %s", where, d), true
	case scanner.ReasonCloudFolder:
		return fmt.Sprintf("%s: %s", where, d), true
	case scanner.ReasonOtherDevice:
		return fmt.Sprintf("%s is on another device and was not looked at", where), true
	case scanner.ReasonOtherVolume:
		return fmt.Sprintf("%s is another volume; Files looks at your home folder only in this version", where), true
	case scanner.ReasonProcessPolicy:
		return d, true
	case scanner.ReasonSkippedFolder:
		return fmt.Sprintf("%s was not looked at: %s", where, d), true
	case scanner.ReasonWalkCap, scanner.ReasonDepthLimit:
		return fmt.Sprintf("%s: the look stopped early: %s", where, d), true
	case scanner.ReasonUnreadable:
		if d != "" {
			return fmt.Sprintf("%s: %s", where, d), true
		}
		return where + " could not be read", true
	case scanner.ReasonNoAccess:
		return where + " could not be opened (it may need Full Disk Access)", true
	case scanner.ReasonNotFound:
		return where + " does not exist", true
	case scanner.ReasonLink:
		return where + " is a link and was not followed", true
	case scanner.ReasonProtected:
		return where + " is protected and was left out", true
	}
	return "", false
}

// jsonFilesPlan is the Files part of a plan, for --json.
type jsonFilesPlan struct {
	Items         int    `json:"items"`
	Files         int    `json:"files"`
	OnDisk        int64  `json:"on_disk"`
	Frees         int64  `json:"frees"`
	FreesAtLeast  bool   `json:"frees_at_least"`
	CountRequired bool   `json:"count_required"`
	CountNeeded   int    `json:"count_needed,omitempty"`
	OpenNote      string `json:"open_note,omitempty"`
}

func filesPlanOf(p *plan.Plan) *jsonFilesPlan {
	f := p.Files
	if f == nil {
		return nil
	}
	return &jsonFilesPlan{Items: f.Items, Files: f.Files, OnDisk: f.OnDisk, Frees: f.Frees, FreesAtLeast: f.FreesAtLeast,
		CountRequired: f.CountRequired, CountNeeded: f.CountNeeded, OpenNote: f.OpenNote}
}

// freesWords says what a selection frees for a sentence: "not known" when the
// figure is 0 only because nothing could be said, never "at least 0 B".
func freesWords(frees int64, atLeast bool) string {
	switch {
	case atLeast && frees == 0:
		return "not known"
	case atLeast:
		return "at least " + formatSize(frees)
	}
	return formatSize(frees)
}

// filesSpaceSentence says where the files go and when the space comes back.
const filesSpaceSentence = "The space comes back when the Trash is emptied and, where local snapshots exist, when those end"

// filesPlanLine says what the Files items of a plan are and what they free, and
// that the look at open files cannot see other users' and the system's programs.
func filesPlanLine(f *jsonFilesPlan) string {
	if f == nil {
		return ""
	}
	t := fmt.Sprintf("Files: %s, %s on disk; what they free once the Trash is emptied: %s",
		plural(f.Items, "item"), formatSize(f.OnDisk), freesWords(f.Frees, f.FreesAtLeast))
	if f.OpenNote != "" {
		t += "\n       " + f.OpenNote
	}
	return t
}

// askFilesCount shows what a large plan of Files items will do and asks for the
// number of items to be typed. It reports whether the exact number was typed.
// The question goes to stderr, so that --json output stays clean. Like the count
// of a permanent delete, it is read after what was typed during the scan is
// dropped.
func (a *app) askFilesCount(p *plan.Plan, n int) bool {
	w := a.stderr
	f := p.Files
	fmt.Fprintln(w)
	for _, ac := range p.Accepted {
		if !scanner.IsFiles(ac.Item) {
			continue
		}
		fmt.Fprintf(w, "    %10s  %s\n", formatSize(ac.Item.SizeOnDisk), visible(ac.Item.Path))
	}
	if len(p.Rejected) > 0 {
		fmt.Fprintln(w, "  Not included:")
		for _, r := range p.Rejected {
			path := r.Path
			if path == "" {
				path = r.ItemID
			}
			fmt.Fprintf(w, "    %s  (%s: %s)\n", visible(path), r.Reason, visible(r.Detail))
		}
	}
	var onDisk, frees int64
	atLeast := false
	if f != nil {
		onDisk, frees, atLeast = f.OnDisk, f.Frees, f.FreesAtLeast
		if f.OpenNote != "" {
			fmt.Fprintln(w, f.OpenNote)
		}
	}
	fmt.Fprintf(w, "These %s, %s on disk, go to the Trash. %s (frees: %s).\nType %d to move them, anything else to stop: ",
		plural(n, "item"), formatSize(onDisk), filesSpaceSentence, freesWords(frees, atLeast), n)
	line, _ := a.answer()
	fmt.Fprintln(w)
	return strings.TrimSpace(line) == strconv.Itoa(n)
}

// acceptedDiff compares the items two plans accept, by item id. It returns the
// paths that the second accepts and the first did not, and the other way round,
// each sorted. Equal counts prove nothing: one item may swap with another.
func acceptedDiff(first, second *plan.Plan) (added, dropped []string) {
	in := func(p *plan.Plan) map[string]string {
		m := map[string]string{}
		for _, a := range p.Accepted {
			m[a.Item.ID] = a.Item.Path
		}
		return m
	}
	a, b := in(first), in(second)
	for id, path := range b {
		if _, ok := a[id]; !ok {
			added = append(added, path)
		}
	}
	for id, path := range a {
		if _, ok := b[id]; !ok {
			dropped = append(dropped, path)
		}
	}
	sort.Strings(added)
	sort.Strings(dropped)
	return added, dropped
}

// diffWords says which items a plan gained and lost between two goes.
func diffWords(added, dropped []string) string {
	var out string
	for _, p := range added {
		out += "\n  now included: " + visible(p)
	}
	for _, p := range dropped {
		out += "\n  no longer included: " + visible(p)
	}
	return out
}
