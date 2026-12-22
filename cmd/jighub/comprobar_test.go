package main

import (
	"strings"
	"testing"
)

func TestComprobarCuentaUnAjusteRotoEnVezDeParar(t *testing.T) {
	t.Setenv("JIGHUB_MODE", "ninguno")
	var b strings.Builder
	err := adminComprobar(nil, &b)
	if err == nil || !strings.Contains(b.String(), "MAL    Ajustes: JIGHUB_MODE") || !strings.Contains(b.String(), "0 bien, 0 avisos, 1 mal") {
		t.Fatalf("%v\n%s", err, b.String())
	}
}

func TestComprobarRechazaLoQueNoConoce(t *testing.T) {
	for _, args := range [][]string{{"sobra"}, {"--otra"}, {"--correo"}} {
		var b strings.Builder
		if err := adminComprobar(args, &b); err == nil || err.Error() != usoComprobar || b.Len() != 0 {
			t.Errorf("%v: %v %q", args, err, b.String())
		}
	}
}
