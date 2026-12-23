package engine

import (
	"net/netip"
	"testing"

	"heroproxy/internal/profile"
)

func TestOwnConnections(t *testing.T) {
	e := New(profile.New())
	self := Process{PID: 1, Path: "/x/heroproxy", Self: true}
	if v, _ := e.Decide(self, netip.MustParseAddr("140.82.112.5"), 443); v != Pass {
		t.Errorf("real address: %v", v)
	}
	v, c := e.Decide(self, e.FakeIP("api.github.com"), 443)
	if v != Relay || c == nil || c.Rule.Action != "Direct" || c.Host != "api.github.com" {
		t.Errorf("placeholder address: %v %+v", v, c)
	}
}
