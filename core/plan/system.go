package plan

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// SystemID is the bundle id the root engine is given for a system file item:
// the id its name was matched by, which the scan keeps as the item's first
// owner, or else the id of its app.
func SystemID(it scanner.Item) string {
	if len(it.Owners) > 0 && it.Owners[0] != "" {
		return it.Owners[0]
	}
	return it.App
}

// SystemLabel is the label of a launch daemon: its file name without .plist.
// It is "" for a file that is not in the folder of launch daemons.
func SystemLabel(it scanner.Item) string {
	if folder, ok := scanner.SystemEntryFolder(it.Path); ok && folder == root.DaemonFolder {
		return strings.TrimSuffix(filepath.Base(it.Path), ".plist")
	}
	return ""
}

// ShellQuote quotes a word for a shell when it holds anything but letters,
// digits and a few safe signs, and when it starts with "=", which zsh replaces
// by the path of a program.
func ShellQuote(s string) string {
	safe := s != "" && s[0] != '='
	for _, c := range s {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.ContainsRune("_./:@%+=,-", c):
		default:
			safe = false
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// SystemCommands gives the command lines that remove a system file item with
// the command line of this program, in the order to run them: first
// stop-daemon for a launch daemon, then remove-system-file. They are text for
// the person; nothing here runs them.
func SystemCommands(it scanner.Item) []string {
	id := ShellQuote(SystemID(it))
	var out []string
	// A label that starts with "-" would be read as an option.
	if label := SystemLabel(it); label != "" && !strings.HasPrefix(label, "-") {
		out = append(out, fmt.Sprintf("sudo preen root stop-daemon %s %s", id, ShellQuote(label)))
	}
	return append(out, fmt.Sprintf("sudo preen root remove-system-file %s %s", id, ShellQuote(it.Path)))
}

// systemRefusal is the detail of the refusal of a system file item.
func systemRefusal(it scanner.Item) string {
	cmds := strings.Join(SystemCommands(it), " and then ")
	if !IsLeftover(it) {
		return fmt.Sprintf("this file of %s needs an administrator, and goes after the app is uninstalled; then run: %s", it.AppName, cmds)
	}
	return "this file needs an administrator; run: " + cmds
}
