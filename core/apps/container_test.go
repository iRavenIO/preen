package apps

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
)

func makeDir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

const metaFile = ".com.apple.containermanagerd.metadata.plist"

func idPlist(id string) string {
	return oneKey("MCMMetadataIdentifier", "<string>"+id+"</string>")
}

// binaryPlist makes a binary property list (bplist00) holding one key with one
// string value. Both strings must be ASCII and shorter than 256 bytes, and the
// whole file must stay under 256 bytes so that one-byte offsets do.
func binaryPlist(key, val string) []byte {
	str := func(s string) []byte {
		if len(s) < 15 {
			return append([]byte{0x50 | byte(len(s))}, s...)
		}
		return append([]byte{0x5F, 0x10, byte(len(s))}, s...)
	}
	var b bytes.Buffer
	b.WriteString("bplist00")
	var offs []byte
	offs = append(offs, byte(b.Len()))
	b.Write([]byte{0xD1, 0x01, 0x02}) // a dictionary of one pair: key ref 1, value ref 2
	offs = append(offs, byte(b.Len()))
	b.Write(str(key))
	offs = append(offs, byte(b.Len()))
	b.Write(str(val))
	table := b.Len()
	b.Write(offs)
	trailer := make([]byte, 32)
	trailer[6] = 1 // offset size
	trailer[7] = 1 // object reference size
	binary.BigEndian.PutUint64(trailer[8:], 3)
	binary.BigEndian.PutUint64(trailer[16:], 0)
	binary.BigEndian.PutUint64(trailer[24:], uint64(table))
	b.Write(trailer)
	return b.Bytes()
}

// A container whose metadata is an XML or a binary plist gives its id.
func TestReadContainerID(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "desktop.WhatsApp", metaFile), idPlist("net.whatsapp.WhatsApp"))
	put(t, filepath.Join(dir, "bin.Box", metaFile), string(binaryPlist("MCMMetadataIdentifier", "com.example.Binary")))
	// More keys around it, and an id with odd characters, are no problem.
	put(t, filepath.Join(dir, "Many", metaFile), `<?xml version="1.0"?><plist version="1.0"><dict>
<key>MCMMetadataVersion</key><integer>2</integer>
<key>MCMMetadataIdentifier</key><string> Spaced.Id </string>
<key>MCMMetadataUUID</key><string>x</string></dict></plist>`)
	parent := openBundle(t, dir)
	for name, want := range map[string]string{
		"desktop.WhatsApp": "net.whatsapp.WhatsApp",
		"bin.Box":          "com.example.Binary",
		"Many":             " Spaced.Id ", // kept as written, never trimmed
	} {
		got, err := ReadContainerID(parent, name)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, want)
		}
	}
}

// A container without a metadata file is "no id", a different thing from
// "cannot be read".
func TestReadContainerIDMissingFile(t *testing.T) {
	dir := t.TempDir()
	makeDir(t, filepath.Join(dir, "Empty"))
	put(t, filepath.Join(dir, "Other", "notes.txt"), "x")
	parent := openBundle(t, dir)
	for _, n := range []string{"Empty", "Other"} {
		if id, err := ReadContainerID(parent, n); !errors.Is(err, ErrNoContainerMetadata) || id != "" {
			t.Errorf("%s: %q, %v", n, id, err)
		}
	}
	// A container that is not there is an error of its own.
	if _, err := ReadContainerID(parent, "Absent"); err == nil || errors.Is(err, ErrNoContainerMetadata) {
		t.Errorf("absent container: %v", err)
	}
	// So is a plain file where the folder should be.
	put(t, filepath.Join(dir, "AFile"), "x")
	if _, err := ReadContainerID(parent, "AFile"); err == nil || errors.Is(err, ErrNoContainerMetadata) {
		t.Errorf("file as container: %v", err)
	}
}

// No link is followed: not the container, not the metadata file.
func TestReadContainerIDLinks(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "Real", metaFile), idPlist("com.example.real"))
	if err := os.Symlink(filepath.Join(dir, "Real"), filepath.Join(dir, "LinkBox")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "Real.txt"), idPlist("com.example.stolen"))
	makeDir(t, filepath.Join(dir, "LinkFile"))
	if err := os.Symlink(filepath.Join(dir, "Real.txt"), filepath.Join(dir, "LinkFile", metaFile)); err != nil {
		t.Fatal(err)
	}
	parent := openBundle(t, dir)
	if id, err := ReadContainerID(parent, "LinkBox"); !errors.Is(err, fsx.ErrLink) || id != "" {
		t.Errorf("linked container: %q, %v", id, err)
	}
	if id, err := ReadContainerID(parent, "LinkFile"); err == nil || errors.Is(err, ErrNoContainerMetadata) || id != "" {
		t.Errorf("linked metadata file: %q, %v", id, err)
	}
	// The metadata "file" is a folder.
	makeDir(t, filepath.Join(dir, "DirMeta", metaFile))
	if _, err := ReadContainerID(parent, "DirMeta"); err == nil || errors.Is(err, ErrNoContainerMetadata) {
		t.Errorf("folder as metadata: %v", err)
	}
}

// The file is read to 64 KiB and not a byte more.
func TestReadContainerIDSize(t *testing.T) {
	dir := t.TempDir()
	base := idPlist("com.example.big")
	pad := func(n int) string { return base + strings.Repeat(" ", n-len(base)) }
	put(t, filepath.Join(dir, "Exact", metaFile), pad(64<<10))
	put(t, filepath.Join(dir, "Over", metaFile), pad(64<<10+1))
	put(t, filepath.Join(dir, "Huge", metaFile), pad(2<<20))
	parent := openBundle(t, dir)
	if id, err := ReadContainerID(parent, "Exact"); err != nil || id != "com.example.big" {
		t.Errorf("exactly 64 KiB: %q, %v", id, err)
	}
	for _, n := range []string{"Over", "Huge"} {
		id, err := ReadContainerID(parent, n)
		if err == nil || errors.Is(err, ErrNoContainerMetadata) || id != "" || !strings.Contains(err.Error(), "larger than") {
			t.Errorf("%s: %q, %v", n, id, err)
		}
	}
}

// Anything but a dictionary with a non-empty string under the key is an error.
func TestReadContainerIDBadContent(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"Integer":   oneKey("MCMMetadataIdentifier", "<integer>5</integer>"),
		"Array":     oneKey("MCMMetadataIdentifier", "<array><string>a.b</string></array>"),
		"Missing":   oneKey("MCMMetadataVersion", "<integer>2</integer>"),
		"Empty":     oneKey("MCMMetadataIdentifier", "<string></string>"),
		"RootList":  `<?xml version="1.0"?><plist version="1.0"><array><string>com.example.x</string></array></plist>`,
		"RootStr":   `<?xml version="1.0"?><plist version="1.0"><string>com.example.x</string></plist>`,
		"Garbage":   "this is not a property list at all",
		"Zero":      "",
		"Truncated": idPlist("com.example.cut")[:60],
	}
	for n, body := range cases {
		put(t, filepath.Join(dir, n, metaFile), body)
	}
	put(t, filepath.Join(dir, "BinInt", metaFile), string(bytes.Replace(
		binaryPlist("MCMMetadataIdentifier", "x"), []byte{0x51, 'x'}, []byte{0x10, 0x07}, 1)))
	cases["BinInt"] = ""
	// A string with a NUL in it, and a key that holds data and not a string.
	put(t, filepath.Join(dir, "BinNul", metaFile), string(binaryPlist("MCMMetadataIdentifier", "a\x00b")))
	cases["BinNul"] = ""
	put(t, filepath.Join(dir, "BinData", metaFile), string(bytes.Replace(
		binaryPlist("MCMMetadataIdentifier", "x"), []byte{0x51, 'x'}, []byte{0x41, 'x'}, 1)))
	cases["BinData"] = ""
	parent := openBundle(t, dir)
	for n := range cases {
		id, err := ReadContainerID(parent, n)
		if err == nil || errors.Is(err, ErrNoContainerMetadata) || id != "" {
			t.Errorf("%s: %q, %v", n, id, err)
		}
	}
}

// The parent may sit under a path far over 1100 bytes: everything goes through
// handles, so the length of the path does not matter.
func TestReadContainerIDVeryLongPath(t *testing.T) {
	base := t.TempDir()
	real, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(real, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("y", 200)
	total := len(real)
	for i := 0; i < 7; i++ {
		if err := unix.Mkdirat(fd, name, 0o755); err != nil {
			t.Fatal(err)
		}
		nfd, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			t.Fatal(err)
		}
		unix.Close(fd)
		fd = nfd
		total += 201
	}
	if err := unix.Mkdirat(fd, "com.example.deep", 0o755); err != nil {
		t.Fatal(err)
	}
	cfd, err := unix.Openat(fd, "com.example.deep", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := unix.Openat(cfd, metaFile, unix.O_CREAT|unix.O_WRONLY|unix.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	unix.Write(pf, []byte(idPlist("com.example.deep")))
	unix.Close(pf)
	unix.Close(cfd)
	unix.Close(fd)
	if total < 1100 {
		t.Fatalf("the path is only %d bytes", total)
	}
	// Walk down by handles; no path of that length is ever used.
	cur, err := fsx.OpenRoot(real)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		next, err := cur.OpenDir(name)
		cur.Close()
		if err != nil {
			t.Fatal(err)
		}
		cur = next
	}
	defer cur.Close()
	if id, err := ReadContainerID(cur, "com.example.deep"); err != nil || id != "com.example.deep" {
		t.Errorf("deep container: %q, %v", id, err)
	}
}
