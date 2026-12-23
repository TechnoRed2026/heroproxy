// Package engine decides what happens to each connection, relays it, and keeps
// the connection list, log and traffic statistics.
package engine

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"heroproxy/internal/profile"
	"heroproxy/internal/rules"
)

// Verdict tells the capture layer what to do with a new TCP connection.
type Verdict int

const (
	Pass  Verdict = iota // leave the packets alone
	Relay                // redirect into the local relay
	Block                // refuse
)

// Process identifies the program opening a connection.
type Process struct {
	PID       int
	Path      string
	Self      bool // HeroProxy itself
	Service   bool // runs in session 0
	OtherUser bool
	IsProxy   bool // listens on a local port that the profile uses as a proxy
}

// Conn is one tracked connection.
type Conn struct {
	ID         int64
	PID        int
	App        string
	Path       string
	Host       string
	IP         netip.Addr
	Port       int
	Rule       profile.Rule
	Via        string
	Start      time.Time
	Sent, Recv atomic.Int64
	lastS      int64
	lastR      int64
	sr, rr     int64 // bytes per second
	status     string
	errText    string
	end        time.Time
	counted    bool
	active     time.Time // last time data moved
	cancel     func()
	prof       *profile.Profile
}

// Target is the address shown to the user.
func (c *Conn) Target() string {
	h := c.Host
	if h == "" {
		h = c.IP.String()
	}
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return h + ":" + strconv.Itoa(c.Port)
}

type LogEntry struct {
	Seq   int64  `json:"seq"`
	Time  string `json:"time"`
	Level string `json:"level"` // info, ok, warn, error
	Text  string `json:"text"`
}

type Total struct {
	Name  string `json:"name"`
	Sent  int64  `json:"sent"`
	Recv  int64  `json:"recv"`
	Conns int64  `json:"conns"`
}

type Engine struct {
	mu      sync.Mutex
	prof    *profile.Profile
	conns   map[int64]*Conn
	nextID  int64
	log     []LogEntry
	logSeq  int64
	logFile *os.File
	verbose bool

	history [][2]int64 // sent, received per second
	sent    int64
	recv    int64
	opened  int64
	failed  int64
	blocked int64
	byApp   map[string]*Total
	byRule  map[string]*Total
	byProxy map[string]*Total
	started time.Time
	usage   map[string][2]int64 // sent, received per application since DrainUsage

	fake     map[string]netip.Addr // name -> fake IP
	fakeName map[netip.Addr]string
	nextFake uint32
	names    map[netip.Addr]string // learned from real DNS answers
}

func New(p *profile.Profile) *Engine {
	p.Normalize()
	e := &Engine{
		prof: p, conns: map[int64]*Conn{}, started: time.Now(),
		usage: map[string][2]int64{},
		byApp: map[string]*Total{}, byRule: map[string]*Total{}, byProxy: map[string]*Total{},
		fake: map[string]netip.Addr{}, fakeName: map[netip.Addr]string{}, names: map[netip.Addr]string{},
	}
	go func() {
		for range time.Tick(time.Second) {
			e.tick()
		}
	}()
	return e
}

// Profile returns the active profile. Callers must treat it as read-only.
func (e *Engine) Profile() *profile.Profile {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.prof
}

// SetProfile swaps the active profile; open connections keep the old one.
func (e *Engine) SetProfile(p *profile.Profile) {
	p.Normalize()
	e.mu.Lock()
	e.prof = p
	e.mu.Unlock()
}

func (e *Engine) Logf(level, format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logLocked(level, format, args...)
}

func (e *Engine) logLocked(level, format string, args ...any) {
	e.logSeq++
	l := LogEntry{e.logSeq, time.Now().Format("01.02 15:04:05"), level, fmt.Sprintf(format, args...)}
	e.log = append(e.log, l)
	if len(e.log) > 1000 {
		e.log = append(e.log[:0], e.log[len(e.log)-800:]...)
	}
	if e.logFile != nil {
		fmt.Fprintf(e.logFile, "[%s] %s %s\r\n", l.Time, strings.ToUpper(level), l.Text)
	}
}

// SetLogFile starts (or, with "", stops) writing the log to disk.
func (e *Engine) SetLogFile(path string) error {
	var f *os.File
	if path != "" {
		var err error
		if f, err = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err != nil {
			return err
		}
	}
	e.mu.Lock()
	if e.logFile != nil {
		e.logFile.Close()
	}
	e.logFile = f
	e.mu.Unlock()
	return nil
}

func (e *Engine) SetVerbose(v bool) { e.mu.Lock(); e.verbose = v; e.mu.Unlock() }
func (e *Engine) ClearLog()         { e.mu.Lock(); e.log = nil; e.mu.Unlock() }

// ---- DNS bookkeeping ----

// DNSViaProxy reports whether hostnames are to be resolved by the proxy.
func DNSViaProxy(p *profile.Profile) bool {
	o := p.Options
	proxied := func(r *profile.Rule) bool { return r.Action == "Proxy" || r.Action == "Chain" }
	if o.LeakPrevention {
		return true
	}
	if o.AutoDNS { // automatic: on when everything goes through a proxy by default
		return len(p.Rules) > 0 && proxied(p.Rules[len(p.Rules)-1])
	}
	return o.DNSViaProxy
}

// Excluded reports whether name must be resolved locally.
func Excluded(p *profile.Profile, name string) bool {
	if !strings.Contains(name, ".") || strings.HasSuffix(name, ".in-addr.arpa") || strings.HasSuffix(name, ".ip6.arpa") {
		return true
	}
	if strings.TrimSpace(p.Options.Exclusions) != "" && rules.HostMatch(p.Options.Exclusions, netip.Addr{}, name) {
		return true
	}
	if p.Options.NameLoopDetect {
		for _, px := range p.Proxies {
			if strings.EqualFold(px.Address, name) {
				return true
			}
		}
	}
	return false
}

// FakeIP returns the placeholder address that stands for name.
func (e *Engine) FakeIP(name string) netip.Addr {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ip, ok := e.fake[name]; ok {
		return ip
	}
	e.nextFake = e.nextFake%131000 + 1 // 198.18.0.0/15
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], 0xC6120000+e.nextFake)
	ip := netip.AddrFrom4(b)
	if old, ok := e.fakeName[ip]; ok {
		delete(e.fake, old)
	}
	e.fake[name], e.fakeName[ip] = ip, name
	return ip
}

// Learn records the hostname behind addresses seen in a real DNS answer.
func (e *Engine) Learn(name string, ips []netip.Addr) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.names) > 20000 {
		e.names = map[netip.Addr]string{}
	}
	for _, ip := range ips {
		e.names[ip.Unmap()] = name
	}
}

// ---- connections ----

// Decide applies the rules to a new connection.
func (e *Engine) Decide(pr Process, ip netip.Addr, port int) (Verdict, *Conn) {
	ip = ip.Unmap()
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.prof
	host, faked := e.fakeName[ip]
	if !faked {
		host = e.names[ip]
	}
	// Our own lookups can be answered with a placeholder address too. Such a
	// connection must be relayed, or it goes to an address that does not exist.
	if pr.Self && !faked {
		return Pass, nil
	}
	// Without a known owner the connection could be our own, and relaying it
	// would loop. Leave it alone (refuse it in leak prevention mode).
	if pr.PID == 0 && !faked {
		if p.Options.LeakPrevention {
			return Block, nil
		}
		return Pass, nil
	}
	if !faked && ((pr.Service && !p.Options.ProcessServices) || (pr.OtherUser && !pr.Service && !p.Options.ProcessOtherUser)) {
		return Pass, nil
	}
	r := *rules.Match(p, rules.Target{AppPath: pr.Path, IP: ip, Host: host, Port: port})
	if pr.Self {
		r = profile.Rule{Name: "HeroProxy", Action: "Direct"}
	}
	if p.Options.ConnLoopDetect && (r.Action == "Proxy" || r.Action == "Chain") && (pr.IsProxy || isProxyEndpoint(p, ip, host, port)) {
		r = profile.Rule{Name: r.Name + " (loop avoided)", Action: "Direct"}
	}
	app := pr.Path[strings.LastIndexAny(pr.Path, `\/`)+1:]
	if app == "" {
		app = "pid " + strconv.Itoa(pr.PID)
	}
	e.nextID++
	c := &Conn{ID: e.nextID, PID: pr.PID, App: app, Path: pr.Path, Host: host, IP: ip, Port: port, Rule: r, Start: time.Now(), active: time.Now(), status: "connecting", prof: p}
	e.conns[c.ID] = c
	e.opened++
	switch r.Action {
	case "Block":
		c.Via, c.status, c.end = "Block", "blocked", time.Now()
		e.blocked++
		e.countLocked(c, "Blocked")
		e.logLocked("warn", "%s - %s blocked by rule %s", c.App, c.Target(), r.Name)
		return Block, c
	case "Proxy", "Chain":
		return Relay, c
	}
	c.Via = "Direct"
	if faked || p.Options.HandleDirect {
		return Relay, c
	}
	c.status = "direct"
	e.countLocked(c, "Direct")
	if e.verbose {
		e.logLocked("info", "%s - %s direct (rule %s)", c.App, c.Target(), r.Name)
	}
	return Pass, c
}

func isProxyEndpoint(p *profile.Profile, ip netip.Addr, host string, port int) bool {
	for _, px := range p.Proxies {
		if px.Port == port && (strings.EqualFold(px.Address, host) || px.Address == ip.String()) {
			return true
		}
	}
	return false
}

func total(m map[string]*Total, k string) *Total {
	t := m[k]
	if t == nil {
		t = &Total{Name: k}
		m[k] = t
	}
	return t
}

func (e *Engine) countLocked(c *Conn, via string) {
	if c.counted {
		return
	}
	c.counted = true
	total(e.byApp, c.App).Conns++
	total(e.byRule, c.Rule.Name).Conns++
	total(e.byProxy, via).Conns++
}

func (e *Engine) flushLocked(c *Conn) {
	s, r := c.Sent.Load(), c.Recv.Load()
	ds, dr := s-c.lastS, r-c.lastR
	c.lastS, c.lastR, c.sr, c.rr = s, r, ds, dr
	if ds == 0 && dr == 0 {
		return
	}
	for _, t := range []*Total{total(e.byApp, c.App), total(e.byRule, c.Rule.Name), total(e.byProxy, c.Via)} {
		t.Sent += ds
		t.Recv += dr
	}
	e.sent += ds
	e.recv += dr
	c.active = time.Now()
	u := e.usage[c.App]
	e.usage[c.App] = [2]int64{u[0] + ds, u[1] + dr}
}

// DrainUsage returns the data moved by each application since the last call.
func (e *Engine) DrainUsage() map[string][2]int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	u := e.usage
	e.usage = map[string][2]int64{}
	return u
}

// End records that a connection which is not relayed has closed.
func (e *Engine) End(c *Conn) {
	if c == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.endLocked(c)
}

func (e *Engine) endLocked(c *Conn) {
	if c.status != "direct" || !c.end.IsZero() {
		return
	}
	e.flushLocked(c)
	c.status, c.end = "closed", time.Now()
	c.sr, c.rr = 0, 0
}

// EndDirect ends every connection that is only being watched.
func (e *Engine) EndDirect() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.conns {
		e.endLocked(c)
	}
}

func (e *Engine) tick() {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, r := e.sent, e.recv
	for id, c := range e.conns {
		e.flushLocked(c)
		ttl := 8 * time.Second
		// A watched connection normally ends through End; this catches the rest.
		if c.status == "direct" && time.Since(c.active) > 15*time.Minute {
			delete(e.conns, id)
		} else if !c.end.IsZero() && time.Since(c.end) > ttl {
			delete(e.conns, id)
		}
	}
	e.history = append(e.history, [2]int64{e.sent - s, e.recv - r})
	if len(e.history) > 120 {
		e.history = e.history[1:]
	}
}

// Kill closes one relayed connection.
func (e *Engine) Kill(id int64) {
	e.mu.Lock()
	c := e.conns[id]
	var cancel func()
	if c != nil {
		cancel = c.cancel
	}
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// KillAll closes every relayed connection.
func (e *Engine) KillAll() {
	e.mu.Lock()
	var all []func()
	for _, c := range e.conns {
		if c.cancel != nil && c.end.IsZero() {
			all = append(all, c.cancel)
		}
	}
	e.mu.Unlock()
	for _, f := range all {
		f()
	}
}
