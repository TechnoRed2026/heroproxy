package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 31, 0, 30, 0, 0, time.Local)
	s.Add(map[string][2]int64{"old.exe": {1, 1}}, now.AddDate(0, 0, -500))
	s.Add(map[string][2]int64{"a.exe": {1, 2}}, now.AddDate(0, -2, 0))
	s.Add(map[string][2]int64{"a.exe": {10, 20}, "b.exe": {5, 500}}, now)
	s.Add(map[string][2]int64{"a.exe": {10, 20}}, now)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	week := s.Report("7d", now)
	if len(week.Buckets) != 7 || week.Buckets[6] != (Bucket{"2026-03-31", 25, 540}) || week.Apps[0].Name != "b.exe" || week.Apps[1].Recv != 40 {
		t.Fatalf("week %+v", week)
	}
	year := s.Report("12m", now)
	if len(year.Buckets) != 12 || year.Buckets[11].Key != "2026-03" || year.Buckets[10].Key != "2026-02" || year.Buckets[9].Sent != 1 || len(year.Apps) != 2 {
		t.Fatalf("year %+v", year)
	}
	if err := s.Clear(); err != nil || len(s.Report("12m", now).Apps) != 0 {
		t.Fatal("not cleared", err)
	}
}

func TestDamagedFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	os.WriteFile(path, []byte("{oops"), 0o600)
	s, err := Open(path)
	if err == nil || s == nil {
		t.Fatal("expected a warning and an empty history")
	}
	if _, err := os.Stat(path + ".bad"); err != nil {
		t.Fatal(err)
	}
}
