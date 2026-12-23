package config

import "testing"

func TestInterruptor(t *testing.T) {
	for _, c := range []struct {
		v                  string
		cloud, want, fails bool
	}{
		{"", true, false, false}, {"", false, true, false},
		{"on", true, true, false}, {"off", false, false, false},
		{" ON ", true, true, false}, {`"on"`, true, true, false},
		{"off # apaga", true, false, false}, {"on  # enciende", true, true, false}, {"off # apaga", false, false, false},
		{"of", true, false, false}, {"true", true, false, false}, {"si", true, false, false},
		{"of", false, false, true}, {"false", false, false, true},
	} {
		got, err := toggle("JIGHUB_GIT_PUSH_MIRROR", c.v, c.cloud, !c.cloud)
		if got != c.want || (err != nil) != c.fails {
			t.Errorf("%q (nube %v): %v, %v", c.v, c.cloud, got, err)
		}
	}
}

// JIGHUB_MIGRATE nace encendido también en la nube: solo `off` (o algo que no se entiende) lo cierra.
func TestInterruptorEncendidoPorOmision(t *testing.T) {
	for v, want := range map[string]bool{"": true, "on": true, "off": false, "of": false} {
		if got, err := toggle("JIGHUB_MIGRATE", v, true, true); err != nil || got != want {
			t.Errorf("%q en la nube: %v, %v", v, got, err)
		}
	}
}
