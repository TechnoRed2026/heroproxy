package win

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func itoa(n int) string { return strconv.Itoa(n) }

// DPAPI protects secrets for the current Windows user.
type DPAPI struct{}

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func take(d windows.DataBlob) []byte {
	out := append([]byte{}, unsafe.Slice(d.Data, d.Size)...)
	windows.LocalFree(windows.Handle(unsafe.Pointer(d.Data)))
	return out
}

func (DPAPI) Protect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(b), nil, nil, 0, nil, 1, &out); err != nil {
		return nil, err
	}
	return take(out), nil
}

func (DPAPI) Unprotect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, nil, 0, nil, 1, &out); err != nil {
		return nil, err
	}
	return take(out), nil
}

const taskName = "HeroProxy"

// Autostart uses a scheduled task because the program needs administrator
// rights, which the registry Run key cannot grant.
func Autostart() bool {
	return hidden(system32("schtasks.exe"), "/query", "/tn", taskName).Run() == nil
}

func SetAutostart(on bool) error {
	args := []string{"/delete", "/tn", taskName, "/f"}
	if on {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args = []string{"/create", "/tn", taskName, "/tr", `"` + exe + `" --tray`, "/sc", "onlogon", "/rl", "highest", "/f"}
	}
	if out, err := hidden(system32("schtasks.exe"), args...).CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

var (
	comdlg      = windows.NewLazySystemDLL("comdlg32.dll")
	getOpenName = comdlg.NewProc("GetOpenFileNameW")
	getSaveName = comdlg.NewProc("GetSaveFileNameW")
)

type openFileName struct {
	size          uint32
	owner         uintptr
	instance      uintptr
	filter        *uint16
	customFilter  *uint16
	maxCustom     uint32
	filterIndex   uint32
	file          *uint16
	maxFile       uint32
	fileTitle     *uint16
	maxFileTitle  uint32
	initialDir    *uint16
	title         *uint16
	flags         uint32
	fileOffset    uint16
	fileExtension uint16
	defExt        *uint16
	custData      uintptr
	hook          uintptr
	template      *uint16
	pvReserved    uintptr
	dwReserved    uint32
	flagsEx       uint32
}

// FileDialog shows the native open or save dialog. An empty result means the
// user cancelled. filter is "Label|*.ext".
func FileDialog(owner uintptr, save bool, title, filter, name string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// The shell dialog needs COM on whichever thread shows it.
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) == nil {
		defer windows.CoUninitialize()
	}
	label, pattern, ok := strings.Cut(filter, "|")
	if !ok {
		return "", errors.New("bad filter")
	}
	var fl []uint16
	for _, s := range []string{label, pattern, "All files", "*.*"} {
		u, _ := windows.UTF16FromString(s)
		fl = append(fl, u...)
	}
	fl = append(fl, 0)
	buf := make([]uint16, 4096)
	n, _ := windows.UTF16FromString(name)
	copy(buf, n)
	t, _ := windows.UTF16PtrFromString(title)
	ext, _ := windows.UTF16PtrFromString(strings.TrimPrefix(pattern, "*."))
	o := openFileName{owner: owner, filter: &fl[0], file: &buf[0], maxFile: uint32(len(buf)), title: t, defExt: ext}
	o.size = uint32(unsafe.Sizeof(o))
	proc := getOpenName
	o.flags = 0x00080000 | 0x00000008 | 0x00000800 // explorer, keep cwd, path must exist
	if save {
		proc = getSaveName
		o.flags |= 0x00000002 // overwrite prompt
	} else {
		o.flags |= 0x00001000
	}
	if r, _, _ := proc.Call(uintptr(unsafe.Pointer(&o))); r == 0 {
		return "", nil
	}
	return windows.UTF16ToString(buf), nil
}

// OpenURL opens a web page or folder with the shell.
func OpenURL(u string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(u)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}
