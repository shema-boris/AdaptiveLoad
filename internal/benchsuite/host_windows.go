//go:build windows

package benchsuite

import (
	"os"
	"syscall"
	"unsafe"
)

func hostInfo() map[string]any {
	info := map[string]any{"processor": os.Getenv("PROCESSOR_IDENTIFIER")}
	// MEMORYSTATUSEX is eight bytes of header followed by seven uint64 fields.
	status := struct {
		size, load uint32
		values     [7]uint64
	}{}
	status.size = uint32(unsafe.Sizeof(status))
	call := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	if ok, _, _ := call.Call(uintptr(unsafe.Pointer(&status))); ok != 0 {
		info["physical_memory_bytes"] = status.values[0]
	}
	return info
}
