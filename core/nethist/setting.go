package nethist

// The setting "Record network history", kept in
// settings.json beside the history. Clear does not remove it.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const (
	settingName    = "settings.json"
	maxSettingFile = 4096
	settingVersion = 1
)

// The states of the setting, as the wire says them.
const (
	RecordOn      = "on"
	RecordOff     = "off"
	RecordUnknown = "unknown"
)

// Setting is what settings.json says now.
type Setting struct {
	// On is the choice; true when there is no file. It means nothing when
	// Known is false.
	On bool
	// Known is false when the file is there and cannot be trusted or read.
	Known bool
	// Chosen is true when a person's choice is in the file.
	Chosen bool
	// Since is when the file was last written, in Unix seconds, or 0.
	Since int64
}

type settingFile struct {
	Version int   `json:"version"`
	Record  *bool `json:"record"`
}

// Setting reads the setting of this store's folder.
func (s *Store) Setting() Setting {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return Setting{}
	}
	return s.settingLocked()
}

func (s *Store) settingLocked() Setting {
	f, err := s.openFile(settingName, unix.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return Setting{On: true, Known: true}
	}
	if err != nil {
		return Setting{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Setting{}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSettingFile+1))
	if err != nil || len(b) > maxSettingFile {
		return Setting{}
	}
	var v settingFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || v.Version != settingVersion || v.Record == nil {
		return Setting{}
	}
	if _, err := dec.Token(); err != io.EOF {
		return Setting{}
	}
	return Setting{On: *v.Record, Known: true, Chosen: true, Since: st.ModTime().Unix()}
}

// WriteSetting keeps the choice: a new temporary file, then a rename over the
// old one, so a link in its place is replaced and never written through. The
// same choice again is not written, so that Since stays.
func (s *Store) WriteSetting(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return ErrClosed
	}
	if cur := s.settingLocked(); cur.Chosen && cur.On == on {
		return nil
	}
	b, err := json.Marshal(settingFile{Version: settingVersion, Record: &on})
	if err != nil {
		return fmt.Errorf("nethist: %w", err)
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return fmt.Errorf("nethist: %w", err)
	}
	tmp := "." + settingName + "." + hex.EncodeToString(id) + ".tmp"
	f, err := s.openFile(tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = unix.Renameat(s.dirfd, tmp, s.dirfd, settingName)
	}
	if werr != nil {
		unix.Unlinkat(s.dirfd, tmp, 0)
		return fmt.Errorf("nethist: cannot write the setting: %w", werr)
	}
	unix.Fsync(s.dirfd)
	return nil
}

// ReadSetting reads the setting of dir without opening the history.
func ReadSetting(dir string) Setting {
	if !filepath.IsAbs(dir) {
		return Setting{}
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return Setting{On: true, Known: true}
	}
	fd, err := openDir(filepath.Clean(dir))
	if err != nil {
		return Setting{}
	}
	s := &Store{dirfd: fd}
	defer s.Close()
	return s.Setting()
}

// WriteSettingIn keeps the choice in dir without opening the history.
func WriteSettingIn(dir string, on bool) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("nethist: the folder %q is not an absolute path", dir)
	}
	fd, err := openDir(filepath.Clean(dir))
	if err != nil {
		return err
	}
	s := &Store{dirfd: fd}
	defer s.Close()
	return s.WriteSetting(on)
}
