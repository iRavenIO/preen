package netmon

// bpfHdrExt is struct bpf_hdr_ext of net/bpf_private.h (SDK, Kernel.framework
// headers), what a device gives with BIOCSEXTHDR. Only Flags is read; the
// struct is here so that a test holds its offset.
type bpfHdrExt struct {
	Sec, Usec   int32 // struct timeval32
	Caplen      uint32
	Datalen     uint32
	Hdrlen      uint16
	Complen     uint8
	Flags       uint8
	PID         int32
	Comm        [17]byte // MAXCOMLEN + 1
	Pktflags    uint8
	TraceTag    uint16
	Svc         uint32
	Flowid      uint32
	UnsentBytes uint32
	UnsentSnd   uint32
	CompGencnt  uint32
}

const (
	bpfExtFlagsAt = 19 // offset of bh_flags
	bpfExtDirOut  = 1  // BPF_HDR_EXT_FLAGS_DIR_OUT; DIR_IN is 0
)

// directed is a device whose records carry the extended header, so that each
// frame says whether the Mac sent it or received it.
type directed interface{ ExtendedHeader() bool }
