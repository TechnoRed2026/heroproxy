// Package proxy connects through SOCKS4/4a/5, HTTPS (CONNECT) and HTTP proxies
// and proxy chains.
package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"

	"heroproxy/internal/profile"
)

// DialFunc opens a plain TCP connection.
type DialFunc func(ctx context.Context, address string) (net.Conn, error)

// Direct dials without a proxy.
func Direct(ctx context.Context, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", address)
}

func addr(p *profile.Proxy) string { return net.JoinHostPort(p.Address, strconv.Itoa(p.Port)) }

// Handshake asks the proxy on the other end of c to connect to host:port.
func Handshake(c net.Conn, p *profile.Proxy, host string, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("bad port")
	}
	switch p.Type {
	case "SOCKS5":
		return c, socks5(c, p, host, port)
	case "SOCKS4", "SOCKS4A":
		return c, socks4(c, p, host, port)
	case "HTTPS", "HTTP":
		return connect(c, p, host, port)
	}
	return nil, fmt.Errorf("unsupported proxy type %q", p.Type)
}

func socks5(c net.Conn, p *profile.Proxy, host string, port int) error {
	methods := []byte{5, 1, 0}
	if p.Auth {
		methods = []byte{5, 2, 0, 2}
	}
	if _, err := c.Write(methods); err != nil {
		return err
	}
	var h [4]byte
	if _, err := io.ReadFull(c, h[:2]); err != nil {
		return err
	}
	if h[0] != 5 {
		return errors.New("not a SOCKS5 proxy")
	}
	switch h[1] {
	case 0:
	case 2:
		if !p.Auth || len(p.Username) > 255 || len(p.Password) > 255 {
			return errors.New("proxy requires authentication")
		}
		m := append([]byte{1, byte(len(p.Username))}, p.Username...)
		m = append(append(m, byte(len(p.Password))), p.Password...)
		if _, err := c.Write(m); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, h[:2]); err != nil {
			return err
		}
		if h[1] != 0 {
			return errors.New("proxy authentication failed")
		}
	default:
		return errors.New("proxy rejected every authentication method")
	}
	req := []byte{5, 1, 0}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.Is4() {
			req = append(req, 1)
		} else {
			req = append(req, 4)
		}
		req = append(req, ip.AsSlice()...)
	} else {
		if len(host) > 255 {
			return errors.New("hostname too long")
		}
		req = append(append(req, 3, byte(len(host))), host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		return err
	}
	if _, err := io.ReadFull(c, h[:4]); err != nil {
		return err
	}
	if h[1] != 0 {
		msg := []string{"", "general failure", "not allowed by ruleset", "network unreachable", "host unreachable", "connection refused", "TTL expired", "command not supported", "address type not supported"}
		if int(h[1]) < len(msg) {
			return errors.New("SOCKS5: " + msg[h[1]])
		}
		return fmt.Errorf("SOCKS5 error %d", h[1])
	}
	n := 0
	switch h[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		if _, err := io.ReadFull(c, h[:1]); err != nil {
			return err
		}
		n = int(h[0])
	default:
		return errors.New("SOCKS5: bad reply")
	}
	_, err := io.CopyN(io.Discard, c, int64(n)+2)
	return err
}

func socks4(c net.Conn, p *profile.Proxy, host string, port int) error {
	req := binary.BigEndian.AppendUint16([]byte{4, 1}, uint16(port))
	ip, err := netip.ParseAddr(host)
	name := ""
	if err == nil && ip.Unmap().Is4() {
		req = append(req, ip.Unmap().AsSlice()...)
	} else if err == nil {
		return errors.New("SOCKS4 does not support IPv6")
	} else if p.Type == "SOCKS4A" {
		req, name = append(req, 0, 0, 0, 1), host
	} else {
		ips, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip4", host)
		if err != nil || len(ips) == 0 {
			return errors.New("SOCKS4 needs an IPv4 address; use SOCKS4A or SOCKS5 for hostnames")
		}
		req = append(req, ips[0].Unmap().AsSlice()...)
	}
	if p.Auth {
		req = append(req, p.Username...)
	}
	req = append(req, 0)
	if name != "" {
		req = append(append(req, name...), 0)
	}
	if _, err := c.Write(req); err != nil {
		return err
	}
	var r [8]byte
	if _, err := io.ReadFull(c, r[:]); err != nil {
		return err
	}
	if r[1] != 0x5A {
		return fmt.Errorf("SOCKS4 request rejected (0x%02x)", r[1])
	}
	return nil
}

// AuthHeader is the Proxy-Authorization value for p, or "".
func AuthHeader(p *profile.Proxy) string {
	if !p.Auth {
		return ""
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(p.Username+":"+p.Password))
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b bufConn) CloseWrite() error {
	if c, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return nil
}

func connect(c net.Conn, p *profile.Proxy, host string, port int) (net.Conn, error) {
	target := net.JoinHostPort(host, strconv.Itoa(port))
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\nProxy-Connection: keep-alive\r\n"
	if a := AuthHeader(p); a != "" {
		req += "Proxy-Authorization: " + a + "\r\n"
	}
	if _, err := io.WriteString(c, req+"\r\n"); err != nil {
		return nil, err
	}
	br := bufio.NewReader(c)
	res, err := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("proxy answered %s", res.Status)
	}
	return bufConn{c, br}, nil
}

// Chain dials host:port through every hop in order.
func Chain(ctx context.Context, dial DialFunc, hops []*profile.Proxy, host string, port int) (net.Conn, error) {
	if len(hops) == 0 {
		return nil, errors.New("no proxy configured")
	}
	c, err := dial(ctx, addr(hops[0]))
	if err != nil {
		return nil, fmt.Errorf("proxy %s unreachable: %w", hops[0].Name(), err)
	}
	if d, ok := ctx.Deadline(); ok {
		c.SetDeadline(d)
	}
	raw := c
	for i, h := range hops {
		next, nport := host, port
		if i+1 < len(hops) {
			next, nport = hops[i+1].Address, hops[i+1].Port
		}
		out, err := Handshake(c, h, next, nport)
		if err != nil {
			raw.Close()
			return nil, fmt.Errorf("%s: %w", h.Name(), err)
		}
		c = out
	}
	raw.SetDeadline(time.Time{})
	return c, nil
}

var balance atomic.Uint64

// Via dials host:port the way a rule's action says ("Proxy" or "Chain").
// It also returns a label describing the path taken.
func Via(ctx context.Context, dial DialFunc, p *profile.Profile, r *profile.Rule, host string, port int) (net.Conn, string, error) {
	if r.Action == "Proxy" {
		px := p.ProxyByID(r.Ref)
		if px == nil {
			return nil, "", errors.New("rule refers to a missing proxy")
		}
		c, err := Chain(ctx, dial, []*profile.Proxy{px}, host, port)
		return c, px.Name(), err
	}
	ch := p.ChainByID(r.Ref)
	if ch == nil {
		return nil, "", errors.New("rule refers to a missing chain")
	}
	var hops []*profile.Proxy
	for _, it := range ch.Items {
		if px := p.ProxyByID(it.ID); px != nil && it.Enabled {
			hops = append(hops, px)
		}
	}
	if len(hops) == 0 {
		return nil, ch.Name, errors.New("chain has no enabled proxies")
	}
	switch ch.Type {
	case "redundancy", "load_balancing":
		start := 0
		if ch.Type == "load_balancing" {
			start = int(balance.Add(1) % uint64(len(hops)))
		}
		var last error
		for i := range hops {
			h := hops[(start+i)%len(hops)]
			sub, cancel := context.WithTimeout(ctx, 8*time.Second)
			c, err := Chain(sub, dial, []*profile.Proxy{h}, host, port)
			cancel()
			if err == nil {
				return c, ch.Name + " → " + h.Name(), nil
			}
			last = err
		}
		return nil, ch.Name, last
	}
	c, err := Chain(ctx, dial, hops, host, port)
	return c, ch.Name, err
}

// Check connects through p to a test server and reports the round-trip time.
func Check(p *profile.Proxy, host string, port int) (time.Duration, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	start := time.Now()
	c, err := Chain(ctx, Direct, []*profile.Proxy{p}, host, port)
	if err != nil {
		return 0, "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(8 * time.Second))
	if port != 80 {
		return time.Since(start), "tunnel established", nil
	}
	fmt.Fprintf(c, "HEAD / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host)
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "HEAD"})
	if err != nil {
		return 0, "", err
	}
	return time.Since(start), res.Status, nil
}
