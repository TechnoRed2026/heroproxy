package win

import (
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"heroproxy/internal/engine"
	"heroproxy/internal/packet"
	"heroproxy/internal/profile"
	"heroproxy/internal/proxy"
	"heroproxy/internal/rules"
)

// Capture redirects outbound TCP connections into a local relay. It works like
// WinDivert's "streamdump" sample: a packet is reflected back to this machine by
// swapping its addresses, and the relay's replies are swapped back.
type Capture struct {
	eng       *engine.Engine
	mu        sync.Mutex
	net       handle
	dns       handle
	in        handle // copies of incoming data, to count direct connections
	ln        []net.Listener
	relayPort int
	flows     map[flowKey]*flow
	peers     map[netip.AddrPort]*flow // keyed by (remote IP, app port)
	ownPorts  sync.Map                 // UDP ports used by our own DNS lookups
	udpSeen   map[udpKey]udpVerdict
	wg        sync.WaitGroup
	quit      chan struct{}
	active    atomic.Bool // read by the interface without waiting for Start
}

type flowKey struct{ local, remote netip.AddrPort }

type udpKey struct {
	port int
	dst  netip.AddrPort
}

type udpVerdict struct {
	block bool
	prof  *profile.Profile
	at    time.Time
}

type flow struct {
	key     flowKey
	verdict engine.Verdict
	conn    *engine.Conn
	seen    time.Time
	out, in packet.Meter // data of connections that pass untouched
}

func NewCapture(e *engine.Engine) *Capture { return &Capture{eng: e} }

func (c *Capture) Running() bool { return c.active.Load() }

func (c *Capture) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.quit != nil {
		return nil
	}
	if err := loadDivert(); err != nil {
		return err
	}
	l4, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return err
	}
	c.relayPort = l4.Addr().(*net.TCPAddr).Port
	c.ln = []net.Listener{l4}
	if l6, err := net.Listen("tcp6", net.JoinHostPort("::", itoa(c.relayPort))); err == nil {
		c.ln = append(c.ln, l6)
	}
	allowFirewall()
	c.flows, c.peers = map[flowKey]*flow{}, map[netip.AddrPort]*flow{}
	c.net, err = openDivert("outbound and !loopback and (tcp or udp)", 0, 0)
	if err != nil {
		c.closeListeners()
		return err
	}
	c.dns, err = openDivert("inbound and udp.SrcPort == 53", 1, flagSniff)
	if err != nil {
		c.net.close()
		c.closeListeners()
		return err
	}
	// Counting is a nicety: capture works without it.
	c.in, err = openDivert("inbound and !loopback and tcp and (tcp.PayloadLength > 0 or tcp.Fin or tcp.Rst)", 1, flagSniff)
	if err != nil {
		c.in = 0
		c.eng.Logf("warn", "Data of direct connections will not be counted: %v", err)
	}
	c.quit = make(chan struct{})
	c.active.Store(true)
	for _, l := range c.ln {
		go c.accept(l)
	}
	c.wg.Add(2)
	go c.loop(c.net)
	go c.sniff(c.dns)
	if c.in != 0 {
		c.wg.Add(1)
		go c.count(c.in)
	}
	go c.reap(c.quit)
	flushDNS()
	c.eng.Logf("info", "Traffic capture started (relay port %d)", c.relayPort)
	return nil
}

func (c *Capture) closeListeners() {
	for _, l := range c.ln {
		l.Close()
	}
}

func (c *Capture) Stop() {
	c.mu.Lock()
	quit, nh, dh, ih := c.quit, c.net, c.dns, c.in
	c.quit = nil
	c.active.Store(false)
	c.mu.Unlock()
	if quit == nil {
		return
	}
	close(quit)
	nh.stop()
	dh.stop()
	if ih != 0 {
		ih.stop()
	}
	c.wg.Wait()
	nh.close()
	dh.close()
	if ih != 0 {
		ih.close()
	}
	c.closeListeners()
	c.eng.KillAll() // their packets are no longer redirected
	c.eng.EndDirect()
	flushDNS() // forget placeholder addresses
	c.eng.Logf("info", "Traffic capture stopped")
}

func hidden(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &windows.SysProcAttr{HideWindow: true}
	return cmd
}

func system32(name string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = `C:\Windows\System32`
	}
	return d + `\` + name
}

// flushDNS blocks, so that it still happens when the program is exiting.
func flushDNS() { hidden(system32("ipconfig.exe"), "/flushdns").Run() }

// The reflected packets look inbound, so the relay needs a firewall exception.
func allowFirewall() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	netsh := system32("netsh.exe")
	hidden(netsh, "advfirewall", "firewall", "delete", "rule", "name=HeroProxy relay").Run()
	hidden(netsh, "advfirewall", "firewall", "add", "rule", "name=HeroProxy relay", "dir=in", "action=allow", "protocol=TCP", "program="+exe).Run()
}

func (c *Capture) accept(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		a := conn.RemoteAddr().(*net.TCPAddr).AddrPort()
		key := netip.AddrPortFrom(a.Addr().Unmap().WithZone(""), a.Port())
		c.mu.Lock()
		f := c.peers[key]
		c.mu.Unlock()
		if f == nil || f.conn == nil { // not one of ours
			conn.Close()
			continue
		}
		go c.eng.Serve(conn, f.conn, c.resolve, c.dial)
	}
}

func (c *Capture) loop(h handle) {
	defer c.wg.Done()
	buf := make([]byte, 65535)
	var a divertAddr
	for {
		n, err := h.recv(buf, &a)
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_DATA) || !c.Running() {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		p, ok := packet.Parse(buf[:n])
		switch {
		case !ok:
			h.send(buf[:n], &a)
		case p.Proto == packet.TCP:
			c.tcp(h, p, &a)
		default:
			c.udp(h, p, &a)
		}
	}
}

func (c *Capture) reflect(h handle, p packet.Packet, a *divertAddr) {
	p.Swap()
	a.Bits &^= bitOutbound
	h.inject(p.B, a)
}

func (c *Capture) tcp(h handle, p packet.Packet, a *divertAddr) {
	src := netip.AddrPortFrom(p.Src().Unmap(), uint16(p.SrcPort()))
	dst := netip.AddrPortFrom(p.Dst().Unmap(), uint16(p.DstPort()))

	if int(src.Port()) == c.relayPort { // relay -> application
		c.mu.Lock()
		f := c.peers[dst]
		if f != nil {
			f.seen = time.Now()
		}
		c.mu.Unlock()
		if f == nil {
			h.send(p.B, a)
			return
		}
		p.SetSrcPort(int(f.key.remote.Port()))
		c.reflect(h, p, a)
		return
	}

	key := flowKey{src, dst}
	syn := p.Flags()&(packet.SYN|packet.ACK) == packet.SYN
	c.mu.Lock()
	f := c.flows[key]
	// A SYN long after the last packet is a new connection reusing the ports.
	var old *engine.Conn
	if f != nil && syn && time.Since(f.seen) > 30*time.Second {
		old, f = f.conn, nil
	}
	if f != nil {
		f.seen = time.Now()
	}
	c.mu.Unlock()
	c.eng.End(old)
	if f == nil {
		if !syn {
			h.send(p.B, a) // opened before capture started
			return
		}
		f = c.decide(key, p.V6)
	}
	switch f.verdict {
	case engine.Relay:
		p.SetDstPort(c.relayPort)
		c.reflect(h, p, a)
	case engine.Block:
		if syn {
			rst := packet.Reset(p)
			ra := *a
			ra.Bits &^= bitOutbound
			h.inject(rst, &ra)
		}
	default:
		h.send(p.B, a)
		if f.conn != nil {
			seq, n := p.TCPData()
			c.mu.Lock()
			f.conn.Sent.Add(int64(f.out.Add(seq, n)))
			c.mu.Unlock()
			if p.Flags()&(packet.FIN|packet.RST) != 0 {
				c.eng.End(f.conn)
			}
		}
	}
}

// count adds up what arrives on connections that pass untouched. It only reads
// copies of the packets.
func (c *Capture) count(h handle) {
	defer c.wg.Done()
	buf := make([]byte, 65535)
	var a divertAddr
	for {
		n, err := h.recv(buf, &a)
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_DATA) || !c.Running() {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		p, ok := packet.Parse(buf[:n])
		if !ok || p.Proto != packet.TCP {
			continue
		}
		key := flowKey{netip.AddrPortFrom(p.Dst().Unmap(), uint16(p.DstPort())), netip.AddrPortFrom(p.Src().Unmap(), uint16(p.SrcPort()))}
		var reset *engine.Conn
		c.mu.Lock()
		if f := c.flows[key]; f != nil && f.verdict == engine.Pass && f.conn != nil {
			f.seen = time.Now()
			seq, size := p.TCPData()
			f.conn.Recv.Add(int64(f.in.Add(seq, size)))
			if p.Flags()&packet.RST != 0 {
				reset = f.conn
			}
		}
		c.mu.Unlock()
		c.eng.End(reset)
	}
}

func (c *Capture) decide(key flowKey, v6 bool) *flow {
	rows := tcpRows(v6)
	pid := 0
	for _, r := range rows {
		if r.local.Port() == key.local.Port() && r.remote == key.remote {
			pid = r.pid
			break
		}
	}
	pr := processInfo(pid)
	if pid == 0 {
		pr = engine.Process{}
	}
	pr.IsProxy = listensAsProxy(c.eng.Profile(), pid, rows)
	f := &flow{key: key, seen: time.Now()}
	f.verdict, f.conn = c.eng.Decide(pr, key.remote.Addr(), int(key.remote.Port()))
	c.mu.Lock()
	c.flows[key] = f
	if f.verdict == engine.Relay {
		c.peers[netip.AddrPortFrom(key.remote.Addr(), key.local.Port())] = f
	}
	c.mu.Unlock()
	return f
}

// listensAsProxy detects a local proxy client (xray, Shadowsocks, ...) so that
// its own upstream traffic is not fed back into it.
func listensAsProxy(p *profile.Profile, pid int, rows []sockRow) bool {
	if pid == 0 {
		return false
	}
	ports := map[int]bool{}
	for _, px := range p.Proxies {
		ip, err := netip.ParseAddr(px.Address)
		if px.Address == "localhost" || (err == nil && ip.IsLoopback()) {
			ports[px.Port] = true
		}
	}
	if len(ports) == 0 {
		return false
	}
	for _, r := range append(append(rows, tcpRows(false)...), tcpRows(true)...) {
		if r.pid == pid && r.state == stateListen && ports[int(r.local.Port())] {
			return true
		}
	}
	return false
}

func (c *Capture) udp(h handle, p packet.Packet, a *divertAddr) {
	prof := c.eng.Profile()
	dport, sport := p.DstPort(), p.SrcPort()
	if dport == 53 {
		if _, own := c.ownPorts.Load(sport); !own && engine.DNSViaProxy(prof) && c.dnsQuery(h, p, a, prof) {
			return
		}
		h.send(p.B, a)
		return
	}
	o := prof.Options
	if o.LeakPrevention && (dport == 5355 || dport == 5353 || dport == 137) {
		return // LLMNR, mDNS and NetBIOS name lookups
	}
	dst := p.Dst().Unmap()
	if (o.AntiWebRTC || o.LeakPrevention) && !dst.IsPrivate() && packet.IsSTUN(p.Payload()) &&
		c.blockUDP(prof, sport, netip.AddrPortFrom(dst, uint16(dport)), p.V6) {
		return
	}
	if (o.UDPMode == profile.UDPBypass && !o.LeakPrevention) || (o.UDPMode == profile.UDPBlockQUIC && !o.LeakPrevention && dport != 443) ||
		dst.IsPrivate() || dst.IsMulticast() || dst.IsLinkLocalUnicast() || dport == 67 || dport == 123 {
		h.send(p.B, a)
		return
	}
	if c.blockUDP(prof, sport, netip.AddrPortFrom(dst, uint16(dport)), p.V6) {
		return // drop: the application falls back to TCP
	}
	h.send(p.B, a)
}

// blockUDP applies the rules to a datagram. Verdicts are cached briefly because
// looking up the owning process for every packet would be slow. It is only
// called from the packet loop.
func (c *Capture) blockUDP(prof *profile.Profile, sport int, dst netip.AddrPort, v6 bool) bool {
	key := udpKey{sport, dst}
	if v, ok := c.udpSeen[key]; ok && v.prof == prof && time.Since(v.at) < 5*time.Second {
		return v.block
	}
	block := false
	pid := udpOwner(sport, v6)
	pr := processInfo(pid)
	switch {
	case pid == 0:
		block = prof.Options.LeakPrevention // unknown owner: fail closed
	case !pr.Self && !listensAsProxy(prof, pid, nil):
		block = rules.Match(prof, rules.Target{AppPath: pr.Path, IP: dst.Addr(), Port: int(dst.Port())}).Action != "Direct"
	}
	if c.udpSeen == nil || len(c.udpSeen) > 4096 {
		c.udpSeen = map[udpKey]udpVerdict{}
	}
	c.udpSeen[key] = udpVerdict{block, prof, time.Now()}
	return block
}

// dnsQuery answers a query locally when names are resolved by the proxy.
func (c *Capture) dnsQuery(h handle, p packet.Packet, a *divertAddr, prof *profile.Profile) bool {
	q, ok := packet.ParseQuery(p.Payload())
	if !ok || engine.Excluded(prof, q.Name) {
		return false
	}
	reply := func(p packet.Packet, a divertAddr, ip netip.Addr) {
		out := packet.UDPReply(p, packet.Answer(p.Payload(), q, ip, 10))
		a.Bits &^= bitOutbound
		h.inject(out, &a)
	}
	switch q.Type {
	case packet.TypeA:
		if !prof.Options.TryLocalFirst || prof.Options.LeakPrevention {
			reply(p, *a, c.eng.FakeIP(q.Name))
			return true
		}
		cp, _ := packet.Parse(append([]byte{}, p.B...))
		ca := *a
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if _, err := c.resolve(ctx, q.Name); err == nil {
				h.send(cp.B, &ca)
			} else {
				reply(cp, ca, c.eng.FakeIP(q.Name))
			}
		}()
		return true
	case packet.TypeAAAA, packet.TypeHTTPS:
		if prof.Options.TryLocalFirst && !prof.Options.LeakPrevention {
			return false
		}
		reply(p, *a, netip.Addr{})
		return true
	}
	if prof.Options.BlockNonA || prof.Options.LeakPrevention {
		reply(p, *a, netip.Addr{})
		return true
	}
	return false
}

func (c *Capture) sniff(h handle) {
	defer c.wg.Done()
	buf := make([]byte, 65535)
	var a divertAddr
	for {
		n, err := h.recv(buf, &a)
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_DATA) || !c.Running() {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if p, ok := packet.Parse(buf[:n]); ok && p.Proto == packet.UDP {
			if name, ips := packet.Addresses(p.Payload()); len(ips) > 0 {
				c.eng.Learn(name, ips)
			}
		}
	}
}

// reap forgets flows whose sockets are gone.
func (c *Capture) reap(quit chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-quit:
			return
		case <-t.C:
		}
		live := map[flowKey]bool{}
		for _, r := range append(tcpRows(false), tcpRows(true)...) {
			live[flowKey{r.local, r.remote}] = true
		}
		var gone []*engine.Conn
		c.mu.Lock()
		for k, f := range c.flows {
			if !live[k] && time.Since(f.seen) > time.Minute {
				if f.verdict == engine.Pass {
					gone = append(gone, f.conn)
				}
				delete(c.flows, k)
				peer := netip.AddrPortFrom(k.remote.Addr(), k.local.Port())
				if c.peers[peer] == f {
					delete(c.peers, peer)
				}
			}
		}
		c.mu.Unlock()
		for _, conn := range gone {
			c.eng.End(conn)
		}
	}
}

// ---- our own DNS client ----

func dnsServers() []netip.Addr {
	size := uint32(32 << 10)
	for range 3 {
		b := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		var out []netip.Addr
		for ad := first; ad != nil; ad = ad.Next {
			if ad.OperStatus != windows.IfOperStatusUp {
				continue
			}
			for d := ad.FirstDnsServerAddress; d != nil; d = d.Next {
				if ip, ok := netip.AddrFromSlice(d.Address.IP()); ok {
					ip = ip.Unmap()
					if ip.Is4() || !(ip.As16()[0] == 0xfe && ip.As16()[1] == 0xc0) { // skip fec0:: placeholders
						out = append(out, ip)
					}
				}
			}
		}
		return out
	}
	return nil
}

func (c *Capture) resolve(ctx context.Context, host string) (string, error) {
	if _, err := netip.ParseAddr(host); err == nil {
		return host, nil
	}
	for _, server := range dnsServers() {
		conn, err := net.Dial("udp", net.JoinHostPort(server.String(), "53"))
		if err != nil {
			continue
		}
		port := conn.LocalAddr().(*net.UDPAddr).Port
		c.ownPorts.Store(port, true)
		id := uint16(rand.Uint32())
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		var found []netip.Addr
		if _, err = conn.Write(packet.Query(id, host, packet.TypeA)); err == nil {
			b := make([]byte, 1500)
			if n, err := conn.Read(b); err == nil && n > 12 && binary.BigEndian.Uint16(b) == id {
				_, found = packet.Addresses(b[:n])
			}
		}
		conn.Close()
		time.AfterFunc(time.Second, func() { c.ownPorts.Delete(port) })
		if len(found) > 0 {
			return found[0].String(), nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return "", errors.New("cannot resolve " + host)
}

// dial resolves proxy hostnames with our own client to avoid resolution loops.
func (c *Capture) dial(ctx context.Context, address string) (net.Conn, error) {
	if host, port, err := net.SplitHostPort(address); err == nil {
		if ip, err := c.resolve(ctx, host); err == nil {
			address = net.JoinHostPort(ip, port)
		}
	}
	return proxy.Direct(ctx, address)
}
