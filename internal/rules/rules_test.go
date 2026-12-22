package rules

import (
	"net/netip"
	"testing"

	"heroproxy/internal/profile"
)

func TestMatch(t *testing.T) {
	p := &profile.Profile{Rules: []*profile.Rule{
		{Enabled: true, Name: "lan", Targets: "192.168.*.*; 10.0.0.0/8; 172.16.0.1-172.16.0.9", Action: "Direct"},
		{Enabled: false, Name: "off", Action: "Block"},
		{Enabled: true, Name: "app", Apps: `chrome.exe; "my app.exe"; C:\Tools\*`, Ports: "80; 8000-9000", Action: "Proxy"},
		{Enabled: true, Name: "host", Targets: "*.example.com", Action: "Block"},
		{Enabled: true, Name: "Default", Action: "Direct"},
	}}
	cases := []struct {
		app, ip, host string
		port          int
		want          string
	}{
		{`C:\x\Chrome.EXE`, "192.168.1.1", "", 80, "lan"},
		{`x.exe`, "10.9.9.9", "", 1, "lan"},
		{`x.exe`, "172.16.0.5", "", 1, "lan"},
		{`x.exe`, "172.16.0.10", "", 1, "Default"},
		{`C:\x\Chrome.EXE`, "1.2.3.4", "", 8443, "app"},
		{`C:\x\my app.exe`, "1.2.3.4", "", 80, "app"},
		{`C:\Tools\a\b.exe`, "1.2.3.4", "", 80, "app"},
		{`C:\x\chrome.exe`, "1.2.3.4", "", 443, "Default"},
		{`z.exe`, "1.2.3.4", "www.example.com", 443, "host"},
	}
	for _, c := range cases {
		got := Match(p, Target{AppPath: c.app, IP: netip.MustParseAddr(c.ip), Host: c.host, Port: c.port}).Name
		if got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}
