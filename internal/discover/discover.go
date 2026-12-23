// Package discover finds proxy servers that already run on this computer.
package discover

import (
	"bufio"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Listener is a local TCP port that some program accepts connections on.
type Listener struct {
	Addr netip.AddrPort // the address it listens on
	App  string
}

// Found is a port that answered like a proxy.
type Found struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Type    string `json:"type"` // SOCKS5 or HTTPS (CONNECT), as profiles name them
	Auth    bool   `json:"auth"` // it asks for a login
	App     string `json:"app"`
}

var wait = 700 * time.Millisecond

// Scan asks every listener that can be reached over loopback what it speaks.
// The questions are harmless to programs that are not proxies.
func Scan(list []Listener) []Found {
	var mu sync.Mutex
	var wg sync.WaitGroup
	out := []Found{}
	seen := map[int]bool{}
	// IPv4 goes first, so that it is preferred when a port listens on both.
	sort.SliceStable(list, func(i, j int) bool { return list[i].Addr.Addr().Is4() && !list[j].Addr.Addr().Is4() })
	limit := make(chan struct{}, 32)
	for _, l := range list {
		ip, port := l.Addr.Addr().Unmap(), int(l.Addr.Port())
		if !(ip.IsLoopback() || ip.IsUnspecified()) || port == 0 || seen[port] || len(seen) >= 256 {
			continue
		}
		seen[port] = true
		if ip.IsUnspecified() {
			if ip.Is4() {
				ip = netip.AddrFrom4([4]byte{127, 0, 0, 1})
			} else {
				ip = netip.IPv6Loopback()
			}
		}
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer func() { <-limit; wg.Done() }()
			address := net.JoinHostPort(ip.String(), strconv.Itoa(port))
			kind, auth := socks5(address)
			if kind == "" {
				kind, auth = httpProxy(address)
			}
			if kind != "" {
				mu.Lock()
				out = append(out, Found{ip.String(), port, kind, auth, l.App})
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func dial(address string) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", address, wait)
	if err == nil {
		c.SetDeadline(time.Now().Add(wait))
	}
	return c, err
}

// socks5 offers "no login" and "password" and sees which one is picked.
func socks5(address string) (string, bool) {
	c, err := dial(address)
	if err != nil {
		return "", false
	}
	defer c.Close()
	b := make([]byte, 2)
	if _, err := c.Write([]byte{5, 2, 0, 2}); err != nil {
		return "", false
	}
	if _, err := io.ReadFull(c, b); err != nil || b[0] != 5 || (b[1] != 0 && b[1] != 2) {
		return "", false
	}
	return "SOCKS5", b[1] == 2
}

// httpProxy asks for a tunnel to a closed port. A proxy accepts, asks for a
// login or reports a gateway error; a web server rejects the method.
func httpProxy(address string) (string, bool) {
	c, err := dial(address)
	if err != nil {
		return "", false
	}
	defer c.Close()
	if _, err := io.WriteString(c, "CONNECT 127.0.0.1:1 HTTP/1.1\r\nHost: 127.0.0.1:1\r\n\r\n"); err != nil {
		return "", false
	}
	line, err := bufio.NewReader(io.LimitReader(c, 256)).ReadString('\n')
	f := strings.Fields(line)
	if err != nil || len(f) < 2 || !strings.HasPrefix(f[0], "HTTP/") {
		return "", false
	}
	switch f[1] {
	case "200", "502", "503", "504":
		return "HTTPS", false
	case "407":
		return "HTTPS", true
	}
	return "", false
}
