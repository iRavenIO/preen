package scanner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/owner"
)

// maxManifest is the most of a model's manifest that is read.
const (
	maxManifest = 1 << 20
	defaultHost = "registry.ollama.ai"
)

// StoredTwiceMin is the size above which two files with the same name and the
// same size in different model folders count as one thing stored twice.
const StoredTwiceMin = 100 * 1000 * 1000

var (
	manifestsBase = []string{".ollama", "models", "manifests"}
	blobsRel      = []string{".ollama", "models", "blobs"}
	digestRE      = regexp.MustCompile(`^sha256:([0-9a-f]{64})$`)
	hashNameRE    = regexp.MustCompile(`^(?:sha256[-:])?([0-9a-f]{64})$`)
)

// manifestRel builds the components, below the home, of the manifest of the
// model called name: [host/]namespace/model:tag. The host is given only as
// a first part with a dot (hf.co/user/repo:tag); the default is
// registry.ollama.ai. The namespace is "library" and the tag "latest" when
// left out. A name with more parts, an empty or dotted part, or that would
// leave the manifests folder is refused.
func manifestRel(name string) ([]string, bool) {
	if name == "" || strings.ContainsAny(name, "\x00\\") {
		return nil, false
	}
	repo, tag := name, "latest"
	if i := strings.LastIndex(name, ":"); i >= 0 {
		if strings.Contains(name[i:], "/") {
			return nil, false
		}
		repo, tag = name[:i], name[i+1:]
	}
	host, ns, model := defaultHost, "library", repo
	switch parts := strings.Split(repo, "/"); len(parts) {
	case 1:
	case 2:
		ns, model = parts[0], parts[1]
	case 3:
		if !strings.Contains(parts[0], ".") {
			return nil, false
		}
		host, ns, model = parts[0], parts[1], parts[2]
	default:
		return nil, false
	}
	for _, c := range []string{host, ns, model, tag} {
		if c == "" || c == "." || c == ".." || strings.ContainsAny(c, "/:") {
			return nil, false
		}
	}
	return append(append([]string(nil), manifestsBase...), host, ns, model, tag), true
}

// modelInfo is what the scan learns of one listed model before sizing it.
type modelInfo struct {
	rec     owner.Record
	value   string
	rel     []string
	digests []string // distinct blob hashes (hex), from the manifest
	partial bool     // the manifest could not be read as expected
}

// offerModels turns the listed Ollama models into items. Each item is the
// model's manifest; its size is the blobs that no other listed model uses.
func (r *run) offerModels(e catalogue.Entry, recs []owner.Record) error {
	var models []*modelInfo
	// unread says that the blobs of some listed model are not known, so a blob
	// it shares would count in full for another.
	unread := false
	for _, rec := range recs {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		value, _, ok := r.valueArgs(e, rec)
		if !ok {
			continue
		}
		rel, ok := manifestRel(value)
		if !ok {
			r.addNote(RuleNote{RuleID: e.ID, Reason: ReasonBadValue, Detail: shorten("model name " + fmt.Sprintf("%q", value) + " does not lead to a manifest")})
			continue
		}
		m := &modelInfo{rec: rec, value: value, rel: rel}
		if r.readManifest(e, m) == manifestGone {
			unread = true
			continue
		}
		unread = unread || m.partial
		models = append(models, m)
	}

	sizes, shared, problems := r.blobSizes(e, models)
	if unread && len(models) > 0 {
		r.addNote(RuleNote{RuleID: e.ID, Reason: ReasonUnreadable,
			Detail: "a manifest could not be read, so the sizes may be too large"})
	}
	for _, m := range models {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		ext := &listedExt{value: m.value, label: ShownText(m.rec.Fields["name"], maxPluginName), useMtime: true, partial: m.partial || unread}
		if sizes != nil {
			own := &sizePair{}
			for _, d := range m.digests {
				if problems[d] {
					ext.partial = true // a blob is missing or unreadable: the size is a lower bound
				}
				if shared[d] {
					continue
				}
				own.onDisk += sizes[d].onDisk
				own.nominal += sizes[d].nominal
			}
			ext.sizes = own
		} else {
			ext.partial = true
		}
		full := filepath.Join(append([]string{r.plainHome}, m.rel...)...)
		r.modelDigests[full] = m.digests
		if err := r.offerInHome(e, m.rel, ext); err != nil {
			return err
		}
	}
	return nil
}

type manifestState int

const (
	manifestOK manifestState = iota
	manifestGone
)

// readManifest reads the model's manifest: at most maxManifest bytes, opened
// with no link allowed in any component. A manifest that is not there leaves
// the model out; one that cannot be read or understood keeps it, partial.
func (r *run) readManifest(e catalogue.Entry, m *modelInfo) manifestState {
	parent, name := m.rel[:len(m.rel)-1], m.rel[len(m.rel)-1]
	root, _, ok := r.openFolder(e, parent, true)
	if !ok {
		return manifestGone
	}
	defer root.Close()
	id, st, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.note(e, m.rel, ReasonNotFound)
		return manifestGone
	case err != nil:
		r.note(e, m.rel, openReason(err))
		return manifestGone
	case id.Type == unix.S_IFLNK:
		r.note(e, m.rel, ReasonLink)
		return manifestGone
	case id.Type != unix.S_IFREG:
		r.note(e, m.rel, ReasonUnexpectedPath)
		return manifestGone
	}
	m.partial = true
	if st.Size > maxManifest {
		r.note(e, m.rel, ReasonUnreadable)
		return manifestOK
	}
	// OpenFile follows no link and does not wait for the writer of a pipe.
	f, err := root.OpenFile(name)
	if err != nil {
		r.note(e, m.rel, openReason(err))
		return manifestOK
	}
	defer f.Close()
	var got unix.Stat_t
	if unix.Fstat(int(f.Fd()), &got) != nil || got.Ino != id.Ino || uint64(uint32(got.Dev)) != id.Dev ||
		uint32(got.Mode)&unix.S_IFMT != unix.S_IFREG {
		r.note(e, m.rel, ReasonUnreadable) // the name now leads somewhere else
		return manifestOK
	}
	data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if err != nil || len(data) > maxManifest {
		r.note(e, m.rel, ReasonUnreadable)
		return manifestOK
	}
	digests, ok := parseManifest(data)
	if !ok {
		r.note(e, m.rel, ReasonUnreadable)
		return manifestOK
	}
	m.digests, m.partial = digests, false
	return manifestOK
}

// parseManifest returns the distinct blob hashes a manifest names: its
// config and its layers. Anything that is not a sha256 digest refuses the
// whole manifest.
func parseManifest(data []byte) ([]string, bool) {
	var doc struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
		Layers []struct {
			Digest string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Layers) > 10000 {
		return nil, false
	}
	all := []string{doc.Config.Digest}
	for _, l := range doc.Layers {
		all = append(all, l.Digest)
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range all {
		m := digestRE.FindStringSubmatch(d)
		if m == nil {
			return nil, false
		}
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out, true
}

// blobSizes measures the blob files the models name, by looking at them
// without opening them, and says which of them more than one model uses.
// Every blob of every listed model counts for that. Shared blobs are
// reported once, in a note. A blob that is missing, is a link or cannot be
// read is returned in problems, with a note. With no blobs folder to look in
// it returns nil sizes, and every model is then partial.
func (r *run) blobSizes(e catalogue.Entry, models []*modelInfo) (sizes map[string]sizePair, shared map[string]bool, problems map[string]bool) {
	users := map[string]int{}
	for _, m := range models {
		for _, d := range m.digests {
			users[d]++
		}
	}
	if len(users) == 0 {
		return map[string]sizePair{}, map[string]bool{}, map[string]bool{}
	}
	root, _, ok := r.openFolder(e, blobsRel, true)
	if !ok {
		return nil, nil, nil
	}
	defer root.Close()
	sizes, shared, problems = map[string]sizePair{}, map[string]bool{}, map[string]bool{}
	var sharedTotal int64
	digests := make([]string, 0, len(users))
	for d := range users {
		digests = append(digests, d)
	}
	sort.Strings(digests)
	for _, d := range digests {
		blob := append(append([]string(nil), blobsRel...), "sha256-"+d)
		id, st, err := root.Lstat("sha256-" + d)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			problems[d] = true
			r.note(e, blob, ReasonNotFound)
			continue
		case err != nil:
			problems[d] = true
			r.note(e, blob, openReason(err))
			continue
		case id.Type == unix.S_IFLNK:
			problems[d] = true
			r.note(e, blob, ReasonLink)
			continue
		case id.Type != unix.S_IFREG:
			problems[d] = true
			r.note(e, blob, ReasonUnreadable)
			continue
		}
		sp := sizePair{onDisk: st.Blocks * 512, nominal: st.Size}
		sizes[d] = sp
		if users[d] > 1 {
			shared[d] = true
			sharedTotal += sp.onDisk
		}
	}
	if len(shared) > 0 {
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(append([]string{r.plainHome}, blobsRel...)...),
			Reason: ReasonSharedBlobs, Bytes: sharedTotal,
			Detail: fmt.Sprintf("%d blobs are used by more than one model and counted in no model's size", len(shared))})
	}
	return sizes, shared, problems
}

// fileKeys are what the stored-twice check looks at in one item.
type fileKey struct {
	key string // "h:<hex>" for a content-hash name, "f:<name>/<size>" for a big file
	loc string // the place the content lives, so one file is not "twice"
}

// noteStoredTwice looks across the AI-model items of the scan for content
// that sits in two of them, and says so on each. It reads folder listings and
// sizes only.
func (r *run) noteStoredTwice() error {
	const module = "ai-models"
	type holder struct {
		item Item
		loc  string
	}
	var items []Item
	for _, it := range r.sess.Items() {
		if it.Module == module {
			items = append(items, it)
		}
	}
	if len(items) < 2 {
		return nil
	}
	index := map[string][]holder{}
	for _, it := range items {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if digests, ok := r.modelDigests[it.Path]; ok {
			for _, d := range digests {
				index["h:"+d] = append(index["h:"+d], holder{it, "ollama-blobs"})
			}
			continue
		}
		files, stopped := r.itemFiles(it)
		for _, fk := range files {
			index[fk.key] = append(index[fk.key], holder{it, fk.loc})
		}
		if stopped != "" {
			r.addNote(RuleNote{RuleID: it.RuleID, Path: it.Path, Reason: ReasonCheckIncomplete,
				Detail: "the stored-twice check stopped early: " + stopped})
		}
	}
	keys := make([]string, 0, len(index))
	for k := range index {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	other := map[string]string{} // item id -> path of another item with the same content
	for _, k := range keys {
		hs := index[k]
		locs := map[string]bool{}
		for _, h := range hs {
			locs[h.loc] = true
		}
		if len(locs) < 2 {
			continue
		}
		// Two places of each item say all there is to say, however many files
		// of one name an item holds.
		var reps []holder
		taken := map[string]string{} // item id -> place of its first holder
		full := map[string]bool{}
		for _, h := range hs {
			first, seen := taken[h.item.ID]
			switch {
			case !seen:
				taken[h.item.ID] = h.loc
				reps = append(reps, h)
			case first != h.loc && !full[h.item.ID]:
				full[h.item.ID] = true
				reps = append(reps, h)
			}
		}
		for _, h := range hs {
			for _, o := range reps {
				if o.item.ID != h.item.ID && o.loc != h.loc && other[h.item.ID] == "" {
					other[h.item.ID] = o.item.Path
				}
			}
		}
	}
	for _, it := range items {
		if p := other[it.ID]; p != "" {
			r.addNote(RuleNote{RuleID: it.RuleID, Path: it.Path, Reason: ReasonStoredTwice, Detail: "the same content is also in " + p})
		}
	}
	return nil
}

const (
	maxWalkDepth   = 6
	maxWalkEntries = 50000
)

// itemFiles lists the files of an item that can take part in the stored-twice
// check: those named by a content hash, and those above StoredTwiceMin. Links
// are never followed, other devices are not entered and nothing is opened.
// When it stops before it has seen everything, the second result says why.
func (r *run) itemFiles(it Item) ([]fileKey, string) {
	rel, inside := r.homeRel(it.Path)
	if !inside || len(rel) < 2 {
		return nil, ""
	}
	root, err := fsx.OpenRoot(filepath.Join(append([]string{r.resolvedHome}, rel[:len(rel)-1]...)...))
	if err != nil {
		return nil, "its folder cannot be opened"
	}
	defer root.Close()
	var out []fileKey
	var stopped string
	stop := func(why string) {
		if stopped == "" {
			stopped = why
		}
	}
	budget := maxWalkEntries
	var dev uint64
	var visit func(d *fsx.Dir, name, loc string, depth int)
	visit = func(d *fsx.Dir, name, loc string, depth int) {
		if budget <= 0 {
			stop("more than a limit of entries")
			return
		}
		if r.ctx.Err() != nil {
			return
		}
		budget--
		id, st, err := d.Lstat(name)
		if err != nil {
			stop("an entry cannot be read")
			return
		}
		if depth == 0 {
			dev = id.Dev
		} else if id.Dev != dev {
			stop("it holds another device")
			return
		}
		switch id.Type {
		case unix.S_IFREG:
			if m := hashNameRE.FindStringSubmatch(name); m != nil {
				out = append(out, fileKey{"h:" + m[1], loc})
			} else if st.Size > StoredTwiceMin {
				out = append(out, fileKey{fmt.Sprintf("f:%s/%d", strings.ToLower(name), st.Size), loc})
			}
		case unix.S_IFDIR:
			if depth >= maxWalkDepth {
				stop("it is deeper than a limit")
				return
			}
			sub, err := d.OpenDir(name)
			if err != nil {
				stop("a folder cannot be opened")
				return
			}
			defer sub.Close()
			names, err := sub.Names()
			if err != nil {
				stop("a folder cannot be listed")
				return
			}
			for _, n := range names {
				visit(sub, n, loc+"/"+n, depth+1)
			}
		}
	}
	visit(root, rel[len(rel)-1], it.Path, 0)
	return out, stopped
}
