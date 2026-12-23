package linux

import (
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"

	"heroproxy/internal/discover"
	"heroproxy/internal/engine"
)

type socket struct {
	local, remote netip.AddrPort
	state         string
	inode         string
}

// parseAddr decodes "0100007F:1F90"; the address is stored as native-endian
// 32-bit words.
func parseAddr(s string) netip.AddrPort {
	h, p, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(h)
	port, err2 := strconv.ParseUint(p, 16, 16)
	if err != nil || err2 != nil || len(b)%4 != 0 {
		return netip.AddrPort{}
	}
	for i := 0; i < len(b); i += 4 {
		binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
	}
	a, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(a.Unmap(), uint16(port))
}

func sockets() []socket {
	var out []socket
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			if w := strings.Fields(line); len(w) > 9 {
				out = append(out, socket{parseAddr(w[1]), parseAddr(w[2]), w[3], w[9]})
			}
		}
	}
	return out
}

func pids() []int {
	entries, _ := os.ReadDir("/proc")
	var out []int
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func inodesOf(pid int) map[string]bool {
	dir := "/proc/" + strconv.Itoa(pid) + "/fd/"
	entries, _ := os.ReadDir(dir)
	out := map[string]bool{}
	for _, e := range entries {
		if l, err := os.Readlink(dir + e.Name()); err == nil && strings.HasPrefix(l, "socket:[") {
			out[strings.TrimSuffix(l[8:], "]")] = true
		}
	}
	return out
}

func exePath(pid int) string {
	p, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(p, " (deleted)")
}

// process finds who owns the client end of a redirected connection.
func (c *Capture) process(port int, dst netip.AddrPort) engine.Process {
	all := sockets()
	inode := ""
	for _, s := range all {
		if int(s.local.Port()) == port && s.remote == dst {
			inode = s.inode
			break
		}
	}
	if inode == "" || inode == "0" {
		return engine.Process{}
	}
	for _, pid := range pids() {
		mine := inodesOf(pid)
		if !mine[inode] {
			continue
		}
		pr := engine.Process{PID: pid, Path: exePath(pid), Self: pid == os.Getpid()}
		for _, px := range c.eng.Profile().Proxies {
			ip, err := netip.ParseAddr(px.Address)
			if px.Address != "localhost" && !(err == nil && ip.IsLoopback()) {
				continue
			}
			for _, s := range all {
				if s.state == "0A" /* listening */ && int(s.local.Port()) == px.Port && mine[s.inode] {
					pr.IsProxy = true
				}
			}
		}
		return pr
	}
	return engine.Process{}
}

// RunningApps lists program names for the rule editor.
func RunningApps() []string {
	seen := map[string]bool{}
	for _, pid := range pids() {
		if p := exePath(pid); p != "" {
			seen[p[strings.LastIndexByte(p, '/')+1:]] = true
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
	owner := map[string]int{}
	for _, pid := range pids() {
		if pid != os.Getpid() {
			for inode := range inodesOf(pid) {
				owner[inode] = pid
			}
		}
	}
	var out []discover.Listener
	for _, s := range sockets() {
		pid, ok := owner[s.inode]
		if s.state != "0A" || !ok {
			continue
		}
		path := exePath(pid)
		out = append(out, discover.Listener{Addr: s.local, App: path[strings.LastIndexByte(path, '/')+1:]})
	}
	return out
}
