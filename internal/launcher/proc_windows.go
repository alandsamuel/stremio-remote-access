package launcher

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

// defaultProcessRunning walks the process list with Toolhelp so no console window flashes.
func defaultProcessRunning() (bool, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, fmt.Errorf("launcher: process snapshot: %w", err)
	}
	defer syscall.CloseHandle(snapshot)

	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err = syscall.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
			return false, nil
		}
		return false, fmt.Errorf("launcher: process list: %w", err)
	}
	for {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, processName) {
			return true, nil
		}
		entry.Size = uint32(unsafe.Sizeof(entry))
		err = syscall.Process32Next(snapshot, &entry)
		if err != nil {
			if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
				return false, nil
			}
			return false, fmt.Errorf("launcher: process list: %w", err)
		}
	}
}
