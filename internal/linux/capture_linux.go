// Package linux captures traffic with nftables. Outgoing TCP and DNS are
// redirected to listeners on loopback; our own sockets carry a firewall mark so
// that they are not redirected again.
package linux

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"heroproxy/internal/engine"
	"heroproxy/internal/packet"
)

const (
	mark  = 0x4850
	table = "heroproxy"
)

// Capture is the Linux counterpart of the WinDivert capture.
type Capture struct {
	eng    *engine.Engine
	mu     sync.Mutex
	active atomic.Bool
	tcp    []net.Listener
	udp    []*net.UDPConn
	port   int
	dns    int
	rules  string
	quit   chan struct{}
	guard  *exec.Cmd
	open   map[net.Conn]bool // unfiltered pass-through connections
}

func New(e *engine.Engine) *Capture { return &Capture{eng: e, open: map[net.Conn]bool{}} }

func (c *Capture) Running() bool { return c.active.Load() }

func nft(script string) error {
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("nft: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Cleanup removes the firewall rules, for example after a crash.
func Cleanup() error {
	return nft("table inet " + table + "\ndelete table inet " + table + "\n")
}

func (c *Capture) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active.Load() {
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("capturing traffic needs root: run with sudo")
	}
	if _, err := exec.LookPath("nft"); err != nil {
		return errors.New("nftables is not installed (package: nftables)")
	}
	l4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	c.port = l4.Addr().(*net.TCPAddr).Port
	c.tcp = []net.Listener{l4}
	if l6, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", c.port)); err == nil {
		c.tcp = append(c.tcp, l6)
	}
	u4, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		c.close()
		return err
	}
	c.dns = u4.LocalAddr().(*net.UDPAddr).Port
	c.udp = []*net.UDPConn{u4}
	if u6, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback, Port: c.dns}); err == nil {
		c.udp = append(c.udp, u6)
	}
	c.rules = c.ruleset()
	if err := nft(c.rules); err != nil {
		c.close()
		return err
	}
	for _, l := range c.tcp {
		go c.accept(l)
	}
	for _, u := range c.udp {
		go c.serveDNS(u)
	}
	// If this process is killed, the guard removes the rules; otherwise every
	// new connection would be sent to a port nobody listens on.
	c.guard = exec.Command("sh", "-c", fmt.Sprintf("while kill -0 %d 2>/dev/null; do sleep 1; done; nft delete table inet %s", os.Getpid(), table))
	c.guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.guard.Start(); err != nil {
		c.guard = nil
	}
	c.quit = make(chan struct{})
	c.active.Store(true)
	go c.watch(c.quit)
	flushDNS()
	c.eng.Logf("info", "Traffic capture started (nftables, relay port %d)", c.port)
	return nil
}

func (c *Capture) close() {
	for _, l := range c.tcp {
		l.Close()
	}
	for _, u := range c.udp {
		u.Close()
	}
}

func (c *Capture) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active.Load() {
		return
	}
	c.active.Store(false)
	close(c.quit)
	if c.guard != nil {
		syscall.Kill(-c.guard.Process.Pid, syscall.SIGKILL)
		c.guard.Wait()
	}
	if err := Cleanup(); err != nil {
		c.eng.Logf("error", "%v", err)
	}
	c.close()
	c.eng.KillAll()
	for conn := range c.open {
		conn.Close()
	}
	flushDNS()
	c.eng.Logf("info", "Traffic capture stopped")
}

func flushDNS() { exec.Command("resolvectl", "flush-caches").Run() }

// watch re-applies the firewall rules when the profile changes them.
func (c *Capture) watch(quit chan struct{}) {
	for {
		select {
		case <-quit:
			return
		case <-time.After(time.Second):
		}
		c.mu.Lock()
		if r := c.ruleset(); c.active.Load() && r != c.rules {
			if err := nft(r); err != nil {
				c.eng.Logf("error", "%v", err)
			}
			c.rules = r
		}
		c.mu.Unlock()
	}
}

// ruleset builds the nftables script for the current profile. UDP cannot be
// matched per program here, so the UDP and WebRTC blocks apply system-wide.
func (c *Capture) ruleset() string {
	p := c.eng.Profile()
	o := p.Options
	proxying := false
	for _, r := range p.Rules {
		if r.Enabled && (r.Action == "Proxy" || r.Action == "Chain") {
			proxying = true
		}
	}
	var f []string
	if proxying {
		if o.AntiWebRTC || o.LeakPrevention {
			f = append(f, "meta l4proto udp @th,96,32 0x2112a442 drop")
		}
		switch {
		case o.UDPMode == "mode_block_all" || o.LeakPrevention:
			f = append(f,
				"udp dport { 67, 123, 547 } accept",
				"ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } accept",
				"ip6 daddr { fc00::/7, fe80::/10 } accept",
				"meta l4proto udp reject")
			if o.LeakPrevention {
				// Multicast name lookups announce what is being visited.
				f = append([]string{"udp dport { 5353, 5355, 137 } drop"}, f...)
			}
		case o.UDPMode == "mode_block_quic":
			f = append(f, "udp dport 443 reject")
		}
	}
	return fmt.Sprintf(`table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	chain hp_nat {
		type nat hook output priority -100; policy accept;
		meta mark %#[2]x return
		udp dport 53 redirect to :%[3]d
		ip daddr 127.0.0.0/8 return
		ip6 daddr ::1 return
		fib daddr type local return
		meta l4proto tcp redirect to :%[4]d
	}
	chain hp_udp {
		type filter hook output priority 0; policy accept;
		meta mark %#[2]x accept
		ct status dnat accept
		ct direction reply accept
		fib daddr type local accept
		%[5]s
	}
}
`, table, mark, c.dns, c.port, strings.Join(f, "\n\t\t"))
}

func control(_, _ string, raw syscall.RawConn) error {
	var serr error
	if err := raw.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark)
	}); err != nil {
		return err
	}
	return serr
}

var dialer = net.Dialer{Control: control}

// originalDst returns where a redirected connection was going.
func originalDst(conn net.Conn) (netip.AddrPort, error) {
	var out netip.AddrPort
	raw, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		return out, err
	}
	v6 := conn.LocalAddr().(*net.TCPAddr).IP.To4() == nil
	var sa [28]byte
	var errno syscall.Errno
	raw.Control(func(fd uintptr) {
		level, size := uintptr(syscall.IPPROTO_IP), uint32(16)
		if v6 {
			level, size = syscall.IPPROTO_IPV6, 28
		}
		_, _, errno = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, level, 80 /* SO_ORIGINAL_DST */, uintptr(unsafe.Pointer(&sa[0])), uintptr(unsafe.Pointer(&size)), 0)
	})
	if errno != 0 {
		return out, errno
	}
	ip := netip.AddrFrom4([4]byte(sa[4:8]))
	if v6 {
		ip = netip.AddrFrom16([16]byte(sa[8:24])).Unmap()
	}
	return netip.AddrPortFrom(ip, binary.BigEndian.Uint16(sa[2:4])), nil
}

func (c *Capture) accept(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go c.handle(conn)
	}
}

func (c *Capture) handle(conn net.Conn) {
	dst, err := originalDst(conn)
	// A connection made straight to the relay was not redirected.
	if err != nil || (dst.Addr().IsLoopback() && int(dst.Port()) == c.port) {
		conn.Close()
		return
	}
	a := conn.RemoteAddr().(*net.TCPAddr).AddrPort()
	pr := c.process(int(a.Port()), dst)
	verdict, ec := c.eng.Decide(pr, dst.Addr(), int(dst.Port()))
	switch {
	case verdict == engine.Block:
		conn.(*net.TCPConn).SetLinger(0) // refuse with a reset
		conn.Close()
	case ec != nil:
		c.eng.Serve(conn, ec, c.resolve, c.dial)
	default:
		c.pass(conn, dst)
	}
}

// pass relays a connection that no rule applies to.
func (c *Capture) pass(conn net.Conn, dst netip.AddrPort) {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	remote, err := dialer.DialContext(ctx, "tcp", dst.String())
	if err != nil {
		return
	}
	defer remote.Close()
	c.mu.Lock()
	c.open[conn] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.open, conn)
		c.mu.Unlock()
	}()
	done := make(chan struct{})
	go func() {
		io.Copy(conn, remote)
		conn.(*net.TCPConn).CloseWrite()
		close(done)
	}()
	io.Copy(remote, conn)
	remote.(*net.TCPConn).CloseWrite()
	<-done
}

// dial resolves proxy hostnames ourselves and marks the socket.
func (c *Capture) dial(ctx context.Context, address string) (net.Conn, error) {
	if host, port, err := net.SplitHostPort(address); err == nil {
		if ip, err := c.resolve(ctx, host); err == nil {
			address = net.JoinHostPort(ip, port)
		}
	}
	return dialer.DialContext(ctx, "tcp", address)
}

// ---- DNS ----

func upstreams() []string {
	var local []string
	for _, f := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var out []string
		for _, line := range strings.Split(string(b), "\n") {
			w := strings.Fields(line)
			if len(w) < 2 || w[0] != "nameserver" {
				continue
			}
			ip, err := netip.ParseAddr(w[1])
			if err != nil {
				continue
			}
			if ip.IsLoopback() {
				local = append(local, ip.String())
			} else {
				out = append(out, ip.String())
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return local
}

func exchange(query []byte) ([]byte, error) {
	err := errors.New("no DNS server configured")
	for _, s := range upstreams() {
		var conn net.Conn
		if conn, err = dialer.Dial("udp", net.JoinHostPort(s, "53")); err != nil {
			continue
		}
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		b := make([]byte, 4096)
		var n int
		if _, err = conn.Write(query); err == nil {
			n, err = conn.Read(b)
		}
		conn.Close()
		if err == nil {
			return b[:n], nil
		}
	}
	return nil, err
}

func (c *Capture) resolve(_ context.Context, host string) (string, error) {
	if _, err := netip.ParseAddr(host); err == nil {
		return host, nil
	}
	for _, typ := range []int{packet.TypeA, packet.TypeAAAA} {
		res, err := exchange(packet.Query(uint16(rand.Uint32()), host, typ))
		if err != nil {
			return "", err
		}
		if _, ips := packet.Addresses(res); len(ips) > 0 {
			return ips[0].String(), nil
		}
	}
	return "", errors.New("cannot resolve " + host)
}

func (c *Capture) serveDNS(u *net.UDPConn) {
	b := make([]byte, 4096)
	for {
		n, from, err := u.ReadFromUDPAddrPort(b)
		if err != nil {
			return
		}
		query := append([]byte{}, b[:n]...)
		go func() {
			if res := c.answer(query); res != nil {
				u.WriteToUDPAddrPort(res, from)
			}
		}()
	}
}

// answer returns a placeholder address when the proxy is to resolve the name,
// and otherwise forwards the query.
func (c *Capture) answer(query []byte) []byte {
	p := c.eng.Profile()
	if q, ok := packet.ParseQuery(query); ok && engine.DNSViaProxy(p) && !engine.Excluded(p, q.Name) {
		local := p.Options.TryLocalFirst && !p.Options.LeakPrevention
		switch q.Type {
		case packet.TypeA:
			if local {
				if res, err := exchange(query); err == nil {
					if _, ips := packet.Addresses(res); len(ips) > 0 {
						return res
					}
				}
			}
			return packet.Answer(query, q, c.eng.FakeIP(q.Name), 10)
		case packet.TypeAAAA, packet.TypeHTTPS:
			if !local {
				return packet.Answer(query, q, netip.Addr{}, 10)
			}
		default:
			if p.Options.BlockNonA || p.Options.LeakPrevention {
				return packet.Answer(query, q, netip.Addr{}, 10)
			}
		}
	}
	res, err := exchange(query)
	if err != nil {
		return nil
	}
	if name, ips := packet.Addresses(res); len(ips) > 0 {
		c.eng.Learn(name, ips)
	}
	return res
}
