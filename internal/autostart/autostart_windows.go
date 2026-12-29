// Package autostart makes this program start when the user signs in to Windows.
package autostart

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const (
	valueName = "Stremio Remote" // the name Task Manager shows
	regString = 1
	// maxCommand is the longest command, in characters, that Windows runs from the key.
	maxCommand = 260

	allowString = 0x00000002 // RRF_RT_REG_SZ
	allowBinary = 0x00000008 // RRF_RT_REG_BINARY
)

var (
	runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// approvedKey is where Task Manager and Settings keep that the user turned an entry off.
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`

	advapi32       = syscall.NewLazyDLL("advapi32.dll")
	getValue       = advapi32.NewProc("RegGetValueW")
	setKeyValue    = advapi32.NewProc("RegSetKeyValueW")
	deleteKeyValue = advapi32.NewProc("RegDeleteKeyValueW")
)

// Enabled reports whether Windows starts this copy of the program at sign-in.
func Enabled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	var command [maxCommand + 1]uint16
	if read(runKey, allowString, unsafe.Pointer(&command), unsafe.Sizeof(command)) != nil {
		return false
	}
	// Windows ignores case in paths.
	if !strings.HasPrefix(strings.ToLower(syscall.UTF16ToString(command[:])), strings.ToLower(quote(exe))) {
		return false
	}
	return !turnedOff()
}

// Enable starts this copy of the program at sign-in, with args. It also undoes turning it off in Task Manager.
func Enable(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("start with Windows: %w", err)
	}
	command := quote(exe)
	for _, arg := range args {
		command += " " + syscall.EscapeArg(arg)
	}
	data, err := syscall.UTF16FromString(command)
	if err != nil {
		return fmt.Errorf("start with Windows: %w", err)
	}
	if len(data) > maxCommand+1 {
		return errors.New("start with Windows: the path of the program is too long")
	}
	code, _, _ := setKeyValue.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(runKey))), uintptr(unsafe.Pointer(utf16(valueName))),
		regString, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	if code != 0 {
		return fmt.Errorf("start with Windows: %w", syscall.Errno(code))
	}
	return remove(approvedKey)
}

// Disable no longer starts the program at sign-in.
func Disable() error {
	return errors.Join(remove(runKey), remove(approvedKey))
}

// turnedOff reads the first byte of the entry's state, which is odd when the user turned it off.
func turnedOff() bool {
	var state [64]byte
	return read(approvedKey, allowBinary, unsafe.Pointer(&state), unsafe.Sizeof(state)) == nil && state[0]&1 == 1
}

func read(key string, allow uintptr, into unsafe.Pointer, size uintptr) error {
	length := uint32(size)
	code, _, _ := getValue.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(key))), uintptr(unsafe.Pointer(utf16(valueName))),
		allow, 0, uintptr(into), uintptr(unsafe.Pointer(&length)))
	if code != 0 {
		return syscall.Errno(code)
	}
	return nil
}

func remove(key string) error {
	code, _, _ := deleteKeyValue.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(key))), uintptr(unsafe.Pointer(utf16(valueName))))
	if err := syscall.Errno(code); code != 0 && err != syscall.ERROR_FILE_NOT_FOUND {
		return fmt.Errorf("start with Windows: %w", err)
	}
	return nil
}

func quote(path string) string { return `"` + path + `"` }

// utf16 is for text without NUL characters, which the names here are.
func utf16(s string) *uint16 { return &syscall.StringToUTF16(s)[0] }
