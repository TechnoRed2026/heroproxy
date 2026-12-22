// Package win holds everything Windows-specific.
package win

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// divertAddr mirrors WINDIVERT_ADDRESS (80 bytes).
type divertAddr struct {
	Timestamp int64
	Bits      uint32
	Reserved  uint32
	Data      [64]byte
}

const (
	bitOutbound = 1 << 17
	flagSniff   = 1
)

var divert struct {
	open, recv, send, shutdown, close, setParam, checksum *windows.Proc
}

// loadDivert loads WinDivert.dll from the program's own folder only, so that a
// DLL planted elsewhere on the search path is never picked up.
func loadDivert() error {
	if divert.open != nil {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	for _, f := range []string{"WinDivert.dll", "WinDivert64.sys"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("%s is missing next to HeroProxy.exe (run get-windivert.ps1)", f)
		}
	}
	dll, err := windows.LoadDLL(filepath.Join(dir, "WinDivert.dll"))
	if err != nil {
		return fmt.Errorf("cannot load WinDivert.dll: %w", err)
	}
	for name, p := range map[string]**windows.Proc{
		"WinDivertRecv": &divert.recv, "WinDivertSend": &divert.send, "WinDivertShutdown": &divert.shutdown,
		"WinDivertClose": &divert.close, "WinDivertSetParam": &divert.setParam,
		"WinDivertHelperCalcChecksums": &divert.checksum, "WinDivertOpen": &divert.open,
	} {
		if *p, err = dll.FindProc(name); err != nil {
			return err
		}
	}
	return nil
}

type handle uintptr

func openDivert(filter string, priority int16, flags uint64) (handle, error) {
	f, err := windows.BytePtrFromString(filter)
	if err != nil {
		return 0, err
	}
	h, _, e := divert.open.Call(uintptr(unsafe.Pointer(f)), 0 /* network layer */, uintptr(priority), uintptr(flags))
	if h == uintptr(windows.InvalidHandle) {
		switch {
		case errors.Is(e, syscall.Errno(5)):
			return 0, errors.New("WinDivert needs administrator rights")
		case errors.Is(e, syscall.Errno(577)):
			return 0, errors.New("Windows rejected the WinDivert driver signature")
		}
		return 0, fmt.Errorf("WinDivertOpen failed: %w", e)
	}
	// Longer queue so bursts are not dropped.
	divert.setParam.Call(h, 0, 8192)
	divert.setParam.Call(h, 2, 16<<20)
	return handle(h), nil
}

func (h handle) recv(buf []byte, a *divertAddr) (int, error) {
	var n uint32
	ok, _, e := divert.recv.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(a)))
	if ok == 0 {
		return 0, e
	}
	return int(n), nil
}

func (h handle) send(pkt []byte, a *divertAddr) {
	divert.send.Call(uintptr(h), uintptr(unsafe.Pointer(&pkt[0])), uintptr(len(pkt)), 0, uintptr(unsafe.Pointer(a)))
}

// inject recomputes checksums and sends a modified packet.
func (h handle) inject(pkt []byte, a *divertAddr) {
	divert.checksum.Call(uintptr(unsafe.Pointer(&pkt[0])), uintptr(len(pkt)), uintptr(unsafe.Pointer(a)), 0)
	h.send(pkt, a)
}

func (h handle) stop() {
	divert.shutdown.Call(uintptr(h), 3)
}
func (h handle) close() { divert.close.Call(uintptr(h)) }
