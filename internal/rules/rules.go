// Package rules matches connections against proxification rules.
package rules

import (
	"net/netip"
	"os"
	"strconv"
	"strings"

	"heroproxy/internal/profile"
)

// Target describes one outgoing connection.
type Target struct {
	AppPath string // full path or bare exe name
	IP      netip.Addr
	Host    string // may be empty
	Port    int
}

// Split breaks a Proxifier list ("a.exe; \"b c.exe\", d") into items.
func Split(s string) []string {
	var out []string
	var b strings.Builder
	quoted := false
	flush := func() {
		if v := strings.TrimSpace(b.String()); v != "" {
			out = append(out, v)
		}
		b.Reset()
	}
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case (r == ';' || r == ',' || r == '\n' || r == '\r') && !quoted:
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// Wildcard matches * and ? case-insensitively.
func Wildcard(pat, s string) bool {
	p, t := []rune(strings.ToLower(pat)), []rune(strings.ToLower(s))
	pi, ti, star, mark := 0, 0, -1, 0
	for ti < len(t) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ti
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == t[ti]):
			pi++
			ti++
		case star >= 0:
			mark++
			pi, ti = star+1, mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func expand(s string) string {
	if strings.Contains(strings.ToLower(s), "%computername%") {
		h, _ := os.Hostname()
		i := strings.Index(strings.ToLower(s), "%computername%")
		s = s[:i] + h + s[i+len("%computername%"):]
	}
	return s
}

func matchApp(list, path string) bool {
	items := Split(list)
	if len(items) == 0 || (len(items) == 1 && strings.EqualFold(items[0], "any")) {
		return true
	}
	full := strings.ReplaceAll(path, "/", `\`)
	base := full[strings.LastIndexByte(full, '\\')+1:]
	for _, p := range items {
		p = strings.ReplaceAll(p, "/", `\`)
		if strings.Contains(p, `\`) {
			if Wildcard(p, full) {
				return true
			}
		} else if Wildcard(p, base) {
			return true
		}
	}
	return false
}

// HostMatch reports whether any pattern in list matches the IP or hostname.
func HostMatch(list string, ip netip.Addr, host string) bool {
	items := Split(list)
	if len(items) == 0 {
		return true
	}
	ip = ip.Unmap()
	ips := ""
	if ip.IsValid() {
		ips = ip.String()
	}
	for _, p := range items {
		p = expand(p)
		if lo, hi, ok := strings.Cut(p, "-"); ok {
			a, e1 := netip.ParseAddr(strings.TrimSpace(lo))
			b, e2 := netip.ParseAddr(strings.TrimSpace(hi))
			if e1 == nil && e2 == nil {
				if ip.IsValid() && ip.Compare(a) >= 0 && ip.Compare(b) <= 0 {
					return true
				}
				continue
			}
		}
		if pre, err := netip.ParsePrefix(p); err == nil {
			if ip.IsValid() && pre.Contains(ip) {
				return true
			}
			continue
		}
		if a, err := netip.ParseAddr(p); err == nil {
			if ip == a.Unmap() {
				return true
			}
			continue
		}
		if ips != "" && Wildcard(p, ips) {
			return true
		}
		if host != "" && Wildcard(p, strings.TrimSuffix(host, ".")) {
			return true
		}
	}
	return false
}

func matchPort(list string, port int) bool {
	items := Split(list)
	if len(items) == 0 {
		return true
	}
	for _, p := range items {
		lo, hi, ranged := strings.Cut(p, "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		if err != nil {
			continue
		}
		b := a
		if ranged {
			if b, err = strconv.Atoi(strings.TrimSpace(hi)); err != nil {
				continue
			}
		}
		if port >= a && port <= b {
			return true
		}
	}
	return false
}

// Match returns the first enabled rule that applies.
func Match(p *profile.Profile, t Target) *profile.Rule {
	for _, r := range p.Rules {
		if r.Enabled && matchApp(r.Apps, t.AppPath) && matchPort(r.Ports, t.Port) && HostMatch(r.Targets, t.IP, t.Host) {
			return r
		}
	}
	return &profile.Rule{Name: "Default", Action: "Direct", Enabled: true}
}
