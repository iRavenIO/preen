package scanner

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
)

// The list of pictures for "Similar photos". The
// engine reads no picture: it lists them, and the window compares them. The walk
// of files.go hands regular files to this file, so that the places never entered
// are those of the duplicate scan.

// minImageSize is the least logical size of a picture: smaller files are icons
// and thumbnails.
const minImageSize = 50_000

// maxImages bounds the pictures listed, the largest first. A variable so that a
// test can lower it.
var maxImages = 20000

// The endings of a picture. The value says whether it is a RAW file.
var imageExts = map[string]bool{
	".jpg": false, ".jpeg": false, ".heic": false, ".heif": false, ".png": false,
	".tif": false, ".tiff": false, ".webp": false, ".gif": false, ".bmp": false,
	".dng": true, ".cr2": true, ".cr3": true, ".nef": true, ".arw": true,
	".raf": true, ".orf": true, ".rw2": true,
}

// FileID is what the window compares with the file it opened, so that it reads
// the picture that was listed and no other.
type FileID struct {
	Device  uint64 `json:"device"`
	Inode   uint64 `json:"inode"`
	Size    int64  `json:"size"`
	CtimeNs int64  `json:"ctime_ns"`
}

// IsSimilarPhoto reports whether the item is a picture listed for Similar
// photos, whichever group of the module it is shown in.
func IsSimilarPhoto(it Item) bool {
	return IsFiles(it) && (it.FileID != nil || it.Group == GroupSimilarPhotos)
}

// isPicture says whether a file of this name and size is a picture of the scan.
func isPicture(name string, size int64) bool {
	_, ok := imageExts[strings.ToLower(filepath.Ext(name))]
	return ok && size >= minImageSize
}

// shotKey is the folder and the base name, without case: the files of one shot
// share it.
func shotKey(path string) string {
	return strings.ToLower(strings.TrimSuffix(path, filepath.Ext(path)))
}

// filmNames gives the base names of the films of a folder: a picture with a
// .mov of its name is a Live Photo.
func filmNames(list []fsx.Detail) map[string]bool {
	m := map[string]bool{}
	for _, d := range list {
		if d.Type == unix.S_IFREG && strings.EqualFold(filepath.Ext(d.Name), ".mov") {
			m[shotKey(d.Name)] = true
		}
	}
	return m
}

// imageCandidate lists one regular file of the walk when it is a picture. Hidden
// names and files in a package never get here.
func (w *filesWalk) imageCandidate(dir *fsx.Dir, d fsx.Detail, crel []string, synced string) {
	// Without the flags nobody can say that the file is not hidden.
	if !w.opts.Images || !isPicture(d.Name, d.Size) || d.Dev != w.dev || !d.HaveFlags || d.Flags&unix.UF_HIDDEN != 0 {
		return
	}
	key := [2]uint64{d.Dev, d.Ino}
	if w.seenPics[key] {
		w.picLinks++
		return
	}
	it, ok := w.r.fileItem(w, dir, d, crel, synced)
	if !ok {
		return
	}
	id, st, err := dir.Lstat(d.Name)
	if err != nil || id.Ino != d.Ino || id.Dev != w.dev || st.Size != d.Size {
		return // changed since the listing
	}
	if w.seenPics == nil {
		w.seenPics = map[[2]uint64]bool{}
	}
	w.seenPics[key] = true
	it.Group, it.RuleID = GroupSimilarPhotos, RuleSimilarPhotos
	it.Kind = catalogue.KindImage
	// A photo cannot be made again.
	it.Risk = catalogue.RiskNeverAuto
	it.FileID = &FileID{Device: id.Dev, Inode: id.Ino, Size: st.Size, CtimeNs: st.Ctim.Nano()}
	it.Live = w.films[shotKey(d.Name)]
	w.pics = append(w.pics, it)
	if len(w.pics) >= 2*maxImages {
		w.trimPics()
	}
}

// trimPics keeps the largest maxImages pictures.
func (w *filesWalk) trimPics() {
	sortLargest(w.pics)
	if len(w.pics) <= maxImages {
		return
	}
	w.picDrop += len(w.pics) - maxImages
	w.pics = append([]Item(nil), w.pics[:maxImages]...)
}

// finishImages bounds the list, marks the shots and writes the notes.
func (w *filesWalk) finishImages() {
	if !w.opts.Images {
		return
	}
	w.trimPics()
	markShots(w.pics)
	note := func(reason, detail string) {
		w.r.addNote(RuleNote{RuleID: RuleSimilarPhotos, Path: w.root, Reason: reason, Detail: detail})
	}
	if w.picLinks > 0 {
		note(ReasonDupHardLinks, plural(w.picLinks, "name of a picture already listed was", "names of pictures already listed were")+" counted once (hard links)")
	}
	if w.picDrop > 0 {
		note(ReasonWalkCap, fmt.Sprintf("%s left out of the list; the largest %d are listed. Pick a smaller folder",
			plural(w.picDrop, "picture was", "pictures were"), maxImages))
	}
	if w.cloudPics > 0 {
		note(ReasonCloudFiles, plural(w.cloudPics, "picture is", "pictures are")+" kept in the cloud only and not listed")
	}
}

// markShots gives a RAW file and the JPEG or HEIC of its name in its folder one
// shot id: they are one shot, never offered as similar to each other.
func markShots(pics []Item) {
	raw, plain := map[string]bool{}, map[string]bool{}
	companion := func(path string) bool {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".jpg", ".jpeg", ".heic", ".heif":
			return true
		}
		return false
	}
	isRaw := func(path string) bool { return imageExts[strings.ToLower(filepath.Ext(path))] }
	for _, it := range pics {
		if isRaw(it.Path) {
			raw[shotKey(it.Path)] = true
		} else if companion(it.Path) {
			plain[shotKey(it.Path)] = true
		}
	}
	ids := map[string]string{}
	for i := range pics {
		k := shotKey(pics[i].Path)
		if !raw[k] || !plain[k] || !isRaw(pics[i].Path) && !companion(pics[i].Path) {
			continue
		}
		if ids[k] == "" {
			ids[k] = newID()
		}
		pics[i].Shot = ids[k]
	}
}

// settleImages merges the pictures into the list that is offered, so that one
// path is one item. A Downloads entry keeps its group and lists this one in
// AlsoIn; a large file moves here and lists large-old.
func (w *filesWalk) settleImages(all []Item) []Item {
	if len(w.pics) == 0 {
		return all
	}
	at := make(map[string]int, len(all))
	for i := range all {
		at[strings.ToLower(all[i].Path)] = i
	}
	replaced := 0
	for _, p := range w.pics {
		i, found := at[strings.ToLower(p.Path)]
		if !found {
			all = append(all, p)
			continue
		}
		e := &all[i]
		if e.Identity.Dev != p.Identity.Dev || e.Identity.Ino != p.Identity.Ino ||
			e.NominalSize != p.NominalSize || !e.Modified.Equal(p.Modified) {
			replaced++
			continue
		}
		e.FileID, e.Shot, e.Live = p.FileID, p.Shot, p.Live
		e.Kind, e.Risk = p.Kind, p.Risk
		if e.Group == GroupLargeOld {
			e.Group, e.RuleID, e.AlsoIn = p.Group, p.RuleID, []string{GroupLargeOld}
		} else {
			e.AlsoIn = append([]string{GroupSimilarPhotos}, e.AlsoIn...)
		}
	}
	if replaced > 0 {
		w.r.addNote(RuleNote{RuleID: RuleSimilarPhotos, Path: w.root, Reason: ReasonDupChanged,
			Detail: plural(replaced, "picture", "pictures") + " not listed: the file was replaced while the lists were made"})
	}
	return all
}
