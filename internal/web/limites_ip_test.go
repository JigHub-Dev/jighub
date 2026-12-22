package web

import (
	"testing"
	"time"
)

func TestLosFrenosPorIPCuentanElMismoSlash64(t *testing.T) {
	l := newLimiter(1, time.Minute)
	if !l.allow("2001:db8:1:2::1") || l.allow("2001:db8:1:2:ffff::9") {
		t.Fatal("dos direcciones del mismo /64 gastan el mismo cupo")
	}
	if !l.allow("2001:db8:1:3::1") || !l.allow("203.0.113.9") || !l.allow("203.0.113.10") {
		t.Fatal("otro /64 va aparte y cada IPv4 cuenta sola")
	}
	w := newWindowLimiter(1, time.Minute)
	first, _ := w.allow("2001:db8:1:2::1")
	second, _ := w.allow("2001:db8:1:2::2")
	if !first || second {
		t.Fatal("el freno general también")
	}
}
