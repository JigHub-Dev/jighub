package community

import (
	"strings"
	"testing"
)

func TestPresentacionDeProyecto(t *testing.T) {
	for _, c := range []struct {
		desc, web string
		ok        bool
	}{
		{"", "", true},
		{strings.Repeat("ñ", 300), "https://ejemplo.test/x", true},
		{strings.Repeat("ñ", 301), "", false},
		{"", "javascript:alert(1)", false},
		{"", "https://", false},
		{"", "ejemplo.test", false},
		{"", "https://ejemplo.test/a b", false},
	} {
		if got := PresentationFault(c.desc, c.web); (got == "") != c.ok {
			t.Errorf("%q %q: %q", c.desc, c.web, got)
		}
	}
}
