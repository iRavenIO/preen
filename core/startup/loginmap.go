package startup

import (
	"errors"
	"fmt"
	"os"
	"strconv"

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
	Unread  int
	Note    string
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
	out := loginRecords{Records: map[string]string{}, Unread: skipped}
	for k, v := range m {
		if k == "" || v == "" {
			out.Unread++
			continue
		}
		out.Records[k] = v
	}
	if out.Unread > 0 {
		out.Note = fmt.Sprintf("%d records of launchd's list of login helpers could not be read.", out.Unread)
	}
	return out
}
