package fsx

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func detailMap(t *testing.T, dir string) map[string]Detail {
	t.Helper()
	d := openRoot(t, dir)
	list, err := d.ListDetail()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Detail{}
	for _, e := range list {
		m[e.Name] = e
	}
	return m
}

func randomFile(t *testing.T, path string, n int) {
	t.Helper()
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListDetailReturnsEveryOptionalAttribute(t *testing.T) {
	dir := realDir(t)
	write(t, filepath.Join(dir, "a.bin"), 100)
	write(t, filepath.Join(dir, "sub", "x"), 1)
	if err := os.Symlink("a.bin", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	m := detailMap(t, dir)
	for _, name := range []string{"a.bin", "sub", "link"} {
		e, ok := m[name]
		if !ok {
			t.Fatalf("%s missing from %v", name, m)
		}
		if e.Unreadable || !e.HaveFlags || !e.HaveExt || !e.HaveClone || !e.HavePrivate || e.Added.IsZero() {
			t.Errorf("%s: an optional attribute is missing: %+v", name, e)
		}
	}
	if m["a.bin"].Type != unix.S_IFREG || m["sub"].Type != unix.S_IFDIR || m["link"].Type != unix.S_IFLNK {
		t.Errorf("types: %o %o %o", m["a.bin"].Type, m["sub"].Type, m["link"].Type)
	}
	if !m["a.bin"].HaveFile || m["a.bin"].Size != 100 {
		t.Errorf("a.bin: %+v", m["a.bin"])
	}
}

func TestListDetailMatchesListAndMeasure(t *testing.T) {
	dir := realDir(t)
	write(t, filepath.Join(dir, "a"), 5000)
	write(t, filepath.Join(dir, "b"), 3)
	write(t, filepath.Join(dir, "d", "c"), 1)
	d := openRoot(t, dir)
	plain, err := d.List()
	if err != nil {
		t.Fatal(err)
	}
	det, err := d.ListDetail()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != len(det) {
		t.Fatalf("%d entries, %d detailed", len(plain), len(det))
	}
	for i := range plain {
		if plain[i].Name != det[i].Name || plain[i].Type != det[i].Type {
			t.Errorf("entry %d: %+v against %+v", i, plain[i], det[i])
		}
	}
}

func TestDetailAddedTimeIsRead(t *testing.T) {
	dir := realDir(t)
	write(t, filepath.Join(dir, "a"), 10)
	e := detailMap(t, dir)["a"]
	if e.Added.IsZero() || time.Since(e.Added) > time.Minute || time.Until(e.Added) > time.Minute {
		t.Errorf("added time %v is not about now", e.Added)
	}
}

func TestDetailFlagsAreRead(t *testing.T) {
	dir := realDir(t)
	write(t, filepath.Join(dir, "plain"), 10)
	write(t, filepath.Join(dir, "marked"), 10)
	if err := unix.Chflags(filepath.Join(dir, "marked"), unix.UF_NODUMP); err != nil {
		t.Fatal(err)
	}
	m := detailMap(t, dir)
	if m["plain"].Flags != 0 || !m["plain"].HaveFlags {
		t.Errorf("plain: flags %x", m["plain"].Flags)
	}
	if m["marked"].Flags&unix.UF_NODUMP == 0 {
		t.Errorf("marked: flags %x lack UF_NODUMP", m["marked"].Flags)
	}
	if m["marked"].Dataless() || m["plain"].Dataless() {
		t.Error("a local file reads as dataless")
	}
}

func TestDetailDatalessAndSyncRootHelpers(t *testing.T) {
	cases := []struct {
		name     string
		d        Detail
		dataless bool
		syncRoot bool
	}{
		{"dataless flag", Detail{HaveFlags: true, Flags: unix.SF_DATALESS | unix.UF_NODUMP}, true, false},
		{"flag not returned", Detail{Flags: unix.SF_DATALESS}, false, false},
		{"local", Detail{HaveFlags: true}, false, false},
		{"sync root", Detail{HaveExt: true, ExtFlags: efIsSyncRoot | efMayShareBlocks}, false, true},
		{"ext not returned", Detail{ExtFlags: efIsSyncRoot}, false, false},
	}
	for _, c := range cases {
		if got := c.d.Dataless(); got != c.dataless {
			t.Errorf("%s: Dataless %v", c.name, got)
		}
		if got := c.d.SyncRoot(); got != c.syncRoot {
			t.Errorf("%s: SyncRoot %v", c.name, got)
		}
	}
}

func TestDetailSharesBlocksAndFrees(t *testing.T) {
	file := func(nlink uint32, alloc, priv int64, ext uint64) Detail {
		return Detail{Type: unix.S_IFREG, HaveFile: true, Nlink: nlink, Alloc: alloc, Private: priv, HavePrivate: true, HaveExt: true, ExtFlags: ext}
	}
	cases := []struct {
		name   string
		d      Detail
		shares Sharing
		frees  int64
		known  bool
	}{
		{"plain file", file(1, 4096, 4096, 0), SharesNone, 4096, true},
		{"full clone", file(1, 4096, 0, efMayShareBlocks|efSharesAllBlocks), SharesAll, 0, true},
		{"changed clone", file(1, 4096, 1024, efMayShareBlocks), SharesSome, 1024, true},
		{"hard linked", file(2, 4096, 4096, 0), SharesNone, 0, true},
		{"clone with a hard link", file(2, 4096, 0, efMayShareBlocks|efSharesAllBlocks), SharesAll, 0, true},
		{"sparse", file(1, 4096, 4096, efIsSparse), SharesNone, 4096, true},
		// Held by a local snapshot: no sharing flag, but the private size is less.
		{"held by a snapshot", file(1, 8192, 0, 0), SharesNone, 0, true},
		{"folder", Detail{Type: unix.S_IFDIR, HaveExt: true}, SharesNone, 0, true},
		{"dataless", Detail{Type: unix.S_IFREG, HaveFile: true, Nlink: 1, Alloc: 8192, HaveFlags: true, Flags: unix.SF_DATALESS}, SharesUnknown, 0, true},
		{"no extended attributes", Detail{Type: unix.S_IFREG, HaveFile: true, Nlink: 1, Alloc: 8192}, SharesUnknown, 0, false},
		{"flags but no private size, may share", Detail{Type: unix.S_IFREG, HaveFile: true, Nlink: 1, Alloc: 8192, HaveExt: true, ExtFlags: efMayShareBlocks}, SharesSome, 0, false},
		{"flags but no private size, no sharing", Detail{Type: unix.S_IFREG, HaveFile: true, Nlink: 1, Alloc: 8192, HaveExt: true}, SharesNone, 8192, true},
		{"no file attributes", Detail{Type: unix.S_IFREG, HaveExt: true}, SharesNone, 0, false},
	}
	for _, c := range cases {
		if got := c.d.SharesBlocks(); got != c.shares {
			t.Errorf("%s: SharesBlocks %v, want %v", c.name, got, c.shares)
		}
		if got, known := c.d.Frees(); got != c.frees || known != c.known {
			t.Errorf("%s: Frees %d, %v, want %d, %v", c.name, got, known, c.frees, c.known)
		}
	}
	if !file(1, 4096, 4096, efIsSparse).Sparse() {
		t.Error("Sparse is false for a sparse file")
	}
}

func TestDetailCloneSharesBlocks(t *testing.T) {
	dir := realDir(t)
	randomFile(t, filepath.Join(dir, "orig.bin"), 1<<20)
	if err := unix.Clonefile(filepath.Join(dir, "orig.bin"), filepath.Join(dir, "clone.bin"), 0); err != nil {
		t.Skipf("no clones on this volume: %v", err)
	}
	randomFile(t, filepath.Join(dir, "plain.bin"), 1<<20)
	// A copy that was written separately, with the same content.
	if err := os.WriteFile(filepath.Join(dir, "copy.bin"), mustRead(t, filepath.Join(dir, "orig.bin")), 0o644); err != nil {
		t.Fatal(err)
	}
	m := detailMap(t, dir)
	o, c, cp := m["orig.bin"], m["clone.bin"], m["copy.bin"]
	if o.SharesBlocks() != SharesAll || c.SharesBlocks() != SharesAll {
		t.Errorf("sharing: origin %v, clone %v, want both all", o.SharesBlocks(), c.SharesBlocks())
	}
	if o.CloneID == 0 || o.CloneID != c.CloneID {
		t.Errorf("clone ids: %d and %d", o.CloneID, c.CloneID)
	}
	of, ok1 := o.Frees()
	cf, ok2 := c.Frees()
	if o.Private != 0 || c.Private != 0 || of != 0 || cf != 0 || !ok1 || !ok2 {
		t.Errorf("private sizes: %d and %d, frees %d and %d", o.Private, c.Private, of, cf)
	}
	if f, ok := cp.Frees(); cp.SharesBlocks() != SharesNone || cp.CloneID == o.CloneID || f != cp.Alloc || !ok || cp.Alloc == 0 {
		t.Errorf("a separate copy: %+v", cp)
	}
}

func TestDetailHardLinkFreesNothing(t *testing.T) {
	dir := realDir(t)
	randomFile(t, filepath.Join(dir, "solo.bin"), 1<<16)
	if err := os.Link(filepath.Join(dir, "solo.bin"), filepath.Join(dir, "solo-link.bin")); err != nil {
		t.Fatal(err)
	}
	m := detailMap(t, dir)
	for _, n := range []string{"solo.bin", "solo-link.bin"} {
		e := m[n]
		f, ok := e.Frees()
		if e.Nlink != 2 || f != 0 || !ok || e.Private != e.Alloc {
			t.Errorf("%s: links %d, frees %d, private %d, alloc %d", n, e.Nlink, f, e.Private, e.Alloc)
		}
	}
	if m["solo.bin"].Ino != m["solo-link.bin"].Ino {
		t.Error("the two names have different inodes")
	}
}

func TestDetailSparseFile(t *testing.T) {
	dir := realDir(t)
	f, err := os.Create(filepath.Join(dir, "sparse.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte{1}, 64<<20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	e := detailMap(t, dir)["sparse.bin"]
	if e.Size < 64<<20 || e.Alloc >= e.Size {
		t.Errorf("sparse: size %d, alloc %d", e.Size, e.Alloc)
	}
	if !e.Sparse() {
		t.Skipf("this volume does not flag sparse files (ext flags %x)", e.ExtFlags)
	}
}

func TestDetailRecordsOfOtherSpecsAreRefused(t *testing.T) {
	// A record that holds an attribute the call did not ask for would shift
	// every offset after it, so the base parser refuses a detail record.
	dir := realDir(t)
	write(t, filepath.Join(dir, "a"), 1)
	d := openRoot(t, dir)
	fd, err := d.reopen()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	buf := make([]byte, 64<<10)
	n, err := bulkCallSpec(fd, buf, detailSpec)
	if err != nil || n != 1 {
		t.Fatalf("bulkCallSpec: %d, %v", n, err)
	}
	if _, _, ok := parseRecord(buf); ok {
		t.Error("the base parser accepted a detail record")
	}
	if _, _, ok := parseRecordSpec(buf, detailSpec); !ok {
		t.Error("the detail parser refused its own record")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Process policy tests.

func recordCalls(t *testing.T) *[][4]int {
	t.Helper()
	var calls [][4]int
	cur := map[int]int{}
	prev, prevErr := policyCall, policyErr
	policyCall = func(cmd, scope, iotype, policy int) (int, error) {
		calls = append(calls, [4]int{cmd, scope, iotype, policy})
		if cmd == iopolCmdSet {
			cur[iotype] = policy
			return policy, nil
		}
		return cur[iotype], nil
	}
	policyOnce, policyErr = sync.Once{}, nil
	t.Cleanup(func() { policyCall, policyOnce, policyErr = prev, sync.Once{}, prevErr })
	return &calls
}

func TestApplyProcessPoliciesSetsBothOnceForTheProcess(t *testing.T) {
	calls := recordCalls(t)
	for i := 0; i < 3; i++ {
		if err := ApplyProcessPolicies(); err != nil {
			t.Fatal(err)
		}
	}
	want := [][4]int{
		{iopolCmdSet, iopolScopeProcess, iopolTypeMaterializeDataless, iopolMaterializeDatalessOff},
		{iopolCmdGet, iopolScopeProcess, iopolTypeMaterializeDataless, 0},
		{iopolCmdSet, iopolScopeProcess, iopolTypeATimeUpdates, iopolATimeUpdatesOff},
		{iopolCmdGet, iopolScopeProcess, iopolTypeATimeUpdates, 0},
	}
	if len(*calls) != len(want) {
		t.Fatalf("calls: %v", *calls)
	}
	for i := range want {
		if (*calls)[i] != want[i] {
			t.Errorf("call %d: %v, want %v", i, (*calls)[i], want[i])
		}
	}
	for _, c := range *calls {
		if c[1] != iopolScopeProcess {
			t.Errorf("a call used scope %d, only the process scope is safe", c[1])
		}
	}
}

func TestApplyProcessPoliciesFailsWhenAPolicyDoesNotTake(t *testing.T) {
	prev := policyCall
	policyCall = func(cmd, scope, iotype, policy int) (int, error) {
		if cmd == iopolCmdGet {
			return 2, nil // still on
		}
		return policy, nil
	}
	policyOnce, policyErr = sync.Once{}, nil
	t.Cleanup(func() { policyCall, policyOnce, policyErr = prev, sync.Once{}, nil })
	err := ApplyProcessPolicies()
	if err == nil || !strings.Contains(err.Error(), "materialize") {
		t.Fatalf("error: %v", err)
	}
	if again := ApplyProcessPolicies(); again == nil {
		t.Error("the second call forgot the failure")
	}
}

// TestRealProcessPolicies runs the real calls in a child process, so that the
// test binary's own policies are not changed, and reads both back.
func TestRealProcessPolicies(t *testing.T) {
	if os.Getenv("FSX_POLICY_CHILD") == "1" {
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRealProcessPoliciesChild$", "-test.v")
	cmd.Env = append(os.Environ(), "FSX_POLICY_CHILD=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("child: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "PASS") {
		t.Fatalf("child did not pass:\n%s", out.String())
	}
}

func TestRealProcessPoliciesChild(t *testing.T) {
	if os.Getenv("FSX_POLICY_CHILD") != "1" {
		t.Skip("runs only as the child of TestRealProcessPolicies")
	}
	if err := ApplyProcessPolicies(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ typ, want int }{
		{iopolTypeMaterializeDataless, iopolMaterializeDatalessOff},
		{iopolTypeATimeUpdates, iopolATimeUpdatesOff},
	} {
		got, err := realPolicyCall(iopolCmdGet, iopolScopeProcess, c.typ, 0)
		if err != nil || got != c.want {
			t.Errorf("type %d: policy %d, %v, want %d", c.typ, got, err, c.want)
		}
	}
}

// The real-file tests below need the system to say what it says in research
// section 5.2; the synthetic ones need nothing.

func TestDetailCloneWhoseSiblingWasDeletedFreesItsFullSize(t *testing.T) {
	dir := realDir(t)
	randomFile(t, filepath.Join(dir, "orig.bin"), 1<<20)
	if err := unix.Clonefile(filepath.Join(dir, "orig.bin"), filepath.Join(dir, "clone.bin"), 0); err != nil {
		t.Skipf("no clones on this volume: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "orig.bin")); err != nil {
		t.Fatal(err)
	}
	e := detailMap(t, dir)["clone.bin"]
	if f, ok := e.Frees(); !ok || f != e.Alloc || f == 0 {
		t.Errorf("a clone alone: frees %d, %v, allocated %d, private %d, ext %x", f, ok, e.Alloc, e.Private, e.ExtFlags)
	}
}

func TestDetailCloneWithAHardLinkFreesNothing(t *testing.T) {
	dir := realDir(t)
	randomFile(t, filepath.Join(dir, "orig.bin"), 1<<20)
	if err := unix.Clonefile(filepath.Join(dir, "orig.bin"), filepath.Join(dir, "clone.bin"), 0); err != nil {
		t.Skipf("no clones on this volume: %v", err)
	}
	if err := os.Link(filepath.Join(dir, "clone.bin"), filepath.Join(dir, "clone-link.bin")); err != nil {
		t.Fatal(err)
	}
	e := detailMap(t, dir)["clone.bin"]
	if f, ok := e.Frees(); e.Nlink != 2 || f != 0 || !ok {
		t.Errorf("a clone with a hard link: links %d, frees %d, %v", e.Nlink, f, ok)
	}
}

func TestListDetailOverSeveralBatches(t *testing.T) {
	dir := realDir(t)
	const n = 3000
	for i := 0; i < n; i++ {
		name := filepath.Join(dir, "a-long-enough-name-to-fill-the-batches-"+strconv.Itoa(i))
		if err := os.WriteFile(name, []byte{1}, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := openRoot(t, dir)
	// A small buffer would be used if the code allowed one; the real buffer is
	// 128 KiB, and 3,000 records of this size do not fit in it, so the call is
	// repeated.
	plain, err := d.List()
	if err != nil {
		t.Fatal(err)
	}
	det, err := d.ListDetail()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != n || len(det) != n {
		t.Fatalf("List %d, ListDetail %d, want %d", len(plain), len(det), n)
	}
	for i := range plain {
		if plain[i].Name != det[i].Name || plain[i].Type != det[i].Type || det[i].Unreadable {
			t.Fatalf("entry %d: %+v against %+v", i, plain[i], det[i])
		}
	}
}

// record builds one packed record in the layout of parseRecordSpec.
type recSpec struct {
	returnedExt uint32 // fork bits the record says it holds
	haveExt     bool   // write the extended values
	haveFlags   bool
}

func buildRecord(rs recSpec) []byte {
	var b []byte
	u32 := func(v uint32) { b = append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24)) }
	u64 := func(v uint64) { u32(uint32(v)); u32(uint32(v >> 32)) }
	common := uint32(unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_NAME | unix.ATTR_CMN_DEVID | unix.ATTR_CMN_OBJTYPE |
		unix.ATTR_CMN_MODTIME | unix.ATTR_CMN_FILEID | unix.ATTR_CMN_ADDEDTIME)
	if rs.haveFlags {
		common |= unix.ATTR_CMN_FLAGS
	}
	file := uint32(reqFile)
	u32(0) // length, patched below
	u32(common)
	u32(0)
	u32(0)
	u32(file)
	u32(rs.returnedExt)
	nameAt := len(b)
	u32(0) // name offset, patched
	u32(2) // name length with the NUL
	u32(1) // device
	u32(vREG)
	u64(1)
	u64(0) // mtime
	if rs.haveFlags {
		u32(0)
	}
	u64(7) // file id
	u64(1)
	u64(0) // added
	u32(1) // links
	u64(4096)
	u64(10)
	if rs.haveExt {
		if rs.returnedExt&attrCmnextPrivateSize != 0 {
			u64(4096)
		}
		if rs.returnedExt&attrCmnextCloneID != 0 {
			u64(9)
		}
		if rs.returnedExt&attrCmnextExtFlags != 0 {
			u64(0)
		}
		if rs.returnedExt&0x1000 != 0 {
			u32(2)
		}
	}
	off := len(b) - nameAt
	b = append(b, 'a', 0, 0, 0)
	b[nameAt], b[nameAt+1], b[nameAt+2], b[nameAt+3] = byte(off), byte(off>>8), byte(off>>16), byte(off>>24)
	n := uint32(len(b))
	b[0], b[1], b[2], b[3] = byte(n), byte(n>>8), byte(n>>16), byte(n>>24)
	return b
}

func TestParseRecordSpecSyntheticRecords(t *testing.T) {
	all := uint32(attrCmnextPrivateSize | attrCmnextCloneID | attrCmnextExtFlags)
	r, _, ok := parseRecordSpec(buildRecord(recSpec{returnedExt: all, haveExt: true, haveFlags: true}), detailSpec)
	if !ok || !r.haveExt || !r.haveFlags || !r.haveClone || !r.havePrivate || r.cloneID != 9 || r.private != 4096 {
		t.Fatalf("a full record: %+v ok=%v", r, ok)
	}
	// A record with no extended bits and no flags: nothing is guessed.
	r, _, ok = parseRecordSpec(buildRecord(recSpec{}), detailSpec)
	if !ok {
		t.Fatal("a record without the optional attributes was refused")
	}
	d := detailOf(r)
	if d.HaveFlags || d.HaveExt || d.HavePrivate || d.HaveClone || d.Dataless() || d.SharesBlocks() != SharesUnknown {
		t.Errorf("optional attributes appeared from nowhere: %+v", d)
	}
	if f, known := d.Frees(); known || f != 0 {
		t.Errorf("Frees %d, %v for a file with no extended attributes, want unknown", f, known)
	}
}

func TestParseRecordSpecRefusesAnExtendedBitThatWasNotAsked(t *testing.T) {
	// The clone count (0x1000) was not asked: its value would shift nothing here,
	// but a record that holds more than was asked is not trusted.
	rec := buildRecord(recSpec{returnedExt: attrCmnextPrivateSize | attrCmnextCloneID | attrCmnextExtFlags | 0x1000, haveExt: true})
	if _, _, ok := parseRecordSpec(rec, detailSpec); ok {
		t.Error("a record with an extended bit that was not asked was accepted")
	}
	// The same record is fine for a call that asked for it.
	wider := detailSpec
	wider.fork |= 0x1000
	if _, _, ok := parseRecordSpec(rec, wider); !ok {
		t.Error("the wider spec refused its own record")
	}
}

func TestParseDetailRecordCutAtEveryLength(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "f"), 10)
	d := openRoot(t, root)
	fd, err := d.reopen()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	buf := make([]byte, 4096)
	n, err := bulkCallSpec(fd, buf, detailSpec)
	if err != nil || n == 0 {
		t.Fatalf("bulkCallSpec: %d, %v", n, err)
	}
	_, length, ok := parseRecordSpec(buf, detailSpec)
	if !ok {
		t.Fatal("real record not parsed")
	}
	for cut := 0; cut < length; cut++ {
		if _, _, ok := parseRecordSpec(buf[:cut], detailSpec); ok {
			t.Errorf("accepted a record cut to %d of %d bytes", cut, length)
		}
	}
	// The synthetic record too.
	rec := buildRecord(recSpec{returnedExt: attrCmnextPrivateSize | attrCmnextCloneID | attrCmnextExtFlags, haveExt: true, haveFlags: true})
	for cut := 0; cut < len(rec); cut++ {
		if _, _, ok := parseRecordSpec(rec[:cut], detailSpec); ok {
			t.Errorf("accepted a synthetic record cut to %d of %d bytes", cut, len(rec))
		}
	}
}

func TestApplyProcessPoliciesIgnoresTheOrigBit(t *testing.T) {
	prev := policyCall
	policyCall = func(cmd, scope, iotype, policy int) (int, error) {
		if cmd == iopolCmdGet {
			return 1 | 4, nil // off, with the ORIG bit set
		}
		return policy, nil
	}
	policyOnce, policyErr = sync.Once{}, nil
	t.Cleanup(func() { policyCall, policyOnce, policyErr = prev, sync.Once{}, nil })
	if err := ApplyProcessPolicies(); err != nil {
		t.Fatalf("a set ORIG bit failed the read-back: %v", err)
	}
}

// AddedTime reads through the folder's handle what the bulk listing returns, and
// does not follow a link.
func TestAddedTimeMatchesTheListingAndDoesNotFollowLinks(t *testing.T) {
	dir := realDir(t)
	write(t, filepath.Join(dir, "a.bin"), 100)
	write(t, filepath.Join(dir, "sub", "x"), 1)
	if err := os.Symlink("a.bin", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	m := detailMap(t, dir)
	d := openRoot(t, dir)
	for _, name := range []string{"a.bin", "sub", "link"} {
		got, have, err := d.AddedTime(name)
		if err != nil || !have {
			t.Fatalf("%s: %v %v", name, have, err)
		}
		if !got.Equal(m[name].Added) {
			t.Errorf("%s: added %v, the listing says %v", name, got, m[name].Added)
		}
	}
	// Replace the file with a new one of the same name: a new date added.
	old, _, _ := d.AddedTime("a.bin")
	time.Sleep(20 * time.Millisecond)
	if err := os.Remove(filepath.Join(dir, "a.bin")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "a.bin"), 100)
	if now, _, _ := d.AddedTime("a.bin"); !now.After(old) {
		t.Errorf("a file made again was added at %v, not after %v", now, old)
	}
	if _, _, err := d.AddedTime("missing"); !os.IsNotExist(err) && !errorsIsENOENT(err) {
		t.Errorf("a missing name gave %v", err)
	}
	if _, _, err := d.AddedTime("a/b"); err == nil {
		t.Error("a name with a slash must be refused")
	}
}

func errorsIsENOENT(err error) bool {
	pe, ok := err.(*os.PathError)
	return ok && pe.Err == unix.ENOENT
}
