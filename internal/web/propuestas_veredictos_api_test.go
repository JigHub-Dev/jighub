package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// «Antes de unir» guarda las casillas de revisión junto a la otra, y lo guardado se ve al volver.

func TestRevisarAjustesPorLaWeb(t *testing.T) {
	a := newAutoWeb(t)
	a.as("diego")
	a.postForm(t, autoWebBase+"/ajustes", url.Values{"seccion": {"unir"}, "exigir": {"si"}, "caducar": {"si"}})
	b := a.get(t, autoWebBase).Body.String()
	for _, name := range []string{`name="exigir" value="si" checked`, `name="caducar" value="si" checked`} {
		if !strings.Contains(b, name) {
			t.Fatalf("falta %q", name)
		}
	}
}
