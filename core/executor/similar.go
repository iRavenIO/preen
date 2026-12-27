package executor

import (
	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/plan"
)

// ReasonNoKeptPicture ends a picture of similar photos when none of the pictures
// of its group that were to stay can be shown to be still there, unchanged.
const ReasonNoKeptPicture = "no-kept-picture"

const noKeptDetail = "no picture to keep in this group is still there unchanged, so nothing more of the group is removed"

// hasKeptPicture is the look right before a picture moves: at least one picture
// of its group that stays is still there. A group that failed once stays failed,
// also if a file comes back. A picture without a group has nothing that stays.
func (r *run) hasKeptPicture(a plan.Accepted) bool {
	if a.PictureGroup == 0 || r.lostGroups[a.PictureGroup] {
		return false
	}
	var taken []string
	if r.pl != nil {
		for _, o := range r.pl.Accepted {
			taken = append(taken, o.Item.Path)
		}
	}
	h := plan.Homes{Plain: r.plain, Resolved: r.home}
	for _, k := range a.Keeps {
		// The picture itself, under this name or another, is not one that stays.
		if k.ItemID == a.Item.ID || k.Ident.Dev == a.Item.Identity.Dev && k.Ident.Ino == a.Item.Identity.Ino ||
			plan.PathTakenBy(k.Path, taken, h) {
			continue
		}
		if r.keptHolds(k) {
			return true
		}
	}
	if r.lostGroups == nil {
		r.lostGroups = map[int]bool{}
	}
	r.lostGroups[a.PictureGroup] = true
	return false
}

// keptHolds asks more of a kept picture than of a copy of equal files: its
// change time, and that its content is on this Mac.
func (r *run) keptHolds(k plan.StayCopy) bool {
	st, ok := r.stayLook(k)
	return ok && st.Ctim.Nano() == k.CtimeNs && st.Flags&unix.SF_DATALESS == 0
}
