package root

import (
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
)

// The four folders, named for code outside this package that must agree with
// the rules of remove-system-file.
const (
	DaemonFolder  = daemonFolder
	AgentFolder   = agentFolder
	HelperFolder  = helperFolder
	SupportFolder = supportFolder
)

// SystemFolders returns the four folders an app's files may be moved out of,
// as logical paths.
func SystemFolders() []string { return append([]string(nil), systemFolders...) }

// NameFits says whether name is an allowed form of an entry of the folder for
// exactly the id. It is the rule remove-system-file applies.
func NameFits(folder, id, name string) bool { return fits(folder, id, name) }

// CheckID applies the rules about an id that need no look at the machine. It
// returns the reason word and a sentence for a refusal, and "" for both when
// the id passes. It is the rule remove-system-file applies.
func CheckID(cat *catalogue.Catalogue, id string) (reason, detail string) {
	if p := checkID(cat, id); p != nil {
		return p.reason, p.detail
	}
	return "", ""
}

// CheckEvidence makes the evidence checks of remove-system-file that need no
// root and no list of running programs, for one entry of one of the four
// folders: the program a launch daemon or agent plist names is gone, no launch
// daemon plist names the helper tool, and nothing in a support folder changed in
// the 30 days before now. It reads through handles of the folder, follows no
// link and changes nothing. It returns the reason word and a sentence for a
// refusal, and "" for both when the entry passes. It does not ask which
// programs run: that check is made by the root engine itself.
func CheckEvidence(folder, name string, now time.Time) (reason, detail string) {
	if p := checkEvidence(folder, name, now); p != nil {
		return p.reason, p.detail
	}
	return "", ""
}

func checkEvidence(folder, name string, now time.Time) *problem {
	phys, p := resolveBelow(folder)
	if p != nil {
		return p
	}
	fd, p := openEntryFolder(phys)
	if p != nil {
		return p
	}
	defer unix.Close(fd)
	st, err := statEntry(fd, name)
	if err != nil {
		return problemf(ReasonGone, "%s cannot be looked at: %v", name, err)
	}
	switch folder {
	case daemonFolder, agentFolder:
		if kindOf(&st) != unix.S_IFREG {
			return problemf(ReasonKind, "%s is not a plist file", name)
		}
		progs, p := plistPrograms(fd, name, st)
		if p != nil {
			return p
		}
		return checkProgramGone(progs, name)
	case helperFolder:
		return checkHelperNotNamed(helperTarget{
			logical: helperFolder + "/" + name, phys: phys + "/" + name, name: name,
			dev: uint64(uint32(st.Dev)), ino: st.Ino,
		})
	case supportFolder:
		return checkNotRecent(fd, name, now)
	}
	return problemf(ReasonWrongFolder, "%s is not one of the folders", folder)
}
