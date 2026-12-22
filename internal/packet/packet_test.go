package packet

import (
	"net/netip"
	"testing"
)

func TestDNS(t *testing.T) {
	q := Query(7, "Example.COM", TypeA)
	qu, ok := ParseQuery(q)
	if !ok || qu.Name != "example.com" || qu.Type != TypeA {
		t.Fatal(qu, ok)
	}
	ip := netip.MustParseAddr("198.18.0.1")
	name, ips := Addresses(Answer(q, qu, ip, 10))
	if name != "example.com" || len(ips) != 1 || ips[0] != ip {
		t.Fatal(name, ips)
	}
	if _, ips := Addresses(Answer(q, qu, netip.Addr{}, 10)); len(ips) != 0 {
		t.Fatal("expected empty answer")
	}
	for i := range q { // truncated input must not panic
		ParseQuery(q[:i])
		Addresses(Answer(q, qu, ip, 1)[:i])
	}
}

func TestPackets(t *testing.T) {
	for _, pair := range [][2]string{{"10.0.0.2", "1.1.1.1"}, {"fd00::2", "2606:4700::1111"}} {
		a, b := netip.MustParseAddr(pair[0]), netip.MustParseAddr(pair[1])
		raw := header(a, b, TCP, 20)
		l4 := len(raw) - 20
		raw[l4], raw[l4+1], raw[l4+3], raw[l4+12], raw[l4+13] = 0xC0, 1, 80, 5<<4, SYN
		p, ok := Parse(raw)
		if !ok || p.Src() != a || p.Dst() != b || p.SrcPort() != 0xC001 || p.DstPort() != 80 {
			t.Fatal("parse", ok)
		}
		r, ok := Parse(Reset(p))
		if !ok || r.Src() != b || r.DstPort() != 0xC001 || r.Flags() != RST|ACK {
			t.Fatal("reset")
		}
		p.Swap()
		p.SetDstPort(5555)
		if p.Src() != b || p.Dst() != a || p.DstPort() != 5555 {
			t.Fatal("swap")
		}
		u, ok := Parse(UDPReply(p, []byte("hi")))
		if !ok || u.Src() != a || string(u.Payload()) != "hi" || u.SrcPort() != 5555 {
			t.Fatal("udp reply")
		}
	}
}

func TestSTUN(t *testing.T) {
	req := []byte{0, 1, 0, 0, 0x21, 0x12, 0xA4, 0x42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	if !IsSTUN(req) || IsSTUN(req[:19]) || IsSTUN(Query(1, "example.com", TypeA)) {
		t.Fatal("STUN detection")
	}
}
