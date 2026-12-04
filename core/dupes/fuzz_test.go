package dupes

import (
	"context"
	"sort"
	"testing"

	"golang.org/x/sys/unix"
)

var fuzzSizes = []int64{1000, 2 * EdgeSize, 2*EdgeSize + 1, 3*EdgeSize + 5, 2*mib + 3}

// Mutation offsets chosen around the edges of the head and tail windows.
func fuzzFlip(kind byte, size int64) int64 {
	switch kind % 9 {
	case 0:
		return -1
	case 1:
		return 0
	case 2:
		return EdgeSize - 1
	case 3:
		return EdgeSize
	case 4:
		return size / 2
	case 5:
		return size - EdgeSize - 1
	case 6:
		return size - EdgeSize
	case 7:
		return size - 1
	}
	return size - 2
}

// FuzzGrouping checks Run against an oracle that compares whole contents. Each
// file takes 4 input bytes: size, pattern, flip, and a link/clone code.
func FuzzGrouping(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 4, 0})
	f.Add([]byte{3, 0, 2, 0, 3, 0, 3, 0, 3, 0, 0, 0})
	f.Add([]byte{2, 1, 5, 0, 2, 1, 6, 0, 2, 1, 7, 0, 2, 1, 0, 1, 2, 1, 0, 2})
	f.Add([]byte{4, 2, 0, 0, 4, 2, 0, 0, 4, 2, 4, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		fs := newFS(t)
		type spec struct {
			name   string
			size   int64
			body   body
			sum    [32]byte
			inode  uint64
			cloneN uint64
		}
		var specs []spec
		var cands []Candidate
		for i := 0; i+4 <= len(data) && len(specs) < 10; i += 4 {
			n := string(rune('a' + len(specs)))
			size := fuzzSizes[int(data[i])%len(fuzzSizes)]
			b := body{seed: data[i+1] % 3}
			if fl := fuzzFlip(data[i+2], size); fl >= 0 {
				b.flips = map[int64]byte{fl: 0x5a}
			}
			link := data[i+3]
			s := spec{name: n, size: size, body: b, inode: uint64(len(specs) + 1)}
			// code 1: hard link of an earlier file; code 2: clone of one.
			if len(specs) > 0 && link%4 == 1 {
				src := specs[int(link/4)%len(specs)]
				fs.files[n] = fs.files[src.name]
				s.size, s.body, s.inode = src.size, src.body, src.inode
			} else if len(specs) > 0 && link%4 == 2 {
				src := specs[int(link/4)%len(specs)]
				fs.add(n, s.inode, src.size, src.body)
				s.size, s.body = src.size, src.body
				s.cloneN = src.inode + 1000
				for j := range specs {
					if specs[j].inode == src.inode {
						specs[j].cloneN = s.cloneN
					}
				}
			} else {
				fs.add(n, s.inode, size, b)
			}
			s.sum = s.body.sum(s.size)
			specs = append(specs, s)
		}
		// Clone ids are set on the fake files, as fstat on the handle shows them,
		// then the candidates are made from them.
		for _, s := range specs {
			if s.cloneN != 0 {
				fs.setClone(s.cloneN, s.name)
			}
			cands = append(cands, fs.cand(s.name))
		}
		res, err := Run(context.Background(), cands, testOpts())
		if err != nil {
			t.Fatal(err)
		}
		// Oracle: first of each inode, grouped by size and content hash.
		type key struct {
			size int64
			sum  [32]byte
		}
		seen := map[uint64]bool{}
		want := map[key][]string{}
		for _, s := range specs {
			if s.size < 1000 || seen[s.inode] {
				continue
			}
			seen[s.inode] = true
			k := key{s.size, s.sum}
			want[k] = append(want[k], s.name)
		}
		var wantG []string
		for _, ns := range want {
			if len(ns) > 1 {
				wantG = append(wantG, join(ns))
			}
		}
		var gotG []string
		for _, g := range res.Groups {
			var ns []string
			for _, m := range g.Files {
				ns = append(ns, m.Tag.(string))
			}
			gotG = append(gotG, join(ns))
		}
		sort.Strings(wantG)
		sort.Strings(gotG)
		if len(wantG) != len(gotG) {
			t.Fatalf("want %v got %v", wantG, gotG)
		}
		for i := range wantG {
			if wantG[i] != gotG[i] {
				t.Fatalf("want %v got %v", wantG, gotG)
			}
		}
		// A size seen once is never read.
		count := map[int64]int{}
		for k, ns := range want {
			count[k.size] += len(ns)
		}
		onlyOne := true
		for _, c := range count {
			if c > 1 {
				onlyOne = false
			}
		}
		if onlyOne && fs.bytes != 0 {
			t.Fatalf("read %d bytes with no size shared", fs.bytes)
		}
	})
}

func join(ns []string) string {
	sort.Strings(ns)
	s := ""
	for _, n := range ns {
		s += n + ","
	}
	return s
}

// FuzzChangeDuringRead: every file has the same content; each input byte says
// whether and how the file changes, and at which offset the change fires. A
// file whose change fired is never in a group; files that did not change are
// grouped if there are two or more.
func FuzzChangeDuringRead(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{1, 0, 0, 0, 0})
	f.Add([]byte{2, 200, 0, 0})
	f.Add([]byte{3, 100, 4, 100, 5, 7})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 12 {
			data = data[:12]
		}
		fs := newFS(t)
		size := int64(3*EdgeSize + 5)
		var cands []Candidate
		for i := 0; i+1 < len(data)+1 && i < len(data); i += 2 {
			n := string(rune('a' + len(cands)))
			f := fs.add(n, uint64(len(cands)+1), size, body{seed: 1})
			kind := data[i] % 8
			var at int64
			if i+1 < len(data) {
				at = int64(data[i+1]) * size / 255
			}
			if kind != 0 {
				f.onRead = func(f *ffile, off, nn int64) {
					if f.fired || at < off || at >= off+nn {
						return
					}
					f.fired = true
					switch kind {
					case 1:
						f.body = body{seed: 2}
						f.st.Mtime = f.st.Mtime.Add(1)
					case 2:
						f.st.Mtime = f.st.Mtime.Add(1)
					case 3:
						f.st.Size++
					case 4:
						f.st.Size--
					case 5:
						f.st.Flags |= unix.SF_DATALESS
					case 6:
						f.st.Ino += 100
					case 7:
						f.st.Birth = f.st.Birth.Add(1)
					}
				}
			}
			cands = append(cands, fs.cand(n))
		}
		res, err := Run(context.Background(), cands, testOpts())
		if err != nil {
			t.Fatal(err)
		}
		inGroup := map[string]bool{}
		for _, g := range res.Groups {
			for _, m := range g.Files {
				inGroup[m.Tag.(string)] = true
			}
		}
		clean := 0
		for n, f := range fs.files {
			if f.fired && inGroup[n] {
				t.Fatalf("%s changed while read and is reported equal", n)
			}
			if !f.fired {
				clean++
			}
		}
		if clean >= 2 {
			for n, f := range fs.files {
				if !f.fired && !inGroup[n] {
					t.Fatalf("%s did not change and is missing from the group", n)
				}
			}
		}
	})
}
