package startup

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
)

// launchd keeps a map of login helpers to the apps that registered them in
// /private/var/db/com.apple.xpc.launchd/loginitems.<uid>.plist. Its format is
// private. The file of the engine's own user id only is read: through its
// folder's handle, size capped, parsed in memory and never written. A file
// that does not parse gives a note and no records.

const loginMapFolder = "/private/var/db/com.apple.xpc.launchd"

// loginRecords is what the map gave. Records maps a helper's id to what the
// record names, an app id or the path of an app. Unread counts the records
// that could not be used.
type loginRecords struct {
	Records map[string]string
	// Versions holds the entries named "version.<id>": launchd keeps the
	// version of a helper's app there. They are data about <id> and never a
	// helper of their own, so they are kept apart from Records, by <id>.
	Versions map[string]string
	Unread   int
	Note     string
}

// readLoginMap reads the map of the user uid.
func readLoginMap(uid uint32) loginRecords {
	plain, err := paths.SystemPath(loginMapFolder)
	if err != nil {
		return loginRecords{Note: "launchd's list of login helpers could not be located."}
	}
	d, missing, err := openBelow(plain)
	if missing {
		return loginRecords{}
	}
	if err != nil {
		return loginRecords{Note: "launchd's list of login helpers could not be opened, so login helpers of removed apps are not shown."}
	}
	defer d.Close()
	name := "loginitems." + strconv.FormatUint(uint64(uid), 10) + ".plist"
	if _, _, lerr := d.Lstat(name); lerr != nil {
		if errors.Is(lerr, os.ErrNotExist) {
			return loginRecords{}
		}
		return loginRecords{Unread: 1, Note: "launchd's list of login helpers could not be looked at, so login helpers of removed apps are not shown."}
	}
	data, _, _, rerr := readSmallFile(d, name, maxPlist)
	if rerr != nil {
		return loginRecords{Note: "launchd's list of login helpers could not be read, so login helpers of removed apps are not shown."}
	}
	m, skipped, perr := apps.ParseStringMap(data, name)
	if perr != nil {
		return loginRecords{Note: "launchd's list of login helpers is in a form that is not known, so login helpers of removed apps are not shown."}
	}
	out := splitRecords(m, skipped)
	if out.Unread > 0 {
		out.Note = fmt.Sprintf("%d records of launchd's list of login helpers could not be read.", out.Unread)
	}
	return out
}

// versionEntry says whether a record is launchd's "version.<id>" entry and
// gives <id>. The value of such an entry is a version number, digits and dots
// only; an app id or a path never is, so a helper whose id happens to start
// with "version." is still a helper.
func versionEntry(key, val string) (id string, ok bool) {
	id, found := strings.CutPrefix(key, "version.")
	if !found || id == "" || val == "" {
		return "", false
	}
	for _, r := range val {
		if (r < '0' || r > '9') && r != '.' {
			return "", false
		}
	}
	return id, true
}

// versionsWithoutHelper counts the version entries whose id names no record
// and no helper bundle: nothing to attach them to, so they are left out and
// the snapshot says so.
func versionsWithoutHelper(r loginRecords, helpers []helperItem) int {
	have := map[string]bool{}
	for _, h := range helpers {
		have[h.ID] = true
	}
	n := 0
	for id := range r.Versions {
		if _, ok := r.Records[id]; !ok && !have[id] {
			n++
		}
	}
	return n
}

// splitRecords sorts the entries of launchd's map into helper records and
// version entries. Entries with an empty key or value count as unread.
func splitRecords(m map[string]string, skipped int) loginRecords {
	out := loginRecords{Records: map[string]string{}, Versions: map[string]string{}, Unread: skipped}
	for k, v := range m {
		if k == "" || v == "" {
			out.Unread++
			continue
		}
		if id, ok := versionEntry(k, v); ok {
			out.Versions[id] = v
			continue
		}
		out.Records[k] = v
	}
	return out
}
