// Package packet edits IP/TCP/UDP headers and DNS messages.
package packet

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
)

const (
	TCP = 6
	UDP = 17

	FIN = 0x01
	SYN = 0x02
	RST = 0x04
	ACK = 0x10
)

// Packet is a view over a raw IP packet.
type Packet struct {
	B     []byte
	V6    bool
	Proto int
	L4    int // offset of the transport header
}

// Parse accepts unfragmented IPv4/IPv6 TCP and UDP packets.
func Parse(b []byte) (Packet, bool) {
	p := Packet{B: b}
	if len(b) < 20 {
		return p, false
	}
	switch b[0] >> 4 {
	case 4:
		p.L4 = int(b[0]&15) * 4
		if p.L4 < 20 || binary.BigEndian.Uint16(b[6:])&0x1fff != 0 {
			return p, false
		}
		p.Proto = int(b[9])
	case 6:
		if len(b) < 40 {
			return p, false
		}
		p.V6, p.L4 = true, 40
		next := int(b[6])
		for next == 0 || next == 43 || next == 60 { // skip extension headers
			if len(b) < p.L4+8 {
				return p, false
			}
			next, p.L4 = int(b[p.L4]), p.L4+(int(b[p.L4+1])+1)*8
		}
		p.Proto = next
	default:
		return p, false
	}
	min := 8
	if p.Proto == TCP {
		min = 20
	} else if p.Proto != UDP {
		return p, false
	}
	return p, len(b) >= p.L4+min
}

func (p Packet) addrs() (src, dst []byte) {
	if p.V6 {
		return p.B[8:24], p.B[24:40]
	}
	return p.B[12:16], p.B[16:20]
}

func (p Packet) Src() netip.Addr { s, _ := p.addrs(); a, _ := netip.AddrFromSlice(s); return a }
func (p Packet) Dst() netip.Addr { _, d := p.addrs(); a, _ := netip.AddrFromSlice(d); return a }
func (p Packet) SrcPort() int    { return int(binary.BigEndian.Uint16(p.B[p.L4:])) }
func (p Packet) DstPort() int    { return int(binary.BigEndian.Uint16(p.B[p.L4+2:])) }
func (p Packet) SetSrcPort(v int) {
	binary.BigEndian.PutUint16(p.B[p.L4:], uint16(v))
}
func (p Packet) SetDstPort(v int) {
	binary.BigEndian.PutUint16(p.B[p.L4+2:], uint16(v))
}
func (p Packet) Flags() byte { return p.B[p.L4+13] }

// Swap exchanges source and destination addresses.
func (p Packet) Swap() {
	s, d := p.addrs()
	var t [16]byte
	n := copy(t[:], s)
	copy(s, d)
	copy(d, t[:n])
}

// Payload returns the UDP payload.
func (p Packet) Payload() []byte { return p.B[p.L4+8:] }

func header(src, dst netip.Addr, proto, l4len int) []byte {
	if src.Is4() {
		b := make([]byte, 20+l4len)
		b[0], b[8], b[9] = 0x45, 64, byte(proto)
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
		copy(b[12:], src.AsSlice())
		copy(b[16:], dst.AsSlice())
		return b
	}
	b := make([]byte, 40+l4len)
	b[0], b[6], b[7] = 0x60, byte(proto), 64
	binary.BigEndian.PutUint16(b[4:], uint16(l4len))
	copy(b[8:], src.AsSlice())
	copy(b[24:], dst.AsSlice())
	return b
}

// UDPReply builds the answer to a UDP packet with the given payload.
// Checksums are left for the caller to compute.
func UDPReply(q Packet, payload []byte) []byte {
	b := header(q.Dst(), q.Src(), UDP, 8+len(payload))
	l4 := len(b) - 8 - len(payload)
	binary.BigEndian.PutUint16(b[l4:], uint16(q.DstPort()))
	binary.BigEndian.PutUint16(b[l4+2:], uint16(q.SrcPort()))
	binary.BigEndian.PutUint16(b[l4+4:], uint16(8+len(payload)))
	copy(b[l4+8:], payload)
	return b
}

// Reset builds a TCP RST that refuses the SYN q.
func Reset(q Packet) []byte {
	b := header(q.Dst(), q.Src(), TCP, 20)
	l4 := len(b) - 20
	binary.BigEndian.PutUint16(b[l4:], uint16(q.DstPort()))
	binary.BigEndian.PutUint16(b[l4+2:], uint16(q.SrcPort()))
	binary.BigEndian.PutUint32(b[l4+8:], binary.BigEndian.Uint32(q.B[q.L4+4:])+1)
	b[l4+12], b[l4+13] = 5<<4, RST|ACK
	return b
}

// ---- DNS ----

const (
	TypeA     = 1
	TypeAAAA  = 28
	TypeHTTPS = 65
)

// Question is the first question of a DNS query.
type Question struct {
	Name string
	Type int
	end  int
}

func readName(m []byte, off int) (string, int, error) {
	var labels []string
	next, jumps := -1, 0
	for {
		if off >= len(m) {
			return "", 0, errors.New("short name")
		}
		n := int(m[off])
		switch {
		case n == 0:
			if next < 0 {
				next = off + 1
			}
			return strings.ToLower(strings.Join(labels, ".")), next, nil
		case n&0xC0 == 0xC0:
			if off+1 >= len(m) || jumps > 10 {
				return "", 0, errors.New("bad pointer")
			}
			if next < 0 {
				next = off + 2
			}
			off, jumps = (n&0x3F)<<8|int(m[off+1]), jumps+1
		default:
			if off+1+n > len(m) || len(labels) > 127 {
				return "", 0, errors.New("short label")
			}
			labels = append(labels, string(m[off+1:off+1+n]))
			off += 1 + n
		}
	}
}

// ParseQuery reads a standard single-question query.
func ParseQuery(m []byte) (Question, bool) {
	if len(m) < 12 || m[2]&0xF8 != 0 || binary.BigEndian.Uint16(m[4:]) != 1 {
		return Question{}, false
	}
	name, off, err := readName(m, 12)
	if err != nil || off+4 > len(m) {
		return Question{}, false
	}
	return Question{Name: name, Type: int(binary.BigEndian.Uint16(m[off:])), end: off + 4}, true
}

// Answer builds a response to query. An invalid ip yields an empty answer.
func Answer(query []byte, q Question, ip netip.Addr, ttl uint32) []byte {
	r := append([]byte{}, query[:q.end]...)
	r[2], r[3] = 0x81, 0x80
	for i := 6; i < 12; i++ {
		r[i] = 0
	}
	if ip.IsValid() {
		r[7] = 1
		typ := TypeA
		if ip.Is6() {
			typ = TypeAAAA
		}
		r = append(r, 0xC0, 12)
		r = binary.BigEndian.AppendUint16(r, uint16(typ))
		r = binary.BigEndian.AppendUint16(r, 1)
		r = binary.BigEndian.AppendUint32(r, ttl)
		s := ip.AsSlice()
		r = binary.BigEndian.AppendUint16(r, uint16(len(s)))
		r = append(r, s...)
	}
	return r
}

// Query builds a DNS query for name.
func Query(id uint16, name string, typ int) []byte {
	m := []byte{byte(id >> 8), byte(id), 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if len(l) > 63 {
			l = l[:63]
		}
		m = append(append(m, byte(len(l))), l...)
	}
	return append(m, 0, 0, byte(typ), 0, 1)
}

// Addresses returns the queried name and the A/AAAA records of a response.
func Addresses(m []byte) (string, []netip.Addr) {
	if len(m) < 12 || m[2]&0x80 == 0 || binary.BigEndian.Uint16(m[4:]) != 1 {
		return "", nil
	}
	name, off, err := readName(m, 12)
	if err != nil {
		return "", nil
	}
	off += 4
	var out []netip.Addr
	for i := 0; i < int(binary.BigEndian.Uint16(m[6:])); i++ {
		_, n, err := readName(m, off)
		if err != nil || n+10 > len(m) {
			break
		}
		typ, l := int(binary.BigEndian.Uint16(m[n:])), int(binary.BigEndian.Uint16(m[n+8:]))
		off = n + 10 + l
		if off > len(m) {
			break
		}
		if (typ == TypeA && l == 4) || (typ == TypeAAAA && l == 16) {
			a, _ := netip.AddrFromSlice(m[n+10 : off])
			out = append(out, a)
		}
	}
	return name, out
}

// IsSTUN reports whether a UDP payload is a STUN or TURN message, which is how
// WebRTC discovers the public address of this machine.
func IsSTUN(b []byte) bool {
	return len(b) >= 20 && b[0]&0xC0 == 0 && binary.BigEndian.Uint32(b[4:]) == 0x2112A442
}

// TCPData returns the sequence number and the data length of a TCP packet.
func (p Packet) TCPData() (seq uint32, n int) {
	seq = binary.BigEndian.Uint32(p.B[p.L4+4:])
	end := len(p.B)
	// Trust the IP header over the buffer, which can hold padding.
	if p.V6 {
		if l := 40 + int(binary.BigEndian.Uint16(p.B[4:])); l > 40 && l < end {
			end = l
		}
	} else if l := int(binary.BigEndian.Uint16(p.B[2:])); l > 0 && l < end {
		end = l
	}
	return seq, max(0, end-p.L4-int(p.B[p.L4+12]>>4)*4)
}

// Meter counts the bytes of one direction of a TCP stream by how far its
// sequence numbers advance, so that retransmissions are not counted twice.
type Meter struct {
	next uint32
	set  bool
}

// Add returns how many new bytes the segment brings.
func (m *Meter) Add(seq uint32, n int) int {
	if n <= 0 {
		return 0
	}
	end := seq + uint32(n)
	if !m.set {
		m.set, m.next = true, end
		return n
	}
	d := int32(end - m.next)
	if d <= 0 {
		return 0
	}
	m.next = end
	if d > 16<<20 { // not the same stream any more
		return n
	}
	return int(d)
}
