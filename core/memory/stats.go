// Package memory reads how the Mac's memory is used and which apps use the
// most of it. Reading changes nothing. Quitting an app and freeing memory are
// calls of their own.
package memory

import (
	"errors"
	"fmt"
)

// Pressure levels, as the kernel reports them through
// kern.memorystatus_vm_pressure_level (1, 2 and 4).
const (
	PressureNormal   = "normal"
	PressureWarning  = "warning"
	PressureCritical = "critical"
	PressureUnknown  = "unknown"
)

// Raw holds the figures exactly as the kernel gave them: page counts from one
// host_statistics64(HOST_VM_INFO64) call and the sizes from sysctl.
type Raw struct {
	PageSize   uint64 // bytes, from the kernel; never assumed
	Installed  uint64 // hw.memsize, bytes
	Internal   uint64 // internal_page_count
	Purgeable  uint64 // purgeable_count
	Wired      uint64 // wire_count
	Compressor uint64 // compressor_page_count
	External   uint64 // external_page_count
	Free       uint64 // free_count
	SwapUsed   uint64 // vm.swapusage, bytes
	SwapTotal  uint64 // vm.swapusage, bytes
	Level      int    // kern.memorystatus_vm_pressure_level, or -1 when unreadable
}

// Stats is the memory picture of one moment. All sizes are bytes.
//
// The fields are named after Activity Monitor's, but Apple publishes no
// formulas. These are the widely used community formulas, checked against one
// Mac, not Apple's own definitions:
//
//	App        = (internal_page_count - purgeable_count) * page size
//	Wired      = wire_count * page size
//	Compressed = compressor_page_count * page size
//	Used       = App + Wired + Compressed
//	Cached     = (external_page_count + purgeable_count) * page size
//	Free       = free_count * page size
type Stats struct {
	Installed  uint64 `json:"installed"`
	App        uint64 `json:"app"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	Cached     uint64 `json:"cached"`
	Free       uint64 `json:"free"`
	Used       uint64 `json:"used"`
	SwapUsed   uint64 `json:"swap_used"`
	SwapTotal  uint64 `json:"swap_total"`
	Pressure   string `json:"pressure"`
	PageSize   uint64 `json:"page_size"`
}

// statsFrom turns raw page counts into Stats. It touches nothing but its
// argument, so it can be tested with recorded numbers. A zero page size or a
// zero installed size is an error, never a guess.
func statsFrom(r Raw) (Stats, error) {
	if r.PageSize == 0 {
		return Stats{}, errors.New("memory: the page size is zero")
	}
	if r.Installed == 0 {
		return Stats{}, errors.New("memory: the installed memory is zero")
	}
	// Purgeable pages are counted inside the internal ones. Never let a
	// race between the two reads make the difference negative.
	app := uint64(0)
	if r.Internal > r.Purgeable {
		app = r.Internal - r.Purgeable
	}
	s := Stats{
		Installed:  r.Installed,
		App:        app * r.PageSize,
		Wired:      r.Wired * r.PageSize,
		Compressed: r.Compressor * r.PageSize,
		Cached:     (r.External + r.Purgeable) * r.PageSize,
		Free:       r.Free * r.PageSize,
		SwapUsed:   r.SwapUsed,
		SwapTotal:  r.SwapTotal,
		Pressure:   pressureName(r.Level),
		PageSize:   r.PageSize,
	}
	s.Used = s.App + s.Wired + s.Compressed
	return s, nil
}

func pressureName(level int) string {
	switch level {
	case 1:
		return PressureNormal
	case 2:
		return PressureWarning
	case 4:
		return PressureCritical
	}
	return PressureUnknown
}

// String is for logs and tests.
func (s Stats) String() string {
	return fmt.Sprintf("used %d of %d (app %d, wired %d, compressed %d), cached %d, free %d, swap %d/%d, %s",
		s.Used, s.Installed, s.App, s.Wired, s.Compressed, s.Cached, s.Free, s.SwapUsed, s.SwapTotal, s.Pressure)
}
