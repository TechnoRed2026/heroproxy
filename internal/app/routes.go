package app

import (
	"context"
	"net"
	"os"
	"strconv"
	"time"

	"heroproxy/internal/profile"
	"heroproxy/internal/proxy"
	"heroproxy/internal/rules"
	"heroproxy/internal/update"
)

// routes gives the updater both a proxied and a direct way out. The rule that
// applies to HeroProxy decides which is tried first. A proxy receives the host
// name itself, so no local lookup is involved.
func (a *App) routes() []update.Dialer {
	p := a.Eng.Profile()
	exe, _ := os.Executable()
	match := rules.Match(p, rules.Target{AppPath: exe, Host: "api.github.com", Port: 443})
	proxied := func(r *profile.Rule) bool { return r.Action == "Proxy" || r.Action == "Chain" }
	var rule *profile.Rule
	if proxied(match) {
		rule = match
	} else {
		for i := range p.Rules {
			if p.Rules[i].Enabled && proxied(p.Rules[i]) {
				rule = p.Rules[i]
				break
			}
		}
	}
	direct := update.Dialer((&net.Dialer{Timeout: 8 * time.Second}).DialContext)
	if rule == nil {
		return []update.Dialer{direct}
	}
	r := *rule
	through := update.Dialer(func(ctx context.Context, _, address string) (net.Conn, error) {
		host, ps, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(ps)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		c, _, err := proxy.Via(ctx, proxy.Direct, p, &r, host, port)
		if c != nil {
			c.SetDeadline(time.Time{}) // the handshake deadline must not outlive it
		}
		return c, err
	})
	if proxied(match) {
		return []update.Dialer{through, direct}
	}
	return []update.Dialer{direct, through}
}
