package win

import (
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	shell32         = windows.NewLazySystemDLL("shell32.dll")
	setWindowLong   = user32.NewProc("SetWindowLongPtrW")
	callWindowProc  = user32.NewProc("CallWindowProcW")
	showWindow      = user32.NewProc("ShowWindow")
	setForeground   = user32.NewProc("SetForegroundWindow")
	createPopup     = user32.NewProc("CreatePopupMenu")
	appendMenu      = user32.NewProc("AppendMenuW")
	trackPopup      = user32.NewProc("TrackPopupMenu")
	destroyMenu     = user32.NewProc("DestroyMenu")
	getCursorPos    = user32.NewProc("GetCursorPos")
	sendMessage     = user32.NewProc("SendMessageW")
	findWindow      = user32.NewProc("FindWindowW")
	setWindowPos    = user32.NewProc("SetWindowPos")
	registerMessage = user32.NewProc("RegisterWindowMessageW")
	isIconic        = user32.NewProc("IsIconic")
	isVisible       = user32.NewProc("IsWindowVisible")
	postMessage     = user32.NewProc("PostMessageW")
	notifyIcon      = shell32.NewProc("Shell_NotifyIconW")
	extractIcon     = shell32.NewProc("ExtractIconW")
)

const (
	wmClose    = 0x0010
	wmCopyData = 0x004A
	wmSetIcon  = 0x0080
	wmTray     = 0x8000 + 50
	wmRun      = 0x8000 + 51

	// Title identifies the main window to a second instance.
	Title = "HeroProxy"
)

type iconData struct {
	size     uint32
	hwnd     uintptr
	id       uint32
	flags    uint32
	message  uint32
	icon     uintptr
	tip      [128]uint16
	state    uint32
	mask     uint32
	info     [256]uint16
	version  uint32
	title    [64]uint16
	infoFlag uint32
	guid     windows.GUID
	balloon  uintptr
}

type copyData struct {
	data uintptr
	size uint32
	ptr  *uint16
}

// Shell is the main window's tray icon and close-to-tray behaviour.
type Shell struct {
	hwnd    uintptr
	old     uintptr
	data    iconData
	taskbar uintptr
	exiting bool

	mu    sync.Mutex
	queue []func()

	CloseToTray bool
	OnExit      func()
	OnToggle    func()
	OnFile      func(path string)
	Running     func() bool
}

func NewShell(hwnd unsafe.Pointer) *Shell {
	return &Shell{hwnd: uintptr(hwnd), CloseToTray: true}
}

// Install must be called on the UI thread.
func (s *Shell) Install() {
	exe, _ := os.Executable()
	p, _ := windows.UTF16PtrFromString(exe)
	icon, _, _ := extractIcon.Call(0, uintptr(unsafe.Pointer(p)), 0)
	sendMessage.Call(s.hwnd, wmSetIcon, 0, icon)
	sendMessage.Call(s.hwnd, wmSetIcon, 1, icon)
	s.old, _, _ = setWindowLong.Call(s.hwnd, ^uintptr(3) /* GWLP_WNDPROC */, windows.NewCallback(s.proc))
	n, _ := windows.UTF16PtrFromString("TaskbarCreated")
	s.taskbar, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(n)))
	s.data = iconData{hwnd: s.hwnd, id: 1, flags: 1 | 2 | 4, message: wmTray, icon: icon}
	s.data.size = uint32(unsafe.Sizeof(s.data))
	tip, _ := windows.UTF16FromString(Title)
	copy(s.data.tip[:], tip)
	notifyIcon.Call(0, uintptr(unsafe.Pointer(&s.data)))
}

func (s *Shell) Remove() { notifyIcon.Call(2, uintptr(unsafe.Pointer(&s.data))) }

func (s *Shell) Show() {
	if r, _, _ := isIconic.Call(s.hwnd); r != 0 {
		showWindow.Call(s.hwnd, 9) // restore
	} else {
		showWindow.Call(s.hwnd, 5)
	}
	setForeground.Call(s.hwnd)
}

func (s *Shell) Hide() { showWindow.Call(s.hwnd, 0) }

func (s *Shell) SetTopmost(on bool) {
	z := ^uintptr(1) // HWND_NOTOPMOST
	if on {
		z = ^uintptr(0)
	}
	setWindowPos.Call(s.hwnd, z, 0, 0, 0, 0, 3)
}

// Post runs f on the UI thread. Unlike a thread message, a window message is
// still delivered while a menu or window drag is running its own loop.
func (s *Shell) Post(f func()) {
	s.mu.Lock()
	s.queue = append(s.queue, f)
	s.mu.Unlock()
	postMessage.Call(s.hwnd, wmRun, 0, 0)
}

// Visible reports whether the window is on screen.
func (s *Shell) Visible() bool {
	v, _, _ := isVisible.Call(s.hwnd)
	min, _, _ := isIconic.Call(s.hwnd)
	return v != 0 && min == 0
}

// Exit lets the next close really close.
func (s *Shell) Exit() {
	s.exiting = true
	s.Remove()
	s.OnExit()
}

func (s *Shell) menu() {
	m, _, _ := createPopup.Call()
	defer destroyMenu.Call(m)
	add := func(flags, id uintptr, text string) {
		t, _ := windows.UTF16PtrFromString(text)
		appendMenu.Call(m, flags, id, uintptr(unsafe.Pointer(t)))
	}
	toggle := "Start proxifying"
	if s.Running != nil && s.Running() {
		toggle = "Stop proxifying"
	}
	add(0, 1, "Open HeroProxy")
	add(0, 2, toggle)
	add(0x800, 0, "")
	add(0, 3, "Exit")
	var pt struct{ x, y int32 }
	getCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	setForeground.Call(s.hwnd)
	cmd, _, _ := trackPopup.Call(m, 0x100|0x2 /* return cmd, right button */, uintptr(pt.x), uintptr(pt.y), 0, s.hwnd, 0)
	switch cmd {
	case 1:
		s.Show()
	case 2:
		go s.OnToggle()
	case 3:
		s.Exit()
	}
}

func (s *Shell) proc(hwnd, msg, wp, lp uintptr) uintptr {
	switch {
	case msg == wmClose && !s.exiting:
		if s.CloseToTray {
			s.Hide()
		} else {
			s.Exit()
		}
		return 0
	case msg == wmRun:
		s.mu.Lock()
		q := s.queue
		s.queue = nil
		s.mu.Unlock()
		for _, f := range q {
			f()
		}
		return 0
	case msg == wmTray:
		switch lp & 0xffff {
		case 0x202, 0x203: // left click, double click
			s.Show()
		case 0x205:
			s.menu()
		}
		return 0
	case msg == wmCopyData:
		cd := *(**copyData)(unsafe.Pointer(&lp))
		s.Show()
		if cd.size >= 2 && s.OnFile != nil {
			path := windows.UTF16ToString(unsafe.Slice(cd.ptr, cd.size/2))
			go s.OnFile(path)
		}
		return 1
	case msg == s.taskbar && s.taskbar != 0: // Explorer restarted
		notifyIcon.Call(0, uintptr(unsafe.Pointer(&s.data)))
	}
	r, _, _ := callWindowProc.Call(s.old, hwnd, msg, wp, lp)
	return r
}

// AlreadyRunning hands path to an existing instance and reports whether there
// was one.
func AlreadyRunning(path string) bool {
	name, _ := windows.UTF16PtrFromString(`Local\HeroProxy-single-instance`)
	if _, err := windows.CreateMutex(nil, false, name); err != windows.ERROR_ALREADY_EXISTS {
		return false // the handle stays open for the life of the process
	}
	cls, _ := windows.UTF16PtrFromString("webview")
	title, _ := windows.UTF16PtrFromString(Title)
	hwnd, _, _ := findWindow.Call(uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)))
	if hwnd != 0 {
		u, _ := windows.UTF16FromString(path)
		cd := copyData{size: uint32(len(u) * 2), ptr: &u[0]}
		sendMessage.Call(hwnd, wmCopyData, 0, uintptr(unsafe.Pointer(&cd)))
	}
	return true
}
