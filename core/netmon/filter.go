package netmon

// FilterInsn is one classic BPF instruction, as struct bpf_insn.
type FilterInsn struct {
	Code   uint16
	Jt, Jf uint8
	K      uint32
}

// FilterSnapLen is what the filter keeps of an accepted packet.
const FilterSnapLen = 2048

// Classic BPF codes the filter uses.
const (
	bpfLdWAbs = 0x20 // A = word at [k]
	bpfLdHAbs = 0x28 // A = half word at [k]
	bpfLdBAbs = 0x30 // A = byte at [k]
	bpfLdHInd = 0x48 // A = half word at [x+k]
	bpfLdLen  = 0x80 // A = length of the packet
	bpfLdxMsh = 0xb1 // X = 4*([k]&0xf)
	bpfAddK   = 0x04 // A += k
	bpfTax    = 0x07 // X = A
	bpfJeqK   = 0x15 // A == k
	bpfJgeX   = 0x3d // A >= X
	bpfJsetK  = 0x45 // A & k != 0
	bpfRetK   = 0x06 // return k
	labelNext = -1   // fall through to the next instruction
	labelDrop = -2
	labelTake = -3
)

// asm is a filter being written: instructions whose jumps name labels, which
// done turns into offsets.
type asm struct {
	insns  []FilterInsn
	jt, jf []int
	labels map[int]int
}

func (a *asm) op(code uint16, k uint32) { a.jump(code, k, labelNext, labelNext) }

func (a *asm) jump(code uint16, k uint32, jt, jf int) {
	a.insns = append(a.insns, FilterInsn{Code: code, K: k})
	a.jt = append(a.jt, jt)
	a.jf = append(a.jf, jf)
}

func (a *asm) label(l int) { a.labels[l] = len(a.insns) }

// done adds the two returns and resolves the jumps; false if one does not fit
// in 8 bits or goes backwards.
func (a *asm) done() ([]FilterInsn, bool) {
	a.label(labelDrop)
	a.op(bpfRetK, 0)
	a.label(labelTake)
	a.op(bpfRetK, FilterSnapLen)
	off := func(i, l int) (uint8, bool) {
		if l == labelNext {
			return 0, true
		}
		at, ok := a.labels[l]
		d := at - i - 1
		if !ok || d < 0 || d > 255 {
			return 0, false
		}
		return uint8(d), true
	}
	for i := range a.insns {
		jt, ok1 := off(i, a.jt[i])
		jf, ok2 := off(i, a.jf[i])
		if !ok1 || !ok2 {
			return nil, false
		}
		a.insns[i].Jt, a.insns[i].Jf = jt, jf
	}
	return a.insns, true
}

// Filter is the fixed capture program of the name reader for a link type.
// It accepts, cut to FilterSnapLen bytes, exactly: IPv4
// that is not a later fragment, or IPv6 whose next header is TCP or UDP;
// whose packet holds the whole IP length; carrying UDP or TCP from or to port
// 53, or TCP to port 443. Everything else returns 0. On Ethernet the same
// holds for a frame with exactly one 802.1Q tag (0x8100), checked behind the
// tag; a frame with a second tag, or any other type inside the tag, returns 0.
// Only Ethernet and the loopback (null) link are read; any other link type
// gives false.
func Filter(linkType int) ([]FilterInsn, bool) {
	a := &asm{labels: map[int]int{}}
	const (
		tagged = 100 // the labels of the tagged copy are these plus the plain ones
		vlan   = 1000
	)
	const (
		v4 = iota + 1
		v4Head
		v4TCP
		v6
		v6Head
		v6TCP
	)
	// ip writes the checks for an IP packet that starts l bytes into the
	// frame. Its labels are moved by base so that two copies can stand in one
	// program.
	ip := func(l uint32, base int) {
		a.label(v4 + base)
		a.op(bpfLdBAbs, l+9) // protocol
		a.jump(bpfJeqK, 17, v4Head+base, labelNext)
		a.jump(bpfJeqK, 6, v4Head+base, labelDrop)
		a.label(v4Head + base)
		a.op(bpfLdHAbs, l+6)
		a.jump(bpfJsetK, 0x1FFF, labelDrop, labelNext) // a later fragment
		a.op(bpfLdHAbs, l+2)                           // total length
		a.op(bpfAddK, l)
		a.op(bpfTax, 0)
		a.op(bpfLdLen, 0)
		a.jump(bpfJgeX, 0, labelNext, labelDrop) // the packet holds the whole IP length
		a.op(bpfLdxMsh, l)
		a.op(bpfLdHInd, l) // source port
		a.jump(bpfJeqK, portDNS, labelTake, labelNext)
		a.op(bpfLdHInd, l+2) // destination port
		a.jump(bpfJeqK, portDNS, labelTake, labelNext)
		a.jump(bpfJeqK, portHTTPS, v4TCP+base, labelDrop)
		a.label(v4TCP + base)
		a.op(bpfLdBAbs, l+9)
		a.jump(bpfJeqK, 6, labelTake, labelDrop)

		a.label(v6 + base)
		a.op(bpfLdBAbs, l+6) // next header
		a.jump(bpfJeqK, 17, v6Head+base, labelNext)
		a.jump(bpfJeqK, 6, v6Head+base, labelDrop)
		a.label(v6Head + base)
		a.op(bpfLdHAbs, l+4) // payload length
		a.op(bpfAddK, l+40)
		a.op(bpfTax, 0)
		a.op(bpfLdLen, 0)
		a.jump(bpfJgeX, 0, labelNext, labelDrop)
		a.op(bpfLdHAbs, l+40)
		a.jump(bpfJeqK, portDNS, labelTake, labelNext)
		a.op(bpfLdHAbs, l+42)
		a.jump(bpfJeqK, portDNS, labelTake, labelNext)
		a.jump(bpfJeqK, portHTTPS, v6TCP+base, labelDrop)
		a.label(v6TCP + base)
		a.op(bpfLdBAbs, l+6)
		a.jump(bpfJeqK, 6, labelTake, labelDrop)
	}

	switch linkType {
	case DLT_EN10MB:
		a.op(bpfLdHAbs, 12)
		a.jump(bpfJeqK, 0x0800, v4, labelNext)
		a.jump(bpfJeqK, 0x86DD, v6, labelNext)
		a.jump(bpfJeqK, 0x8100, vlan, labelDrop)
		ip(14, 0)
		// One tag: the type inside is at 16 and the IP packet at 18. A second
		// tag has another type there and is dropped.
		a.label(vlan)
		a.op(bpfLdHAbs, 16)
		a.jump(bpfJeqK, 0x0800, v4+tagged, labelNext)
		a.jump(bpfJeqK, 0x86DD, v6+tagged, labelDrop)
		ip(18, tagged)
	case DLT_NULL:
		// The family is a word in host order: little-endian on every supported Mac.
		a.op(bpfLdWAbs, 0)
		a.jump(bpfJeqK, 0x02000000, v4, labelNext) // AF_INET
		a.jump(bpfJeqK, 0x18000000, v6, labelNext) // AF_INET6 on the BSDs
		a.jump(bpfJeqK, 0x1C000000, v6, labelNext)
		a.jump(bpfJeqK, 0x1E000000, v6, labelDrop) // AF_INET6 on macOS
		ip(4, 0)
	default:
		return nil, false
	}
	return a.done()
}
