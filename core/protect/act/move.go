package act

import (
	"errors"
	"fmt"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// moveToQuarantine moves the target and/or the launch agent plist into a new
// entry of the quarantine. It returns the entry id. When the id is empty
// nothing moved and the file is where it was. When the id is set and the
// reason too, the item is in the quarantine and a later part did not follow.
// One rename of one name on one volume is the move: nothing is copied and a
// failed move is never followed by a delete.
func moveToQuarantine(p *Plan, it *Item, o RunOptions, withItem, withAgent bool) (id string, warns []string, reason Reason, line string) {
	qfd, err := openQuarantine(p.Home, true)
	if err != nil {
		if errors.Is(err, errLink) {
			return "", nil, ReasonLink, "The quarantine folder is a link, so Preen did not use it. The file stays."
		}
		return "", nil, ReasonMoveFailed, "The quarantine folder cannot be used: " + err.Error() + ". The file stays."
	}
	defer unix.Close(qfd)
	qst, err := fstat(qfd)
	if err != nil {
		return "", nil, ReasonMoveFailed, "The quarantine folder cannot be read. The file stays."
	}
	dev := it.ItemID.Dev
	if !withItem {
		dev = it.AgentID.Dev
	}
	if !sameVolume(dev, uint64(uint32(qst.Dev))) {
		return "", nil, ReasonOtherVolume, "It is on another volume than the quarantine, so it stays."
	}
	id, err = randomID()
	if err != nil {
		return "", nil, ReasonMoveFailed, "No random id could be made. The file stays."
	}
	if err := unix.Mkdirat(qfd, id, 0o700); err != nil {
		return "", nil, ReasonMoveFailed, "The quarantine entry could not be made. The file stays."
	}
	efd, err := openChild(qfd, id)
	if err != nil {
		_ = unix.Unlinkat(qfd, id, unix.AT_REMOVEDIR)
		return "", nil, ReasonMoveFailed, "The quarantine entry could not be opened. The file stays."
	}
	defer unix.Close(efd)
	undo := func() {
		_ = unix.Unlinkat(efd, recordName, 0)
		_ = unix.Unlinkat(efd, tmpRecord, 0)
		_ = unix.Unlinkat(qfd, id, unix.AT_REMOVEDIR)
	}
	rec := Record{Version: recordVer, ID: id, FindingID: it.FindingID, Family: it.Family, RuleID: it.RuleID,
		Group: it.Group, Time: now().UTC()}
	var agentPart Part
	if withItem {
		rec.Size, rec.SHA256 = it.Size, it.SHA256
		rec.Parts = []Part{{Slot: slotItem, Name: it.Name, Original: it.Target, Parent: it.Parent, ParentID: it.ParentID, ItemID: it.ItemID}}
	}
	if withAgent {
		agentPart = Part{Slot: slotAgent, Name: filepath.Base(it.Agent), Original: it.Agent, Parent: filepath.Dir(it.Agent), ParentID: it.AgentParent, ItemID: it.AgentID}
		rec.Parts = append(rec.Parts, agentPart)
	}
	// The record is written first, so a move is never without its record.
	if err := writeRecord(efd, rec); err != nil {
		undo()
		return "", nil, ReasonMoveFailed, "The record could not be written. The file stays."
	}
	// strand keeps the entry when another object had to stay in the slot.
	strand := func(slot string, got Ident, l string) (string, []string, Reason, string) {
		note := "This is not the object that was checked. Look at it before you put it back."
		if got == (Ident{}) {
			note = "This is not the object that was checked, and it could not be read after the move, so Restore cannot put it back."
		}
		for i := range rec.Parts {
			if rec.Parts[i].Slot == slot {
				rec.Parts[i].ItemID = got
				rec.Parts[i].Note = note
			}
		}
		if slot == slotItem {
			rec.SHA256, rec.Size = "", got.Size
		}
		if len(rec.Parts) > 0 && slot == slotItem && withAgent {
			rec.Parts = removePart(rec.Parts, slotAgent)
		}
		_ = writeRecord(efd, rec)
		return id, warns, ReasonStranded, l
	}
	if withItem {
		got, r, l := moveOne(it.Parent, it.Name, it.ParentID, it.ItemID, it.SHA256, efd, slotItem)
		if r == ReasonStranded {
			return strand(slotItem, got, l)
		}
		if r != "" {
			undo()
			return "", nil, r, l
		}
		// Past this point the item is in the quarantine.
		part := &rec.Parts[0]
		w, serr := stripExec(efd, slotItem, fmt.Sprintf("%x", now().Unix()))
		part.Modes, part.Marked, part.ModesPartial = w.Changes, w.Marked, w.Partial
		if serr != nil {
			part.ModesPartial = true
		}
		if part.ModesPartial {
			warns = append(warns, "Not every file could lose its execute bit.")
			reason, line = ReasonModesPart, "Not every file could lose its execute bit."
		}
		had, merr := markQuarantined(efd, slotItem, fmt.Sprintf("%x", now().Unix()))
		part.HadAttr, part.AttrSet = had, merr == nil
		if merr != nil {
			warns = append(warns, "The quarantine mark could not be set.")
		}
	}
	if withAgent {
		got, r, l := moveOne(agentPart.Parent, agentPart.Name, agentPart.ParentID, agentPart.ItemID, "", efd, slotAgent)
		switch {
		case r == ReasonStranded:
			return strand(slotAgent, got, l)
		case r != "" && !withItem:
			undo()
			return "", nil, r, l
		case r != "":
			reason, line = r, "The launch agent's plist stays where it is. "+l
			rec.Parts = removePart(rec.Parts, slotAgent)
		}
	}
	if err := writeRecord(efd, rec); err != nil {
		warns = append(warns, "The record could not be updated, so Restore may not put every mode back.")
	}
	return id, warns, reason, line
}

// moveOne checks the object again by handle and renames it into the entry. After
// the rename it looks at what is in the entry: if it is not the object that was
// checked, it is renamed back.
func moveOne(parent, name string, pid, iid Ident, sha string, efd int, slot string) (Ident, Reason, string) {
	pfd, err := openAbs(parent)
	if err != nil {
		if errors.Is(err, errLink) {
			return Ident{}, ReasonLink, "A folder above it is now a link, so nothing was followed."
		}
		return Ident{}, ReasonChanged, "Its folder cannot be opened."
	}
	defer unix.Close(pfd)
	pst, err := fstat(pfd)
	if err != nil || !sameObject(identOf(&pst), pid) {
		return Ident{}, ReasonChanged, "Its folder was replaced since the plan was made."
	}
	st, err := statAt(pfd, name)
	if err != nil {
		return Ident{}, ReasonChanged, "It is gone."
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return Ident{}, ReasonLink, "It is now a link, so Preen did not follow it."
	}
	if !sameFile(identOf(&st), iid) {
		return Ident{}, ReasonChanged, "It changed since the plan was made."
	}
	if sha != "" {
		h, err := hashAt(pfd, name, iid)
		if err != nil || h != sha {
			return Ident{}, ReasonChanged, "Its content changed since the plan was made."
		}
	}
	beforeRename(filepath.Join(parent, name))
	if err := renameExcl(pfd, name, efd, slot); err != nil {
		if err == unix.EXDEV {
			return Ident{}, ReasonOtherVolume, "It is on another volume than the quarantine, so it stays."
		}
		return Ident{}, ReasonMoveFailed, "The move failed (" + err.Error() + "), so it stays."
	}
	afterRename(filepath.Join(parent, name))
	got, err := statAt(efd, slot)
	if err != nil {
		return Ident{}, ReasonStranded, "The moved object could not be read in the quarantine entry."
	}
	if !sameObject(identOf(&got), identOf(&st)) {
		// Another object was swapped in just before the rename. Put it back.
		if berr := renameExcl(efd, slot, pfd, name); berr != nil {
			return identOf(&got), ReasonStranded, "Another file was swapped in and could not be put back, because its name is taken again. It stays in a quarantine entry with its own record."
		}
		return Ident{}, ReasonChanged, "Another file was swapped in just before the move, so it was put back."
	}
	return Ident{}, "", ""
}
