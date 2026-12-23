package codesearch

import (
	"strings"
	"testing"
)

func TestPistaDeFiltrosQueNoHay(t *testing.T) {
	got := ForeignFilterHint(HintCode, `repo:acme/web -user:ana "a b" Parse`)
	for _, want := range []string{"repo:", "user:", "proyecto:organización/nombre"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
	for _, q := range []string{"std::vector", "ruta:internal Parse", "fix: el login", "proyecto:acme/web x"} {
		if got := ForeignFilterHint(HintCode, q); got != "" {
			t.Errorf("%q no lleva filtros ajenos: %q", q, got)
		}
	}
	if got := ForeignFilterHint(HintTickets, "author:ana label:x is:open"); got != "" {
		t.Errorf("los que valen en issues: %q", got)
	}
}
