package update

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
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
