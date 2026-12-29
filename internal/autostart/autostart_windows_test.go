package autostart

import (
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func TestEnableAndDisable(t *testing.T) {
	// Never touches the real startup entries.
	const testKey = `Software\stremio-remote-test`
	oldRun, oldApproved := runKey, approvedKey
	runKey, approvedKey = testKey+`\Run`, testKey+`\Approved`
	t.Cleanup(func() {
		runKey, approvedKey = oldRun, oldApproved
		advapi32.NewProc("RegDeleteTreeW").Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(testKey))))
	})

	if Enabled() {
		t.Fatal("enabled before anything was set")
	}
	if err := Disable(); err != nil {
		t.Fatalf("Disable without an entry: %v", err)
	}
	if err := Enable([]string{"-host", "a b"}); err != nil {
		t.Fatal(err)
	}
	if !Enabled() {
		t.Fatal("not enabled after Enable")
	}
	var command [maxCommand + 1]uint16
	if err := read(runKey, allowString, unsafe.Pointer(&command), unsafe.Sizeof(command)); err != nil {
		t.Fatal(err)
	}
	if got := syscall.UTF16ToString(command[:]); !strings.HasPrefix(got, `"`) || !strings.HasSuffix(got, `.exe" -host "a b"`) {
		t.Fatalf("command %s", got)
	}

	// What Task Manager writes when the user turns the entry off.
	off := [12]byte{3}
	code, _, _ := setKeyValue.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(utf16(approvedKey))),
		uintptr(unsafe.Pointer(utf16(valueName))), 3, uintptr(unsafe.Pointer(&off)), unsafe.Sizeof(off))
	if code != 0 {
		t.Fatal(syscall.Errno(code))
	}
	if Enabled() {
		t.Fatal("enabled although it is turned off in Task Manager")
	}
	if err := Enable(nil); err != nil || !Enabled() {
		t.Fatalf("Enable did not turn it on again: %v", err)
	}

	if err := Disable(); err != nil || Enabled() {
		t.Fatalf("still enabled after Disable: %v", err)
	}
	if err := Enable([]string{strings.Repeat("x", maxCommand)}); err == nil {
		t.Fatal("accepted a command that Windows would not run")
	}
}
