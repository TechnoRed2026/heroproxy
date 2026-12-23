package app

import (
	"path/filepath"
	"strings"
	"time"

	"heroproxy/internal/discover"
	"heroproxy/internal/usage"
)

func (a *App) openUsage() {
	s, err := usage.Open(filepath.Join(a.dir, "usage.json"))
	if err != nil {
		a.Eng.Logf("warn", "The usage history was damaged and has been started again: %v", err)
	}
	a.history = s
	go a.keepUsage()
}

func (a *App) keepUsage() {
	for i := 1; ; i++ {
		time.Sleep(10 * time.Second)
		a.history.Add(a.Eng.DrainUsage(), time.Now())
		if i%6 == 0 {
			a.saveUsage()
		}
	}
}

func (a *App) saveUsage() {
	if err := a.history.Save(); err != nil {
		a.Eng.Logf("warn", "Cannot save the usage history: %v", err)
	}
}

// Close keeps what would otherwise be lost when the program ends.
func (a *App) Close() {
	a.history.Add(a.Eng.DrainUsage(), time.Now())
	a.saveUsage()
}

func (a *App) usageReport(span string) usage.Report {
	a.history.Add(a.Eng.DrainUsage(), time.Now())
	return a.history.Report(span, time.Now())
}

// foundProxy is a local proxy, marked when the profile already has it.
type foundProxy struct {
	discover.Found
	Added bool `json:"added"`
}

func (a *App) findProxies() []foundProxy {
	out := []foundProxy{}
	p := a.Eng.Profile()
	for _, f := range discover.Scan(a.Plat.Listeners()) {
		added := false
		for _, px := range p.Proxies {
			local := px.Address == f.Address || strings.EqualFold(px.Address, "localhost") || strings.HasPrefix(px.Address, "127.")
			if px.Port == f.Port && local {
				added = true
			}
		}
		out = append(out, foundProxy{f, added})
	}
	return out
}
