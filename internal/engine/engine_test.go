package engine

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"heroproxy/internal/profile"
)

func listen(t *testing.T, serve func(net.Conn)) (string, int) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	a := l.Addr().(*net.TCPAddr)
	return "127.0.0.1", a.Port
}

func join(a, b net.Conn) {
	go func() { io.Copy(a, b); a.Close() }()
	io.Copy(b, a)
	b.Close()
}

func echo(c net.Conn) { io.Copy(c, c); c.Close() }

// socks5 server requiring user/pass "u"/"p"; reports the requested host.
func socks5(seen chan string) func(net.Conn) {
	return func(c net.Conn) {
		br := bufio.NewReader(c)
		read := func(n int) []byte { b := make([]byte, n); io.ReadFull(br, b); return b }
		h := read(2)
		read(int(h[1]))
		c.Write([]byte{5, 2})
		u := read(int(read(2)[1]))
		p := read(int(read(1)[0]))
		if string(u) != "u" || string(p) != "p" {
			c.Write([]byte{1, 1})
			c.Close()
			return
		}
		c.Write([]byte{1, 0})
		r := read(4)
		var host string
		if r[3] == 3 {
			host = string(read(int(read(1)[0])))
		} else {
			host = net.IP(read(4)).String()
		}
		port := binary.BigEndian.Uint16(read(2))
		seen <- host + ":" + strconv.Itoa(int(port))
		out, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))))
		if err != nil {
			c.Close()
			return
		}
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		join(c, out)
	}
}

func httpConnect(c net.Conn) {
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	_, port, _ := net.SplitHostPort(req.Host)
	out, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		c.Close()
		return
	}
	io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
	join(c, out)
}

func socks4a(c net.Conn) {
	br := bufio.NewReader(c)
	h := make([]byte, 8)
	io.ReadFull(br, h)
	br.ReadString(0)
	if h[4] == 0 && h[7] != 0 {
		br.ReadString(0)
	}
	out, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(int(binary.BigEndian.Uint16(h[2:]))))
	if err != nil {
		c.Close()
		return
	}
	c.Write([]byte{0, 0x5A, 0, 0, 0, 0, 0, 0})
	join(c, out)
}

// roundTrip pushes a message through the engine as a redirected app would.
func roundTrip(t *testing.T, e *Engine, host string, port int) string {
	ip := e.FakeIP(host)
	v, c := e.Decide(Process{PID: 42, Path: `C:\a\app.exe`}, ip, port)
	if v != Relay {
		t.Fatalf("verdict %v", v)
	}
	app, relay := net.Pipe()
	go e.Serve(relay, c, func(context.Context, string) (string, error) { return "127.0.0.1", nil }, nil)
	app.SetDeadline(time.Now().Add(5 * time.Second))
	go app.Write([]byte("hello"))
	b := make([]byte, 5)
	if _, err := io.ReadFull(app, b); err != nil {
		t.Fatalf("read: %v %+v", err, e.Snapshot(0).Log)
	}
	app.Close()
	return string(b)
}

func TestProxyTypesAndChain(t *testing.T) {
	seen := make(chan string, 10)
	_, echoPort := listen(t, echo)
	_, s5 := listen(t, socks5(seen))
	_, hc := listen(t, httpConnect)
	_, s4 := listen(t, socks4a)
	p := profile.New()
	mk := func(id, port int, typ string) *profile.Proxy {
		return &profile.Proxy{ID: id, Type: typ, Address: "127.0.0.1", Port: port, Auth: typ == "SOCKS5", Username: "u", Password: "p"}
	}
	p.Proxies = []*profile.Proxy{mk(1, s5, "SOCKS5"), mk(2, hc, "HTTPS"), mk(3, s4, "SOCKS4A"), mk(4, 1, "SOCKS5")}
	p.Chains = []*profile.Chain{
		{ID: 10, Type: "simple", Name: "all", Items: []profile.ChainItem{{ID: 2, Enabled: true}, {ID: 1, Enabled: true}, {ID: 3, Enabled: true}}},
		{ID: 11, Type: "redundancy", Name: "fall", Items: []profile.ChainItem{{ID: 4, Enabled: true}, {ID: 2, Enabled: true}}},
	}
	rule := &profile.Rule{Enabled: true, Name: "r", Apps: "app.exe", Action: "Proxy"}
	p.Rules = []*profile.Rule{rule, {Name: "Default", Action: "Direct"}}
	e := New(p)
	for _, x := range []struct {
		action string
		ref    int
	}{{"Proxy", 1}, {"Proxy", 2}, {"Proxy", 3}, {"Chain", 10}, {"Chain", 11}, {"Direct", 0}} {
		rule.Action, rule.Ref = x.action, x.ref
		if got := roundTrip(t, e, "server.test", echoPort); got != "hello" {
			t.Fatal(x, got)
		}
	}
	if got := <-seen; got != "server.test:"+strconv.Itoa(echoPort) {
		t.Fatal("hostname was not passed to the proxy:", got)
	}
	if s := e.Snapshot(0); s.Failed != 0 {
		t.Fatal(s.Log)
	}
}

func TestHTTPForward(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Proxy-Authorization")
		io.WriteString(w, r.URL.String())
	}))
	defer srv.Close()
	port, _ := strconv.Atoi(srv.URL[strings.LastIndex(srv.URL, ":")+1:])
	p := profile.New()
	p.Options.HTTPProxies = true
	p.Proxies = []*profile.Proxy{{ID: 1, Type: "HTTP", Address: "127.0.0.1", Port: port, Auth: true, Username: "a", Password: "b"}}
	p.Rules = []*profile.Rule{{Name: "Default", Action: "Proxy", Ref: 1}}
	e := New(p)
	_, c := e.Decide(Process{PID: 2, Path: "x.exe"}, netip.MustParseAddr("93.184.0.1"), 80)
	app, relay := net.Pipe()
	go e.Serve(relay, c, nil, nil)
	app.SetDeadline(time.Now().Add(5 * time.Second))
	go io.WriteString(app, "GET /page HTTP/1.1\r\nHost: site.test\r\n\r\n")
	res, err := http.ReadResponse(bufio.NewReader(app), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	app.Close()
	if string(b) != "http://site.test/page" || auth != "Basic YTpi" {
		t.Fatal(string(b), auth)
	}
}

func TestDecide(t *testing.T) {
	p := profile.New()
	p.Proxies = []*profile.Proxy{{ID: 1, Type: "SOCKS5", Address: "203.0.113.9", Port: 1080}}
	p.Rules = []*profile.Rule{{Enabled: true, Name: "no", Apps: "bad.exe", Action: "Block"}, {Name: "Default", Action: "Proxy", Ref: 1}}
	p.Options.HandleDirect = false
	e := New(p)
	ip := netip.MustParseAddr("1.2.3.4")
	check := func(name string, want Verdict, pr Process, addr netip.Addr, port int) {
		if v, _ := e.Decide(pr, addr, port); v != want {
			t.Errorf("%s: got %v", name, v)
		}
	}
	check("self", Pass, Process{PID: 1, Self: true}, ip, 443)
	check("unknown owner", Pass, Process{}, ip, 443)
	check("service", Pass, Process{PID: 9, Service: true}, ip, 443)
	check("block", Block, Process{PID: 3, Path: "bad.exe"}, ip, 443)
	check("proxy", Relay, Process{PID: 3, Path: "a.exe"}, ip, 443)
	check("local proxy client", Pass, Process{PID: 3, Path: "xray.exe", IsProxy: true}, ip, 443)
	check("to the proxy itself", Pass, Process{PID: 3, Path: "a.exe"}, netip.MustParseAddr("203.0.113.9"), 1080)
	if !DNSViaProxy(p) || Excluded(p, "example.com") || !Excluded(p, "printer.local") || !Excluded(p, "intranet") {
		t.Error("name resolution choices")
	}
}

func TestWatchedConnectionIsCountedUntilItEnds(t *testing.T) {
	p := profile.New()
	p.Options.HandleDirect = false
	e := New(p)
	v, c := e.Decide(Process{PID: 7, Path: `C:\a\game.exe`}, netip.MustParseAddr("203.0.113.9"), 443)
	if v != Pass || c == nil {
		t.Fatalf("verdict %v", v)
	}
	c.Start = time.Now().Add(-time.Hour)
	c.Sent.Add(10)
	c.Recv.Add(200)
	e.tick()
	s := e.Snapshot(0)
	if len(s.Conns) != 1 || s.Active != 1 || s.Sent != 10 || s.Recv != 200 {
		t.Fatalf("snapshot %+v", s)
	}
	c.Recv.Add(5)
	e.End(c)
	s = e.Snapshot(0)
	if s.Conns[0].Status != "closed" || s.Recv != 205 || s.Active != 0 {
		t.Fatalf("after the end: %+v", s)
	}
	if u := e.DrainUsage()["game.exe"]; u != [2]int64{10, 205} {
		t.Fatalf("usage %v", u)
	}
	if len(e.DrainUsage()) != 0 {
		t.Fatal("usage was reported twice")
	}
}
