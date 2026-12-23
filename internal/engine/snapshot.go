package engine

import (
	"sort"
	"time"
)

type ConnView struct {
	ID     int64  `json:"id"`
	PID    int    `json:"pid"`
	App    string `json:"app"`
	Path   string `json:"path"`
	Target string `json:"target"`
	IP     string `json:"ip"`
	Rule   string `json:"rule"`
	Via    string `json:"via"`
	Status string `json:"status"`
	Error  string `json:"error"`
	Secs   int    `json:"secs"`
	Sent   int64  `json:"sent"`
	Recv   int64  `json:"recv"`
	SRate  int64  `json:"srate"`
	RRate  int64  `json:"rrate"`
}

type Snapshot struct {
	Conns   []ConnView `json:"conns"`
	Log     []LogEntry `json:"log"`
	History [][2]int64 `json:"history"`
	Sent    int64      `json:"sent"`
	Recv    int64      `json:"recv"`
	Opened  int64      `json:"opened"`
	Failed  int64      `json:"failed"`
	Blocked int64      `json:"blocked"`
	Active  int        `json:"active"`
	Uptime  int        `json:"uptime"`
	ByApp   []Total    `json:"byApp"`
	ByRule  []Total    `json:"byRule"`
	ByProxy []Total    `json:"byProxy"`
}

func totals(m map[string]*Total) []Total {
	out := make([]Total, 0, len(m))
	for _, t := range m {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Sent+out[i].Recv, out[j].Sent+out[j].Recv
		if a != b {
			return a > b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Snapshot returns current state, with log entries newer than after.
func (e *Engine) Snapshot(after int64) Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := Snapshot{
		Conns: []ConnView{}, Log: []LogEntry{}, History: append([][2]int64{}, e.history...),
		Sent: e.sent, Recv: e.recv, Opened: e.opened, Failed: e.failed, Blocked: e.blocked,
		Uptime: int(time.Since(e.started).Seconds()),
		ByApp:  totals(e.byApp), ByRule: totals(e.byRule), ByProxy: totals(e.byProxy),
	}
	for _, c := range e.conns {
		end := time.Now()
		if !c.end.IsZero() {
			end = c.end
		}
		if c.status == "open" || c.status == "connecting" || c.status == "direct" {
			s.Active++
		}
		s.Conns = append(s.Conns, ConnView{
			ID: c.ID, PID: c.PID, App: c.App, Path: c.Path, Target: c.Target(), IP: c.IP.String(),
			Rule: c.Rule.Name, Via: c.Via, Status: c.status, Error: c.errText,
			Secs: int(end.Sub(c.Start).Seconds()), Sent: c.Sent.Load(), Recv: c.Recv.Load(), SRate: c.sr, RRate: c.rr,
		})
	}
	sort.Slice(s.Conns, func(i, j int) bool { return s.Conns[i].ID < s.Conns[j].ID })
	s.Conns = trim(s.Conns, maxRows)
	for _, l := range e.log {
		if l.Seq > after {
			s.Log = append(s.Log, l)
		}
	}
	return s
}

// maxRows bounds what is sent to the interface every second.
const maxRows = 1500

// trim drops the oldest finished connections first. v is ordered by ID.
func trim(v []ConnView, limit int) []ConnView {
	drop := len(v) - limit
	if drop <= 0 {
		return v
	}
	out := v[:0]
	for _, c := range v {
		if drop > 0 && c.Status != "open" && c.Status != "connecting" && c.Status != "direct" {
			drop--
			continue
		}
		out = append(out, c)
	}
	return out[max(0, len(out)-limit):]
}
