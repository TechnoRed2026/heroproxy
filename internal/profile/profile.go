// Package profile reads and writes Proxifier-compatible .ppx profiles.
package profile

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Password encryption modes written by HeroProxy.
const (
	EncNone   = "disabled"
	EncUser   = "heroproxy-user"   // Windows DPAPI, current user
	EncMaster = "heroproxy-master" // AES-256-GCM with a master password
)

// UDP handling modes.
const (
	UDPBypass    = "mode_bypass"
	UDPBlockQUIC = "mode_block_quic"
	UDPBlockAll  = "mode_block_all"
)

type Options struct {
	AutoDNS          bool   `json:"autoDNS"`
	DNSViaProxy      bool   `json:"dnsViaProxy"`
	TryLocalFirst    bool   `json:"tryLocalFirst"`
	Exclusions       string `json:"exclusions"`
	Encryption       string `json:"encryption"`
	HTTPProxies      bool   `json:"httpProxies"`
	HandleDirect     bool   `json:"handleDirect"`
	LeakPrevention   bool   `json:"leakPrevention"`
	AntiWebRTC       bool   `json:"antiWebRTC"`
	UDPMode          string `json:"udpMode"`
	BlockNonA        bool   `json:"blockNonA"`
	ConnLoopDetect   bool   `json:"connLoop"`
	NameLoopDetect   bool   `json:"nameLoop"`
	ProcessServices  bool   `json:"services"`
	ProcessOtherUser bool   `json:"otherUsers"`
	UpdateURL        string `json:"updateURL"`
	UpdateHours      int    `json:"updateHours"`
}

type Proxy struct {
	ID       int    `json:"id"`
	Type     string `json:"type"` // SOCKS4, SOCKS4A, SOCKS5, HTTPS, HTTP
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Auth     bool   `json:"auth"`
	Username string `json:"username"`
	Password string `json:"password"`
	Label    string `json:"label"`
	Flags    string `json:"flags"` // Proxifier's <Options> bitmask, preserved
}

func (p *Proxy) Name() string {
	if p.Label != "" {
		return p.Label
	}
	return fmt.Sprintf("%s:%d", p.Address, p.Port)
}

type ChainItem struct {
	ID      int  `json:"id"`
	Enabled bool `json:"enabled"`
}

type Chain struct {
	ID    int         `json:"id"`
	Type  string      `json:"type"` // simple, redundancy, load_balancing
	Name  string      `json:"name"`
	Items []ChainItem `json:"items"`
}

type Rule struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	Apps    string `json:"apps"`
	Targets string `json:"targets"`
	Ports   string `json:"ports"`
	Action  string `json:"action"` // Direct, Block, Proxy, Chain
	Ref     int    `json:"ref"`    // proxy or chain id
}

type Profile struct {
	Options Options  `json:"options"`
	Proxies []*Proxy `json:"proxies"`
	Chains  []*Chain `json:"chains"`
	Rules   []*Rule  `json:"rules"`
}

const localTargets = "localhost; 127.0.0.1; %ComputerName%; ::1"

// New returns the profile Proxifier creates on first run.
func New() *Profile {
	return &Profile{
		Options: Options{
			AutoDNS: true, Exclusions: "%ComputerName%; localhost; *.local",
			Encryption: EncNone, UDPMode: UDPBypass, HandleDirect: true,
			ConnLoopDetect: true, NameLoopDetect: true, AntiWebRTC: true,
		},
		Proxies: []*Proxy{}, Chains: []*Chain{},
		Rules: []*Rule{
			{Enabled: true, Name: "Localhost", Targets: localTargets, Action: "Direct"},
			{Enabled: true, Name: "Default", Action: "Direct"},
		},
	}
}

func (p *Profile) ProxyByID(id int) *Proxy {
	for _, x := range p.Proxies {
		if x.ID == id {
			return x
		}
	}
	return nil
}

func (p *Profile) ChainByID(id int) *Chain {
	for _, x := range p.Chains {
		if x.ID == id {
			return x
		}
	}
	return nil
}

// Normalize repairs a profile so the rest of the program can rely on it:
// no nil entries, and exactly one Default rule, placed last.
func (p *Profile) Normalize() {
	if p.Proxies == nil {
		p.Proxies = []*Proxy{}
	}
	if p.Chains == nil {
		p.Chains = []*Chain{}
	}
	var def *Rule
	rules := []*Rule{}
	for _, r := range p.Rules {
		if r == nil {
			continue
		}
		if strings.EqualFold(r.Name, "Default") && r.Apps == "" && r.Targets == "" && r.Ports == "" {
			def = r
			continue
		}
		rules = append(rules, r)
	}
	if def == nil {
		def = &Rule{Name: "Default", Action: "Direct"}
	}
	def.Enabled, def.Name = true, "Default"
	p.Rules = append(rules, def)
	if p.Options.UDPMode == "" {
		p.Options.UDPMode = UDPBypass
	}
	if p.Options.Encryption == "" {
		p.Options.Encryption = EncNone
	}
}

// Protector encrypts secrets for the current OS user (DPAPI on Windows).
type Protector interface {
	Protect([]byte) ([]byte, error)
	Unprotect([]byte) ([]byte, error)
}

// Keys supplies what is needed to encrypt or decrypt passwords.
type Keys struct {
	User   Protector
	Master string
}

var ErrMaster = errors.New("master password required or incorrect")

func masterGCM(master string, salt []byte) (cipher.AEAD, error) {
	k, err := pbkdf2.Key(sha256.New, master, salt, 200000, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func seal(mode, plain string, k Keys) (string, error) {
	if plain == "" {
		return "", nil
	}
	switch mode {
	case EncUser:
		if k.User == nil {
			return "", errors.New("user-account encryption is only available on Windows")
		}
		b, err := k.User.Protect([]byte(plain))
		return base64.StdEncoding.EncodeToString(b), err
	case EncMaster:
		if k.Master == "" {
			return "", ErrMaster
		}
		head := make([]byte, 16+12)
		rand.Read(head)
		g, err := masterGCM(k.Master, head[:16])
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(g.Seal(head, head[16:], []byte(plain), nil)), nil
	}
	return plain, nil
}

func open(mode, stored string, k Keys) (string, error) {
	if stored == "" || mode == EncNone || mode == "" {
		return stored, nil
	}
	b, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", err
	}
	switch mode {
	case EncUser:
		if k.User == nil {
			return "", errors.New("this password was encrypted for a Windows user")
		}
		out, err := k.User.Unprotect(b)
		return string(out), err
	case EncMaster:
		if k.Master == "" || len(b) < 28 {
			return "", ErrMaster
		}
		g, err := masterGCM(k.Master, b[:16])
		if err != nil {
			return "", err
		}
		out, err := g.Open(nil, b[16:28], b[28:], nil)
		if err != nil {
			return "", ErrMaster
		}
		return string(out), nil
	}
	return "", errors.New("unknown encryption")
}

// ---- XML ----

type flag struct {
	Enabled string `xml:"enabled,attr"`
}

func (f *flag) on(def bool) bool {
	if f == nil || f.Enabled == "" {
		return def
	}
	return strings.EqualFold(f.Enabled, "true")
}

func mk(b bool) *flag { return &flag{strconv.FormatBool(b)} }

type xResolve struct {
	Auto *flag `xml:"AutoModeDetection"`
	Via  *struct {
		Enabled  string `xml:"enabled,attr"`
		TryLocal *flag  `xml:"TryLocalDnsFirst"`
	} `xml:"ViaProxy"`
	Exclusions *string `xml:"ExclusionList"`
}

type xMode struct {
	Mode string `xml:"mode,attr"`
}

type xOptions struct {
	Resolve    xResolve `xml:"Resolve"`
	Encryption *xMode   `xml:"Encryption"`
	HTTP       *flag    `xml:"HttpProxiesSupport"`
	Direct     *flag    `xml:"HandleDirectConnections"`
	Loop       *flag    `xml:"ConnectionLoopDetection"`
	Udp        *xMode   `xml:"Udp"`
	Leak       *flag    `xml:"LeakPreventionMode"`
	WebRTC     *flag    `xml:"WebRTCLeakProtection"`
	Services   *flag    `xml:"ProcessServices"`
	Others     *flag    `xml:"ProcessOtherUsers"`
	NonA       *flag    `xml:"BlockNonATypes"`
	NameLoop   *flag    `xml:"NameResolutionLoopDetection"`
	Update     *struct {
		URL   string `xml:"url,attr"`
		Hours int    `xml:"hours,attr"`
	} `xml:"AutoUpdate"`
}

type xAuth struct {
	Enabled  string `xml:"enabled,attr"`
	Username string `xml:"Username,omitempty"`
	Password string `xml:"Password,omitempty"`
}

type xProxy struct {
	ID      int    `xml:"id,attr"`
	Type    string `xml:"type,attr"`
	Address string `xml:"Address"`
	Port    int    `xml:"Port"`
	Flags   string `xml:"Options,omitempty"`
	Auth    *xAuth `xml:"Authentication"`
	Label   string `xml:"Label,omitempty"`
}

type xChain struct {
	ID    int    `xml:"id,attr"`
	Type  string `xml:"type,attr"`
	Name  string `xml:"Name"`
	Items []struct {
		Enabled string `xml:"enabled,attr"`
		ID      int    `xml:",chardata"`
	} `xml:"Proxy"`
}

type xRule struct {
	Enabled string `xml:"enabled,attr"`
	Name    string `xml:"Name"`
	Apps    string `xml:"Applications,omitempty"`
	Targets string `xml:"Targets,omitempty"`
	Ports   string `xml:"Ports,omitempty"`
	Action  struct {
		Type string `xml:"type,attr"`
		Ref  string `xml:",chardata"`
	} `xml:"Action"`
}

type xProfile struct {
	XMLName  xml.Name `xml:"ProxifierProfile"`
	Version  string   `xml:"version,attr"`
	Platform string   `xml:"platform,attr"`
	Product  string   `xml:"product_id,attr"`
	MinVer   string   `xml:"product_minver,attr"`
	Options  xOptions `xml:"Options"`
	Proxies  []xProxy `xml:"ProxyList>Proxy"`
	Chains   []xChain `xml:"ChainList>Chain"`
	Rules    []xRule  `xml:"RuleList>Rule"`
}

// decodeText converts UTF-16 (with BOM) input to UTF-8.
func decodeText(b []byte) []byte {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		le := b[0] == 0xFF
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if le {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i+1])|uint16(b[i])<<8)
			}
		}
		return []byte(string(utf16.Decode(u)))
	}
	return bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
}

func clean(s string) string { return strings.TrimSpace(s) }

// Parse loads a .ppx document. Warnings describe anything that could not be
// carried over exactly.
func Parse(data []byte, k Keys) (*Profile, []string, error) {
	var x xProfile
	d := xml.NewDecoder(bytes.NewReader(decodeText(data)))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := d.Decode(&x); err != nil {
		return nil, nil, fmt.Errorf("not a Proxifier profile: %w", err)
	}
	var warn []string
	p := New()
	o, xo := &p.Options, x.Options
	o.AutoDNS = xo.Resolve.Auto.on(true)
	if v := xo.Resolve.Via; v != nil {
		o.DNSViaProxy = strings.EqualFold(v.Enabled, "true")
		o.TryLocalFirst = v.TryLocal.on(false)
	}
	if xo.Resolve.Exclusions != nil {
		o.Exclusions = clean(*xo.Resolve.Exclusions)
	}
	o.HTTPProxies = xo.HTTP.on(false)
	o.HandleDirect = xo.Direct.on(false)
	o.ConnLoopDetect = xo.Loop.on(true)
	o.NameLoopDetect = xo.NameLoop.on(true)
	o.LeakPrevention = xo.Leak.on(false)
	o.AntiWebRTC = xo.WebRTC.on(true)
	o.ProcessServices = xo.Services.on(false)
	o.ProcessOtherUser = xo.Others.on(false)
	o.BlockNonA = xo.NonA.on(false)
	if xo.Udp != nil {
		m := strings.ToLower(xo.Udp.Mode)
		switch {
		case strings.Contains(m, "quic") || strings.Contains(m, "443"):
			o.UDPMode = UDPBlockQUIC
		case strings.Contains(m, "all"):
			o.UDPMode = UDPBlockAll
		}
	}
	if xo.Update != nil {
		o.UpdateURL, o.UpdateHours = xo.Update.URL, xo.Update.Hours
	}

	mode := EncNone
	if xo.Encryption != nil && xo.Encryption.Mode != "" {
		mode = xo.Encryption.Mode
	}
	ours := mode == EncNone || mode == EncUser || mode == EncMaster
	if ours {
		o.Encryption = mode
	}

	for _, q := range x.Proxies {
		px := &Proxy{ID: q.ID, Type: strings.ToUpper(q.Type), Address: clean(q.Address), Port: q.Port, Label: clean(q.Label), Flags: clean(q.Flags)}
		if a := q.Auth; a != nil {
			px.Auth = strings.EqualFold(a.Enabled, "true")
			px.Username = a.Username
			switch {
			case ours:
				pw, err := open(mode, a.Password, k)
				if errors.Is(err, ErrMaster) {
					return nil, nil, ErrMaster
				}
				if err != nil {
					warn = append(warn, fmt.Sprintf("Password of proxy %s could not be decrypted: %v", px.Name(), err))
				}
				px.Password = pw
			case a.Password != "":
				warn = append(warn, fmt.Sprintf("Proxy %s: the password is encrypted by Proxifier (%s mode) and cannot be read. Type it again in Profile → Proxy Servers, or export from Proxifier with password encryption disabled.", px.Name(), mode))
			}
		}
		p.Proxies = append(p.Proxies, px)
	}
	for _, c := range x.Chains {
		ch := &Chain{ID: c.ID, Type: c.Type, Name: clean(c.Name), Items: []ChainItem{}}
		for _, it := range c.Items {
			ch.Items = append(ch.Items, ChainItem{ID: it.ID, Enabled: !strings.EqualFold(it.Enabled, "false")})
		}
		p.Chains = append(p.Chains, ch)
	}
	p.Rules = nil
	for _, r := range x.Rules {
		ref, _ := strconv.Atoi(clean(r.Action.Ref))
		p.Rules = append(p.Rules, &Rule{
			Enabled: !strings.EqualFold(r.Enabled, "false"), Name: clean(r.Name), Apps: clean(r.Apps),
			Targets: clean(r.Targets), Ports: clean(r.Ports), Action: r.Action.Type, Ref: ref,
		})
	}
	p.Normalize()
	return p, warn, nil
}

// Marshal writes the profile in .ppx format.
func Marshal(p *Profile, k Keys) ([]byte, error) {
	o := p.Options
	x := xProfile{Version: "101", Platform: "Windows", Product: "0", MinVer: "310"}
	xo := &x.Options
	xo.Resolve.Auto = mk(o.AutoDNS)
	xo.Resolve.Via = &struct {
		Enabled  string `xml:"enabled,attr"`
		TryLocal *flag  `xml:"TryLocalDnsFirst"`
	}{strconv.FormatBool(o.DNSViaProxy), mk(o.TryLocalFirst)}
	xo.Resolve.Exclusions = &o.Exclusions
	xo.Encryption = &xMode{o.Encryption}
	xo.HTTP, xo.Direct, xo.Loop = mk(o.HTTPProxies), mk(o.HandleDirect), mk(o.ConnLoopDetect)
	xo.Udp = &xMode{o.UDPMode}
	xo.Leak, xo.Services, xo.Others = mk(o.LeakPrevention), mk(o.ProcessServices), mk(o.ProcessOtherUser)
	xo.NonA, xo.NameLoop = mk(o.BlockNonA), mk(o.NameLoopDetect)
	xo.WebRTC = mk(o.AntiWebRTC)
	if o.UpdateURL != "" {
		xo.Update = &struct {
			URL   string `xml:"url,attr"`
			Hours int    `xml:"hours,attr"`
		}{o.UpdateURL, o.UpdateHours}
	}
	for _, q := range p.Proxies {
		xp := xProxy{ID: q.ID, Type: q.Type, Address: q.Address, Port: q.Port, Flags: q.Flags, Label: q.Label}
		if q.Auth {
			pw, err := seal(o.Encryption, q.Password, k)
			if err != nil {
				return nil, err
			}
			xp.Auth = &xAuth{Enabled: "true", Username: q.Username, Password: pw}
		}
		x.Proxies = append(x.Proxies, xp)
	}
	for _, c := range p.Chains {
		xc := xChain{ID: c.ID, Type: c.Type, Name: c.Name}
		for _, it := range c.Items {
			xc.Items = append(xc.Items, struct {
				Enabled string `xml:"enabled,attr"`
				ID      int    `xml:",chardata"`
			}{strconv.FormatBool(it.Enabled), it.ID})
		}
		x.Chains = append(x.Chains, xc)
	}
	for _, r := range p.Rules {
		xr := xRule{Enabled: strconv.FormatBool(r.Enabled), Name: r.Name, Apps: r.Apps, Targets: r.Targets, Ports: r.Ports}
		xr.Action.Type = r.Action
		if r.Action == "Proxy" || r.Action == "Chain" {
			xr.Action.Ref = strconv.Itoa(r.Ref)
		}
		x.Rules = append(x.Rules, xr)
	}
	b, err := xml.MarshalIndent(x, "", "\t")
	if err != nil {
		return nil, err
	}
	return append([]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\n"), append(b, '\n')...), nil
}
