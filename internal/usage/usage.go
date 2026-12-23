// Package usage keeps how much data each application moved on each day.
package usage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sort"
	"sync"
	"time"
)

const (
	day  = "2006-01-02"
	keep = 400 // days
)

// Store is the history, saved as one JSON file.
type Store struct {
	mu    sync.Mutex
	path  string
	days  map[string]map[string][2]int64 // date -> application -> sent, received
	dirty bool
}

// Open reads the history. A missing file is an empty history; a damaged one is
// set aside rather than overwritten.
func Open(path string) (*Store, error) {
	s := &Store{path: path, days: map[string]map[string][2]int64{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s.days)
	}
	if err != nil || s.days == nil {
		os.Rename(path, path+".bad")
		s.days = map[string]map[string][2]int64{}
	}
	return s, err
}

// Add books data on the day of now.
func (s *Store) Add(apps map[string][2]int64, now time.Time) {
	if len(apps) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := now.Format(day)
	m := s.days[d]
	if m == nil {
		m = map[string][2]int64{}
		s.days[d] = m
		oldest := now.AddDate(0, 0, -keep).Format(day)
		for k := range s.days {
			if k < oldest {
				delete(s.days, k)
			}
		}
	}
	for app, v := range apps {
		m[app] = [2]int64{m[app][0] + v[0], m[app][1] + v[1]}
	}
	s.dirty = true
}

// Save writes the history if it changed.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	b, err := json.Marshal(s.days)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.path+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(s.path+".tmp", s.path); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

// Clear forgets everything.
func (s *Store) Clear() error {
	s.mu.Lock()
	s.days, s.dirty = map[string]map[string][2]int64{}, true
	s.mu.Unlock()
	return s.Save()
}

// Bucket is one day or one month.
type Bucket struct {
	Key  string `json:"key"` // 2006-01-02 or 2006-01
	Sent int64  `json:"sent"`
	Recv int64  `json:"recv"`
}

// App is one application's share of a report.
type App struct {
	Name string `json:"name"`
	Sent int64  `json:"sent"`
	Recv int64  `json:"recv"`
}

// Report covers one of the ranges "7d", "30d" and "12m".
type Report struct {
	Buckets []Bucket `json:"buckets"` // oldest first, including empty ones
	Apps    []App    `json:"apps"`    // biggest first
}

func (s *Store) Report(span string, now time.Time) Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r Report
	width := len(day)
	// Counting from noon keeps a change of clocks from skipping a date.
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	switch span {
	case "12m":
		width = len("2006-01")
		first := noon.AddDate(0, 0, 1-noon.Day())
		for i := 11; i >= 0; i-- {
			r.Buckets = append(r.Buckets, Bucket{Key: first.AddDate(0, -i, 0).Format("2006-01")})
		}
	default:
		n := 7
		if span == "30d" {
			n = 30
		}
		for i := n - 1; i >= 0; i-- {
			r.Buckets = append(r.Buckets, Bucket{Key: noon.AddDate(0, 0, -i).Format(day)})
		}
	}
	at := map[string]int{}
	for i, b := range r.Buckets {
		at[b.Key] = i
	}
	apps := map[string]*App{}
	for d, m := range s.days {
		if len(d) < width {
			continue
		}
		i, ok := at[d[:width]]
		if !ok {
			continue
		}
		for name, v := range m {
			r.Buckets[i].Sent += v[0]
			r.Buckets[i].Recv += v[1]
			a := apps[name]
			if a == nil {
				a = &App{Name: name}
				apps[name] = a
			}
			a.Sent += v[0]
			a.Recv += v[1]
		}
	}
	r.Apps = []App{}
	for _, a := range apps {
		r.Apps = append(r.Apps, *a)
	}
	sort.Slice(r.Apps, func(i, j int) bool {
		a, b := r.Apps[i], r.Apps[j]
		if a.Sent+a.Recv != b.Sent+b.Recv {
			return a.Sent+a.Recv > b.Sent+b.Recv
		}
		return a.Name < b.Name
	})
	return r
}
