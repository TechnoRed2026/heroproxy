package profile

import (
	"strings"
	"testing"
)

const sample = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<ProxifierProfile version="101" platform="Windows" product_id="0" product_minver="310">
	<Options>
		<Resolve>
			<AutoModeDetection enabled="false" />
			<ViaProxy enabled="true"><TryLocalDnsFirst enabled="false" /></ViaProxy>
			<ExclusionList>%ComputerName%; localhost; *.local</ExclusionList>
		</Resolve>
		<Encryption mode="basic" />
		<HttpProxiesSupport enabled="false" />
		<HandleDirectConnections enabled="false" />
		<ConnectionLoopDetection enabled="true" />
		<ProcessServices enabled="false" />
		<ProcessOtherUsers enabled="true" />
	</Options>
	<ProxyList>
		<Proxy id="100" type="SOCKS5">
			<Address>127.0.0.1</Address><Port>10808</Port><Options>48</Options>
			<Authentication enabled="true"><Username>u</Username><Password>AAAAciphertext</Password></Authentication>
		</Proxy>
		<Proxy id="101" type="HTTPS"><Address>p.example</Address><Port>443</Port></Proxy>
	</ProxyList>
	<ChainList>
		<Chain id="102" type="redundancy"><Name>Both</Name><Proxy enabled="true">100</Proxy><Proxy enabled="false">101</Proxy></Chain>
	</ChainList>
	<RuleList>
		<Rule enabled="true"><Name>Localhost</Name><Targets>localhost; 127.0.0.1; %ComputerName%; ::1</Targets><Action type="Direct" /></Rule>
		<Rule enabled="false"><Name>Git</Name><Applications>*git*.exe; "my app.exe"</Applications><Ports>80; 443</Ports><Action type="Chain">102</Action></Rule>
		<Rule enabled="true"><Name>Default</Name><Action type="Proxy">100</Action></Rule>
	</RuleList>
</ProxifierProfile>`

func TestImportProxifier(t *testing.T) {
	p, warn, err := Parse([]byte(sample), Keys{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Proxies) != 2 || len(p.Chains) != 1 || len(p.Rules) != 3 {
		t.Fatalf("counts: %d %d %d", len(p.Proxies), len(p.Chains), len(p.Rules))
	}
	if len(warn) != 1 || p.Proxies[0].Password != "" || p.Proxies[0].Username != "u" {
		t.Fatalf("encrypted password handling: %v %+v", warn, p.Proxies[0])
	}
	o := p.Options
	if o.AutoDNS || !o.DNSViaProxy || o.HandleDirect || !o.ProcessOtherUser || o.Encryption != EncNone {
		t.Fatalf("options: %+v", o)
	}
	if p.Chains[0].Items[1].Enabled || p.Rules[1].Ref != 102 || p.Rules[1].Enabled || p.Rules[2].Ref != 100 {
		t.Fatal("chain or rule mismatch")
	}
}

func TestRoundTripAndMaster(t *testing.T) {
	p, _, _ := Parse([]byte(sample), Keys{})
	p.Proxies[0].Password = `p<&>"ß`
	for _, mode := range []string{EncNone, EncMaster} {
		p.Options.Encryption = mode
		b, err := Marshal(p, Keys{Master: "secret"})
		if err != nil {
			t.Fatal(err)
		}
		if mode == EncMaster {
			if strings.Contains(string(b), "ß") {
				t.Fatal("password stored in clear")
			}
			if _, _, err := Parse(b, Keys{Master: "wrong"}); err != ErrMaster {
				t.Fatalf("wrong password: %v", err)
			}
		}
		q, warn, err := Parse(b, Keys{Master: "secret"})
		if err != nil || len(warn) != 0 {
			t.Fatal(err, warn)
		}
		if q.Proxies[0].Password != p.Proxies[0].Password || len(q.Rules) != 3 || q.Rules[1].Apps != p.Rules[1].Apps || q.Options != p.Options {
			t.Fatalf("round trip differs: %+v", q.Options)
		}
	}
}

func TestUTF16(t *testing.T) {
	b := []byte{0xFF, 0xFE}
	for _, r := range strings.Replace(sample, "UTF-8", "UTF-16", 1) {
		b = append(b, byte(r), byte(r>>8))
	}
	if _, _, err := Parse(b, Keys{}); err != nil {
		t.Fatal(err)
	}
}
