//go:build preentest

package control

import (
	"strconv"
	"unsafe"

	"github.com/iRavenIO/preen/core/procs"
)

type info = procs.Info

func unsafePtr(b *byte) unsafe.Pointer { return unsafe.Pointer(b) }

func itoa(n int) string { return strconv.Itoa(n) }
