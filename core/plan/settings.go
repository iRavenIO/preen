package plan

import (
	"strings"

	"github.com/iRavenIO/preen/core/perms"
)

// SettingsOf works out, from a permissions snapshot, what an uninstall does
// about the permissions and settings of one app. The app is the one of the
// snapshot whose folder is the bundle's, never one that only has the same id:
// that may be another copy, and tccutil would reset it. With no app at the
// folder, nothing is reset and System Settings is named. Nothing is read from
// the Mac here.
//
//   - A decision of the privacy databases that tccutil may reset for the app's
//     own id (the row's Remove is tccutil) is a Reset entry, once per service.
//   - Every other row of the app that macOS gives no supported way to remove,
//     and every row without a way at all, is a Left entry with its pane.
//     Local Network is always listed, since it cannot be read.
//   - A row whose id another installed copy of the app carries too is left, not
//     reset: tccutil works by id and would reach the other copy.
//   - A startup row that goes with the app is neither: the jobs are stopped
//     by the quit and the settings phases and listed by the Jobs seam.
//   - A privacy database that is not readable sets Unreadable: the list of
//     resets may be short.
func SettingsOf(snap *perms.Snapshot, q SettingsQuery) SettingsFacts {
	var f SettingsFacts
	if snap == nil {
		return SettingsFacts{Unreadable: true, Why: "the permissions could not be read"}
	}
	for _, s := range snap.Sources {
		if (s.Name == perms.SourcePersonTCC || s.Name == perms.SourceSystemTCC) && s.State != perms.StateOK {
			f.Unreadable = true
			if f.Why == "" {
				f.Why = s.Detail
			}
		}
	}
	key := ""
	for _, a := range snap.Apps {
		if a.Path != "" && strings.EqualFold(a.Path, q.BundlePath) {
			key = a.Key
			break
		}
	}
	seen := map[string]bool{}
	left := map[string]bool{}
	addLeft := func(plain, pane string) {
		k := plain + "\x00" + pane
		if !left[k] {
			left[k] = true
			f.Left = append(f.Left, LeftEntry{Plain: plain, Pane: pane})
		}
	}
	if key != "" {
		for _, r := range snap.Rows {
			if r.AppKey != key {
				continue
			}
			switch r.Remove {
			case perms.RemoveTccutil:
				if r.Role == perms.RoleControlledBy || seen[r.Service] {
					continue
				}
				seen[r.Service] = true
				short := ""
				if svc, ok := perms.ServiceByKey(r.Service); ok {
					short = svc.Short
				}
				f.Reset = append(f.Reset, ResetEntry{Key: r.Service, Short: short, Plain: r.Plain})
			case perms.RemoveWithApp:
			default:
				addLeft(r.Plain, r.Pane)
			}
		}
	}
	// Another installed copy of the app carries the same id (or a nested id of
	// it): tccutil works by id, so a reset would reach that copy too. Preen
	// ties no row to either copy then, and the rows are left for the person.
	for _, r := range snap.Rows {
		if r.Section == perms.SectionUntie && (r.Why == perms.WhySeveralApps || r.Why == perms.WhySharedNested) &&
			q.BundleID != "" && strings.EqualFold(r.Client, q.BundleID) {
			addLeft(r.Plain+" (another installed copy carries the same id)", r.Pane)
		}
	}
	if key == "" {
		addLeft("Privacy and Security", perms.PanePrivacy)
	}
	addLeft("Local Network", perms.PaneLocalNetwork)
	return f
}
