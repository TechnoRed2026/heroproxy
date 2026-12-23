package discover

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func serve(t *testing.T, reply func([]byte) []byte) netip.AddrPort {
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
			go func() {
				defer c.Close()
				b := make([]byte, 512)
				n, _ := c.Read(b)
				c.Write(reply(b[:n]))
			}()
		}
	}()
	return netip.MustParseAddrPort(l.Addr().String())
}

func TestScan(t *testing.T) {
	socks := serve(t, func(b []byte) []byte {
		if b[0] == 5 {
			return []byte{5, 2}
		}
		return nil
	})
	gateway := serve(t, func(b []byte) []byte {
		if b[0] == 'C' {
			return []byte("HTTP/1.1 503 Service Unavailable\r\n\r\n")
		}
		return nil
	})
	web := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(web.Close)
	got := Scan([]Listener{
		{socks, "xray.exe"}, {gateway, "clash.exe"}, {netip.MustParseAddrPort(web.Listener.Addr().String()), "web.exe"},
		{netip.MustParseAddrPort("192.0.2.1:1080"), "not-local.exe"},
	})
	kinds := map[string]Found{}
	for _, f := range got {
		kinds[f.App] = f
	}
	if len(got) != 2 || kinds["xray.exe"].Type != "SOCKS5" || !kinds["xray.exe"].Auth || kinds["clash.exe"].Type != "HTTPS" {
		t.Fatalf("%+v", got)
	}
}
