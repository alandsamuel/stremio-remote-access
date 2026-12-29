package launcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const webViewName = "msedgewebview2.exe"

// errNoSuchProcess is ERROR_INVALID_PARAMETER, the answer to opening an id that is not in use.
const errNoSuchProcess = syscall.Errno(87)

type process struct {
	id, parent uint32
	name       string
}

func defaultProcessRunning() (bool, error) {
	list, err := processes()
	return len(shellIDs(list)) > 0, err
}

// defaultStop ends Stremio and waits until its browser processes are gone too: a new Stremio
// would join a browser that is still open, and that one has no debug port.
// Asking the window to close is no use, because Stremio then only hides in the tray.
func defaultStop(ctx context.Context) error {
	list, err := processes()
	if err != nil {
		return err
	}
	shells := shellIDs(list)
	for id := range shells {
		if err := kill(id); err != nil {
			return fmt.Errorf("launcher: end Stremio: %w", err)
		}
	}
	for stillOpen(list, shells) {
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
		if list, err = processes(); err != nil {
			return err
		}
	}
	return nil
}

func kill(id uint32) error {
	target, err := os.FindProcess(int(id))
	if errors.Is(err, errNoSuchProcess) {
		return nil
	}
	if err != nil {
		return err
	}
	defer target.Release()
	if err := target.Kill(); !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func shellIDs(list []process) map[uint32]bool {
	ids := map[uint32]bool{}
	for _, p := range list {
		if strings.EqualFold(p.name, processName) {
			ids[p.id] = true
		}
	}
	return ids
}

// stillOpen reports whether one of the shells, or a browser it started, is in the list.
func stillOpen(list []process, shells map[uint32]bool) bool {
	for _, p := range list {
		if strings.EqualFold(p.name, processName) && shells[p.id] {
			return true
		}
		if strings.EqualFold(p.name, webViewName) && shells[p.parent] {
			return true
		}
	}
	return false
}

// processes walks the process list with Toolhelp so no console window flashes.
func processes() ([]process, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("launcher: process snapshot: %w", err)
	}
	defer syscall.CloseHandle(snapshot)

	var list []process
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		list = append(list, process{entry.ProcessID, entry.ParentProcessID, syscall.UTF16ToString(entry.ExeFile[:])})
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("launcher: process list: %w", err)
	}
	return list, nil
}
