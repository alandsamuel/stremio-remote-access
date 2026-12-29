// Package tray shows an icon with a menu in the Windows notification area.
package tray

import (
	"context"
	_ "embed"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// Item is one menu entry. An Item without a label is a separator.
type Item struct {
	Label   string
	Checked func() bool // nil for an item that never has a check mark
	Action  func()
}

//go:embed icon.png
var iconPNG []byte

const (
	className = "StremioRemoteTray"

	wmNull        = 0x0000
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmTrayClicked = 0x8001 // WM_APP + 1

	nimAdd     = 0
	nimDelete  = 2
	nifMessage = 1
	nifIcon    = 2
	nifTip     = 4

	mfChecked   = 0x0008
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	smCxSmallIcon = 49
	iconVersion   = 0x00030000
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	getModuleHandle        = kernel32.NewProc("GetModuleHandleW")
	setDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	registerClass          = user32.NewProc("RegisterClassExW")
	unregisterClass        = user32.NewProc("UnregisterClassW")
	registerWindowMessage  = user32.NewProc("RegisterWindowMessageW")
	createWindow           = user32.NewProc("CreateWindowExW")
	destroyWindow          = user32.NewProc("DestroyWindow")
	defWindowProc          = user32.NewProc("DefWindowProcW")
	getMessage             = user32.NewProc("GetMessageW")
	dispatchMessage        = user32.NewProc("DispatchMessageW")
	postMessage            = user32.NewProc("PostMessageW")
	postQuitMessage        = user32.NewProc("PostQuitMessage")
	createIcon             = user32.NewProc("CreateIconFromResourceEx")
	destroyIcon            = user32.NewProc("DestroyIcon")
	getSystemMetrics       = user32.NewProc("GetSystemMetrics")
	getCursorPos           = user32.NewProc("GetCursorPos")
	setForegroundWindow    = user32.NewProc("SetForegroundWindow")
	createPopupMenu        = user32.NewProc("CreatePopupMenu")
	appendMenu             = user32.NewProc("AppendMenuW")
	trackPopupMenu         = user32.NewProc("TrackPopupMenu")
	destroyMenu            = user32.NewProc("DestroyMenu")
	notifyIcon             = shell32.NewProc("Shell_NotifyIconW")
)

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	size            uint32
	window          uintptr
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            uintptr
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	version         uint32
	infoTitle       [64]uint16
	infoFlags       uint32
	guid            [16]byte
	balloonIcon     uintptr
}

// windowClass is WNDCLASSEXW.
type windowClass struct {
	size       uint32
	style      uint32
	proc       uintptr
	classExtra int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	smallIcon  uintptr
}

type point struct{ x, y int32 }

// message is MSG.
type message struct {
	window  uintptr
	id      uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pos     point
	private uint32
}

// Run shows the icon until ctx is done. Clicking it with either button opens the menu.
// Actions run one at a time and should return quickly.
func Run(ctx context.Context, tip string, items []Item) error {
	// A window only gets its messages on the thread that created it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	perMonitorV2 := -4
	_, _, _ = setDpiAwarenessContext.Call(uintptr(perMonitorV2)) // only for sharpness

	icon, err := loadIcon()
	if err != nil {
		return err
	}
	defer destroyIcon.Call(icon)

	data := notifyIconData{id: 1, flags: nifMessage | nifIcon | nifTip, callbackMessage: wmTrayClicked, icon: icon}
	data.size = uint32(unsafe.Sizeof(data))
	copy(data.tip[:len(data.tip)-1], syscall.StringToUTF16(tip))
	show := func() { _, _, _ = notifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&data))) }

	taskbarCreated, _, _ := registerWindowMessage.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))
	window, unregister, err := newWindow(func(window, msg, wParam, lParam uintptr) uintptr {
		switch {
		case msg == wmTrayClicked:
			if lParam == wmLButtonUp || lParam == wmRButtonUp {
				if chosen := chooseItem(window, items); chosen != nil {
					chosen()
				}
			}
			return 0
		case msg == wmDestroy:
			_, _, _ = notifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
			_, _, _ = postQuitMessage.Call(0)
			return 0
		case msg == taskbarCreated && taskbarCreated != 0:
			show()
			return 0
		}
		result, _, _ := defWindowProc.Call(window, msg, wParam, lParam)
		return result
	})
	if err != nil {
		return err
	}
	defer unregister()
	data.window = window
	// At sign-in this can fail because there is no taskbar yet. TaskbarCreated then follows.
	show()

	stop := context.AfterFunc(ctx, func() { _, _, _ = postMessage.Call(window, wmClose, 0, 0) })
	defer stop()
	var msg message
	for {
		more, _, callErr := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(more) {
		case 0:
			return nil
		case -1:
			_, _, _ = destroyWindow.Call(window)
			return fmt.Errorf("tray: read messages: %w", callErr)
		}
		_, _, _ = dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func loadIcon() (uintptr, error) {
	size, _, _ := getSystemMetrics.Call(smCxSmallIcon)
	icon, _, err := createIcon.Call(uintptr(unsafe.Pointer(&iconPNG[0])), uintptr(len(iconPNG)), 1, iconVersion, size, size, 0)
	if icon == 0 {
		return 0, fmt.Errorf("tray: load icon: %w", err)
	}
	return icon, nil
}

// newWindow creates a window that is never shown. It is not a message-only window,
// because those do not hear that the taskbar was created.
func newWindow(proc func(window, msg, wParam, lParam uintptr) uintptr) (window uintptr, unregister func(), err error) {
	instance, _, _ := getModuleHandle.Call(0)
	name := utf16(className)
	class := windowClass{proc: syscall.NewCallback(proc), instance: instance, className: name}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return 0, nil, fmt.Errorf("tray: register window: %w", err)
	}
	unregister = func() { _, _, _ = unregisterClass.Call(uintptr(unsafe.Pointer(name)), instance) }
	window, _, err = createWindow.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if window == 0 {
		unregister()
		return 0, nil, fmt.Errorf("tray: create window: %w", err)
	}
	return window, unregister, nil
}

// chooseItem shows the menu at the pointer and returns the chosen action, or nil.
func chooseItem(window uintptr, items []Item) func() {
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return nil
	}
	defer destroyMenu.Call(menu)
	for i, item := range items {
		if item.Label == "" {
			_, _, _ = appendMenu.Call(menu, mfSeparator, 0, 0)
			continue
		}
		var flags uintptr
		if item.Checked != nil && item.Checked() {
			flags = mfChecked
		}
		_, _, _ = appendMenu.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(utf16(item.Label))))
	}
	var at point
	_, _, _ = getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	// Without the foreground window, and a message after it, the menu stays open when clicking elsewhere.
	_, _, _ = setForegroundWindow.Call(window)
	chosen, _, _ := trackPopupMenu.Call(menu, tpmRightButton|tpmNoNotify|tpmReturnCmd, uintptr(at.x), uintptr(at.y), 0, window, 0)
	_, _, _ = postMessage.Call(window, wmNull, 0, 0)
	if chosen == 0 {
		return nil
	}
	return items[chosen-1].Action
}

// utf16 is for text without NUL characters, which all text here is.
func utf16(s string) *uint16 {
	return &syscall.StringToUTF16(s)[0]
}
