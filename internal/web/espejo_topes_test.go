package web

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/onboarding"
)

func TestHookShaped(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	for _, c := range []struct {
		name string
		d    onboarding.HookDelivery
		want bool
	}{
		{"nada", onboarding.HookDelivery{}, false},
		{"firma inventada", onboarding.HookDelivery{Signature: "x"}, false},
		{"sin prefijo", onboarding.HookDelivery{Signature: sum}, false},
		{"corta", onboarding.HookDelivery{Signature: "sha256=abcd"}, false},
		{"github", onboarding.HookDelivery{Signature: "sha256=" + sum}, true},
		{"gitlab", onboarding.HookDelivery{GitLabToken: "s"}, true},
	} {
		if got := hookShaped(c.d); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// Los turnos se cuentan por dirección: lo que gasta una no se lo quita a otra, y lo autenticado cuenta aparte.
func TestHookShares(t *testing.T) {
	h := hookShares{n: map[hookKey]int{}}
	org, otra, m1, m2, m3 := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	take := func(mirror, org uuid.UUID, source string, want bool) func() {
		t.Helper()
		release, ok := h.take(mirror, org, source)
		if ok != want {
			t.Fatalf("%q: %v, quiero %v", source, ok, want)
		}
		return release
	}
	release := take(m1, org, "ip:a", true)
	take(m1, org, "ip:a", false) // uno por espejo y dirección
	take(m1, org, "ip:b", true)  // otra dirección no carga con lo gastado
	take(m2, org, "ip:a", true)
	take(m3, org, "ip:a", false)  // dos por organización y dirección
	take(m3, otra, "ip:a", false) // dos por dirección, sea cual sea la organización
	take(m1, org, "", true)
	take(m1, org, "", false)
	release()
	take(m3, otra, "ip:a", true)
}
