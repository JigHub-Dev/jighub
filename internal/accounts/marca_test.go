package accounts

import "testing"

func TestPlatformImitation(t *testing.T) {
	for _, name := range []string{"jighub", "JigHub Deploy", "jig CLI", "Jig Hub", "j.i.g.h.u.b", "MiJighub", "j1ghub", "Revisor\u202eod", "jig\u200bhub"} {
		if PlatformImitation(name) == "" {
			t.Errorf("%q debería rechazarse", name)
		}
	}
	for _, name := range []string{"Revisor de código", "Jigsaw", "Cliente MCP", "Panel de Ana"} {
		if why := PlatformImitation(name); why != "" {
			t.Errorf("%q no debería rechazarse: %s", name, why)
		}
	}
}
