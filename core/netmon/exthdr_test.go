package netmon

import (
	"testing"
	"unsafe"
)

// The layout of struct bpf_hdr_ext in net/bpf_private.h of the SDK.
func TestExtendedHeaderLayout(t *testing.T) {
	var h bpfHdrExt
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"size", unsafe.Sizeof(h), 64},
		{"caplen", unsafe.Offsetof(h.Caplen), 8},
		{"datalen", unsafe.Offsetof(h.Datalen), 12},
		{"hdrlen", unsafe.Offsetof(h.Hdrlen), 16},
		{"complen", unsafe.Offsetof(h.Complen), 18},
		{"flags", unsafe.Offsetof(h.Flags), bpfExtFlagsAt},
		{"pid", unsafe.Offsetof(h.PID), 20},
		{"comm", unsafe.Offsetof(h.Comm), 24},
		{"pktflags", unsafe.Offsetof(h.Pktflags), 41},
		{"trace tag", unsafe.Offsetof(h.TraceTag), 42},
		{"comp gencnt", unsafe.Offsetof(h.CompGencnt), 60},
	} {
		if c.got != c.want {
			t.Errorf("%s is %d, want %d", c.name, c.got, c.want)
		}
	}
}

// A record too short to hold the flags has no direction and is not returned.
func TestSplitBPFExtendedNeedsTheFlags(t *testing.T) {
	short := bpfRec([]byte("abcdefgh"), 8)
	short[16], short[17] = 18, 0 // the ordinary header's least length
	if got := splitBPF(short, true); len(got) != 0 {
		t.Fatalf("%d records", len(got))
	}
}
