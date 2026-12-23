package win

import (
	"encoding/binary"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"heroproxy/internal/discover"
	"heroproxy/internal/engine"
)

var (
	iphlp       = windows.NewLazySystemDLL("iphlpapi.dll")
	getTCPTable = iphlp.NewProc("GetExtendedTcpTable")
	getUDPTable = iphlp.NewProc("GetExtendedUdpTable")
)

const stateListen = 2

type sockRow struct {
	local, remote netip.AddrPort
	state, pid    int
}

func rawTable(proc *windows.LazyProc, family, class uintptr) []byte {
	size := uint32(64 << 10)
	for range 4 {
		b := make([]byte, size)
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		if r == 0 {
			return b
		}
		if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil
		}
		size += 16 << 10
	}
	return nil
}

func u32(b []byte) int { return int(binary.LittleEndian.Uint32(b)) }

func endpoint(ip, port []byte) netip.AddrPort {
	a, _ := netip.AddrFromSlice(ip)
	return netip.AddrPortFrom(a.Unmap(), binary.BigEndian.Uint16(port))
}

func tcpRows(v6 bool) []sockRow {
	family, size := uintptr(windows.AF_INET), 24
	if v6 {
		family, size = uintptr(windows.AF_INET6), 56
	}
	b := rawTable(getTCPTable, family, 5 /* TCP_TABLE_OWNER_PID_ALL */)
	if len(b) < 4 {
		return nil
	}
	var out []sockRow
	for i, n := 0, u32(b); i < n && 4+(i+1)*size <= len(b); i++ {
		r := b[4+i*size:]
		if v6 {
			out = append(out, sockRow{endpoint(r[0:16], r[20:]), endpoint(r[24:40], r[44:]), u32(r[48:]), u32(r[52:])})
		} else {
			out = append(out, sockRow{endpoint(r[4:8], r[8:]), endpoint(r[12:16], r[16:]), u32(r[0:]), u32(r[20:])})
		}
	}
	return out
}

func udpOwner(port int, v6 bool) int {
	family, size, portAt, pidAt := uintptr(windows.AF_INET), 12, 4, 8
	if v6 {
		family, size, portAt, pidAt = uintptr(windows.AF_INET6), 28, 20, 24
	}
	b := rawTable(getUDPTable, family, 1 /* UDP_TABLE_OWNER_PID */)
	if len(b) < 4 {
		return 0
	}
	for i, n := 0, u32(b); i < n && 4+(i+1)*size <= len(b); i++ {
		r := b[4+i*size:]
		if int(binary.BigEndian.Uint16(r[portAt:])) == port {
			return u32(r[pidAt:])
		}
	}
	return 0
}

type procInfo struct {
	p    engine.Process
	seen time.Time
}

var procCache = struct {
	sync.Mutex
	m map[int]procInfo
}{m: map[int]procInfo{}}

var mySID = func() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}()

func processPath(h windows.Handle) string {
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func processInfo(pid int) engine.Process {
	procCache.Lock()
	defer procCache.Unlock()
	if c, ok := procCache.m[pid]; ok && time.Since(c.seen) < 5*time.Second {
		return c.p
	}
	p := engine.Process{PID: pid, Self: pid == os.Getpid()}
	if pid == 4 {
		p.Path, p.Service = "System", true
	}
	var session uint32
	if windows.ProcessIdToSessionId(uint32(pid), &session) == nil && session == 0 {
		p.Service = true
	}
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err == nil {
		if s := processPath(h); s != "" {
			p.Path = s
		}
		var t windows.Token
		if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t) == nil {
			if u, err := t.GetTokenUser(); err == nil {
				p.OtherUser = u.User.Sid.String() != mySID
			}
			t.Close()
		}
		windows.CloseHandle(h)
	}
	if len(procCache.m) > 2000 {
		procCache.m = map[int]procInfo{}
	}
	procCache.m[pid] = procInfo{p, time.Now()}
	return p
}

// RunningApps lists the executables of current processes, for the rule editor.
func RunningApps() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	seen := map[string]bool{}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if n := windows.UTF16ToString(e.ExeFile[:]); e.ProcessID > 4 {
			seen[n] = true
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Listeners returns the TCP ports other programs accept connections on.
func Listeners() []discover.Listener {
	var out []discover.Listener
	for _, r := range append(tcpRows(false), tcpRows(true)...) {
		if r.state != stateListen || r.pid == os.Getpid() {
			continue
		}
		path := processInfo(r.pid).Path
		out = append(out, discover.Listener{Addr: r.local, App: path[strings.LastIndexByte(path, '\\')+1:]})
	}
	return out
}
