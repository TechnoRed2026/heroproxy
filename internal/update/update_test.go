package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecondRoute(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }))
	defer s.Close()
	old := Routes
	defer func() { Routes = old }()
	broken := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("blocked") }
	Routes = func() []Dialer { return []Dialer{broken, (&net.Dialer{}).DialContext} }
	if b, err := get(s.URL, 10, time.Second); err != nil || string(b) != "ok" {
		t.Fatal(string(b), err)
	}
	Routes = func() []Dialer { return []Dialer{broken} }
	if _, err := get(s.URL, 10, time.Second); err == nil {
		t.Fatal("expected an error")
	}
}

func TestReleaseIsChecked(t *testing.T) {
	old := download
	t.Cleanup(func() { download = old })
	body, sums := []byte("program"), ""
	download = func(url string) ([]byte, error) {
		if strings.HasSuffix(url, "SHA256SUMS") {
			return []byte(sums), nil
		}
		return body, nil
	}
	sha := strings.Repeat("a", 40)
	sums = fmt.Sprintf("%x  app.zip\n", sha256.Sum256(body))
	if b, err := release(sha, "app.zip"); err != nil || string(b) != "program" {
		t.Fatal(err)
	}
	if _, err := release(sha, "other.zip"); err == nil {
		t.Fatal("a file without a hash was accepted")
	}
	body = []byte("tampered")
	if _, err := release(sha, "app.zip"); err == nil {
		t.Fatal("a wrong file was accepted")
	}
}
