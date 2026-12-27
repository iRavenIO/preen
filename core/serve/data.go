package serve

// The requests for Preen's signed data files: data_state says what is in use,
// data_index says which kinds of a server index are newer, data_install takes a newer file the app has put into its own folder. The
// check of a file is core/datafile's. This file takes a name, never a path.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/dataindex"
)

const (
	dataStateType   = "data_state"
	dataIndexType   = "data_index"
	dataInstallType = "data_install"
	dataClearType   = "data_clear"
)

// The words of the refusals of data_install that core/datafile has no word
// for. The others are its own: bad-format, bad-signature, wrong-kind,
// too-new, too-large, bad-entry, not-newer and unsafe-place.
const (
	codeDataBadName     = "bad-name"
	codeDataUnknownKind = "unknown-kind"
	codeDataNoFile      = "no-file"
	codeDataNotPlain    = "not-plain-file"
	codeDataFailed      = "install-failed"
	codeDataBadIndex    = "bad-index"
)

// dataPlaces gives the person's places of a kind. The tests replace it.
var dataPlaces = func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, false) }

// incomingDir is the folder the app puts a fetched file in, beside the data
// folder.
func incomingDir() (string, error) {
	slot := dataPlaces(datafile.MalwareKind).Slot
	if slot == "" {
		return "", errors.New("no data folder")
	}
	return filepath.Join(filepath.Dir(slot), "incoming"), nil
}

type dataStateEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	// Incoming is the folder for data_install, empty when it cannot be used.
	Incoming string     `json:"incoming"`
	Kinds    []dataKind `json:"kinds"` // never null
}

// sourceNone is the source of a kind with no usable data.
const sourceNone = "none"

// dataKind is one kind. A kind with no usable data has no version and no date,
// and the source "none".
type dataKind struct {
	Kind    string `json:"kind"`
	Version int64  `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
	Source  string `json:"source"`
	Ignored string `json:"ignored,omitempty"`
}

type dataIndexEvent struct {
	Type      string            `json:"type"`
	RequestID string            `json:"request_id"`
	Newer     []dataindex.Entry `json:"newer"` // never null
}

// dataIndex answers with the kinds of the server's index that are newer than
// the data in use. It changes nothing: a named file is checked by
// data_install.
func (s *server) dataIndex(req request, raw map[string]json.RawMessage) {
	f, ok := dataFields(raw, "index")
	if !ok {
		s.sendError(req.RequestID, codeBadRequest, "data_index takes index")
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		// Parse refuses an index over dataindex.MaxBytes. Its error can
		// repeat words of the server, so it is not passed on.
		ix, err := dataindex.Parse([]byte(f["index"]))
		if err != nil {
			s.sendError(req.RequestID, codeDataBadIndex, "the list of new data is damaged")
			return
		}
		installed := map[string]int64{}
		for _, e := range ix.Kinds {
			if l, err := datafile.LoadSpec(dataPlaces(e.Kind), e.Kind, s.version); err == nil {
				installed[e.Kind] = l.Header.Version
			}
		}
		newer := dataindex.Newer(ix, installed)
		order := datafile.Kinds()
		slices.SortFunc(newer, func(a, b dataindex.Entry) int {
			return slices.Index(order, a.Kind) - slices.Index(order, b.Kind)
		})
		if newer == nil {
			newer = []dataindex.Entry{}
		}
		s.send(dataIndexEvent{Type: dataIndexType, RequestID: req.RequestID, Newer: newer})
	}()
}

type dataInstallEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Kind      string `json:"kind"`
	Version   int64  `json:"version"`
}

// dataFields reads the fields of a data request and refuses every other one.
func dataFields(raw map[string]json.RawMessage, names ...string) (map[string]string, bool) {
	out := map[string]string{}
	for f, v := range raw {
		if f == "type" || f == "request_id" {
			continue
		}
		var s string
		if !containsString(names, f) || json.Unmarshal(v, &s) != nil {
			return nil, false
		}
		out[f] = s
	}
	return out, len(out) == len(names)
}

// dataState answers with each kind of data in use. It makes the incoming
// folder, so that the app finds it with the right mode.
func (s *server) dataState(req request, raw map[string]json.RawMessage) {
	if _, ok := dataFields(raw); !ok {
		s.sendError(req.RequestID, codeBadRequest, "data_state takes no field")
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ev := dataStateEvent{Type: dataStateType, RequestID: req.RequestID, Kinds: []dataKind{}}
		if dir, err := incomingDir(); err == nil {
			// A folder that cannot be made is found by data_install, which
			// says why.
			_ = os.MkdirAll(filepath.Dir(dir), 0o700)
			_ = os.Mkdir(dir, 0o700)
			if checkIncoming(dir) == nil {
				ev.Incoming = dir
			}
		}
		for _, kind := range datafile.Kinds() {
			k := dataKind{Kind: kind, Source: sourceNone}
			l, err := datafile.LoadSpec(dataPlaces(kind), kind, s.version)
			k.Ignored = l.Ignored
			if err == nil {
				k.Version, k.Source = l.Header.Version, l.Source
				k.Date = l.Header.Created.Format("2006-01-02")
			} else if k.Ignored == "" && datafile.Present(dataPlaces(kind), kind) {
				k.Ignored = datafile.TextDamaged
			}
			ev.Kinds = append(ev.Kinds, k)
		}
		s.send(ev)
	}()
}

// checkIncoming accepts the incoming folder only when nobody else can write
// on the way to it, it belongs to the person and only the person can open it.
func checkIncoming(dir string) error {
	// SlotSafe opens every part without following a link.
	if err := datafile.SlotSafe(dir); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0o077 != 0 {
		return datafile.ErrUnsafePlace
	}
	return nil
}

type dataClearEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
}

// dataClear empties the incoming folder, after checkIncoming. The app changes no
// file itself. It takes no name: files and links go, a link's target and
// folders stay.
func (s *server) dataClear(req request, raw map[string]json.RawMessage) {
	id := req.RequestID
	if _, ok := dataFields(raw); !ok {
		s.sendError(id, codeBadRequest, "data_clear takes no field")
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		dir, err := incomingDir()
		if err == nil {
			err = clearIncoming(dir)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			s.diag("data_clear: %v", err)
			if errors.Is(err, errNotCleared) {
				s.sendError(id, codeDataFailed, "a file could not be removed")
			} else {
				s.sendError(id, string(datafile.KindUnsafePlace), "the folder of the files is not safe")
			}
			return
		}
		s.send(dataClearEvent{Type: dataClearType, RequestID: id})
	}()
}

var errNotCleared = errors.New("a file could not be removed")

// openIncoming opens the folder and judges what it opened, not the path again.
func openIncoming(dir string) (*os.File, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	folder := os.NewFile(uintptr(fd), dir)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		folder.Close()
		return nil, err
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&0o077 != 0 {
		folder.Close()
		return nil, datafile.ErrUnsafePlace
	}
	return folder, nil
}

func clearIncoming(dir string) error {
	if err := checkIncoming(dir); err != nil {
		return err
	}
	folder, err := openIncoming(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	fd := int(folder.Fd())
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	var failed error
	for _, name := range names {
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
			continue
		}
		// Without AT_REMOVEDIR a folder stays.
		if err := unix.Unlinkat(fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			failed = errNotCleared
		}
	}
	return failed
}

// dataInstall installs one file of the incoming folder. It leaves the file
// where it is: the app sends data_clear when it is done with it.
func (s *server) dataInstall(req request, raw map[string]json.RawMessage) {
	id := req.RequestID
	f, ok := dataFields(raw, "kind", "file")
	if !ok {
		s.sendError(id, codeBadRequest, "data_install takes kind and file")
		return
	}
	kind, name := f["kind"], f["file"]
	spec, known := datafile.SpecOf(kind)
	if !known {
		s.sendError(id, codeDataUnknownKind, "this Preen does not use that kind of data")
		return
	}
	if !dataindex.PlainName(name) {
		s.sendError(id, codeDataBadName, "file is a plain file name, not a path")
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		dir, err := incomingDir()
		if err == nil {
			err = checkIncoming(dir)
		}
		switch {
		case errors.Is(err, os.ErrNotExist):
			s.sendError(id, codeDataNoFile, "there is no such file")
			return
		case err != nil:
			s.diag("data_install: %v", err)
			s.sendError(id, string(datafile.KindUnsafePlace), "the folder of the file is not safe")
			return
		}
		path := filepath.Join(dir, name)
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err != nil {
			s.sendError(id, codeDataNoFile, "there is no such file")
			return
		}
		// Install opens without following a link too; this gives a link, a
		// folder and a pipe (which would block that open) their own word.
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			s.sendError(id, codeDataNotPlain, "the file is a link or not a plain file")
			return
		}
		h, err := datafile.Install(dataPlaces(kind), kind, s.version, path, spec)
		if err != nil {
			code := codeDataFailed
			var de *datafile.Error
			if errors.As(err, &de) {
				code = string(de.Kind)
			}
			s.diag("data_install: %v", err)
			s.sendError(id, code, "the file was not installed")
			return
		}
		// The one data set this process keeps in memory.
		if r, ok := s.net.(interface{ reload() }); ok {
			r.reload()
		}
		s.send(dataInstallEvent{Type: dataInstallType, RequestID: id, Kind: kind, Version: h.Version})
	}()
}
