package web

import (
	"testing"

	"github.com/google/uuid"
)

func TestDosSubidasDeAdjuntosPorCuenta(t *testing.T) {
	var s attachSlots
	ana, otra := uuid.New(), uuid.New()
	take := func(who uuid.UUID, ip string) (func(), bool) { return s.take(who, uuid.New(), ip) }
	free, ok := take(ana, "203.0.113.1")
	_, two := take(ana, "203.0.113.2")
	if _, three := take(ana, "203.0.113.3"); !ok || !two || three {
		t.Fatal("una cuenta sube dos a la vez, no tres")
	}
	if _, ok := take(otra, "203.0.113.4"); !ok {
		t.Fatal("el tope es por cuenta")
	}
	free()
	free() // devolver dos veces no abre un sitio de más
	if _, ok := take(ana, "203.0.113.5"); !ok {
		t.Fatal("al terminar una queda sitio")
	}
	if s.All != 3 {
		t.Fatalf("en marcha: %d", s.All)
	}
}

// Muchas cuentas desde una red (IPv6: el mismo /64) o en una organización no pasan de su parte.
func TestAttachSlotsPerAddressAndOrg(t *testing.T) {
	var s attachSlots
	org := uuid.New()
	for i := range maxAttachShared {
		if _, ok := s.take(uuid.New(), uuid.New(), "2001:db8:1:1::"+string(rune('1'+i))); !ok {
			t.Fatal("caben")
		}
		if _, ok := s.take(uuid.New(), org, "198.51.100."+string(rune('1'+i))); !ok {
			t.Fatal("caben")
		}
	}
	s.All = 0 // que no sea el total lo que niegue
	if _, ok := s.take(uuid.New(), uuid.New(), "2001:db8:1:1:ffff::9"); ok {
		t.Fatal("la misma red no pasa de su parte")
	}
	if _, ok := s.take(uuid.New(), org, "198.51.100.200"); ok {
		t.Fatal("una organización no pasa de su parte")
	}
	if _, ok := s.take(uuid.New(), uuid.New(), "2001:db8:1:2::1"); !ok {
		t.Fatal("otra red entra")
	}
}

// Varias cuentas no llenan todos los sitios con lo suyo: la que llega sin ninguno todavía entra.
func TestAttachSlotsKeepRoomForNewcomers(t *testing.T) {
	var s attachSlots
	take := func(who uuid.UUID) bool {
		_, ok := s.take(who, uuid.New(), uuid.NewString())
		return ok
	}
	for range maxAttachAll {
		who := uuid.New()
		take(who)
		take(who)
		if s.All >= maxAttachAll*3/4 {
			break
		}
	}
	if !take(uuid.New()) {
		t.Fatal("quien no tiene ninguna entra")
	}
}
