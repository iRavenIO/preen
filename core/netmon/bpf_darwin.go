//go:build darwin

package netmon

import (
	"errors"
	"net"
	"net/netip"
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The real capture device: one /dev/bpf node, opened read-only, bound to one
// interface, with the fixed filter of Filter. It is never put in promiscuous
// mode and never written to. Only the root helper can open it.

// bpfBufWant is the buffer length asked of the kernel; the device keeps what
// the kernel gives.
const bpfBufWant = 1 << 20

// biocSExtHdr is BIOCSEXTHDR, _IOW('B', 124, u_int) of net/bpf_private.h.
const biocSExtHdr = 0x8004427c

// bpfDevices is how many /dev/bpf nodes are tried.
const bpfDevices = 256

type bpfDevice struct {
	fd     int
	link   int
	buflen int
	ext    bool // records carry the extended header, with the direction
}

// DefaultOpener opens the real capture device of an interface.
func DefaultOpener() Opener { return openBPF }

func openBPF(iface string) (Device, error) {
	if iface == "" || len(iface) >= unix.IFNAMSIZ {
		return nil, errors.New("the interface name does not fit")
	}
	fd := -1
	for i := 0; i < bpfDevices && fd < 0; i++ {
		f, err := unix.Open("/dev/bpf"+strconv.Itoa(i), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		switch {
		case err == nil:
			fd = f
		case errors.Is(err, unix.EBUSY):
		case errors.Is(err, unix.ENOENT):
			return nil, errors.New("no capture device is free")
		default:
			return nil, err
		}
	}
	if fd < 0 {
		return nil, errors.New("no capture device is free")
	}
	d := &bpfDevice{fd: fd}
	if err := d.setup(iface); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return d, nil
}

func (d *bpfDevice) setup(iface string) error {
	// The buffer length is set before the interface; the kernel may give less.
	_ = unix.IoctlSetPointerInt(d.fd, unix.BIOCSBLEN, bpfBufWant)
	n, err := unix.IoctlGetInt(d.fd, unix.BIOCGBLEN)
	if err != nil {
		return err
	}
	d.buflen = n
	var ifr [32]byte // struct ifreq: the name, then a union not used here
	copy(ifr[:unix.IFNAMSIZ-1], iface)
	if err := bpfIoctl(d.fd, unix.BIOCSETIF, unsafe.Pointer(&ifr[0])); err != nil {
		return err
	}
	if err := unix.IoctlSetPointerInt(d.fd, unix.BIOCIMMEDIATE, 1); err != nil {
		return err
	}
	// The extended header says which way a frame went. A kernel that refuses
	// it gives the ordinary one, and the question match alone holds.
	d.ext = unix.IoctlSetPointerInt(d.fd, biocSExtHdr, 1) == nil
	link, err := unix.IoctlGetInt(d.fd, unix.BIOCGDLT)
	if err != nil {
		return err
	}
	d.link = link
	prog, ok := Filter(link)
	if !ok {
		return errors.New("the link type " + strconv.Itoa(link) + " is not read")
	}
	insns := make([]unix.BpfInsn, len(prog))
	for i, in := range prog {
		insns[i] = unix.BpfInsn{Code: in.Code, Jt: in.Jt, Jf: in.Jf, K: in.K}
	}
	p := unix.BpfProgram{Len: uint32(len(insns)), Insns: &insns[0]}
	// BIOCSETF also drops what was captured before the filter was set.
	err = bpfIoctl(d.fd, unix.BIOCSETF, unsafe.Pointer(&p))
	runtime.KeepAlive(insns)
	if err != nil {
		return err
	}
	tv := unix.Timeval{Sec: 1} // a read ends after a second, so a loop can stop
	return bpfIoctl(d.fd, unix.BIOCSRTIMEOUT, unsafe.Pointer(&tv))
}

// bpfIoctl is the one system call of the file: an ioctl that sets a BPF option.
func bpfIoctl(fd int, req uint, arg unsafe.Pointer) error {
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// Read reads one buffer of records. No packet within the timeout is 0 bytes
// and no error.
func (d *bpfDevice) Read(buf []byte) (int, error) {
	n, err := unix.Read(d.fd, buf)
	if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (d *bpfDevice) ExtendedHeader() bool { return d.ext }
func (d *bpfDevice) LinkType() int        { return d.link }
func (d *bpfDevice) BufLen() int          { return d.buflen }
func (d *bpfDevice) Close() error         { return unix.Close(d.fd) }

// DefaultIfaces lists the interfaces that are up, with their addresses.
func DefaultIfaces() []Iface {
	list, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []Iface
	for _, ifc := range list {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		i := Iface{Name: ifc.Name, MAC: ifc.HardwareAddr, Loopback: ifc.Flags&net.FlagLoopback != 0}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if x, ok := netip.AddrFromSlice(ip); ok {
				i.Addrs = append(i.Addrs, x.Unmap())
			}
		}
		if len(i.Addrs) > 0 {
			out = append(out, i)
		}
	}
	return out
}
