package mcpsrv

import "testing"

func TestRefArgAdmiteNumeroYMarcador(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{{nil, ""}, {0, ""}, {float64(35), "35"}, {"@35", "35"}, {" verde ", "verde"}, {"@v1.0", "v1.0"}, {uint64(7), "7"}} {
		if got, err := refArg(c.in); err != nil || got != c.want {
			t.Errorf("%v: %q %v", c.in, got, err)
		}
	}
	for _, bad := range []any{float64(1.5), float64(-1), true} {
		if got, err := refArg(bad); err == nil {
			t.Errorf("%v: pasó como %q", bad, got)
		}
	}
}
