package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Deshacer la conversión desde la web y volver a convertir: solo quien mantiene; la discusión es la misma.
func TestDeshacerConversionDeIssue(t *testing.T) {
	m := newModEnv(t)
	e, beto := m.owner, m.other
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"¿Cómo se instala?"}, "body": {"texto"}}), 303)
	const issue = "/equipo/jig/issues/1"
	ok := url.Values{"categoria": {"preguntas"}, "confirmar": {"si"}}
	expect(t, e.cpost(t, issue+"/convertir", ok), 303)

	if b := body(beto.get(t, issue)); strings.Contains(b, "Deshacer la conversión") {
		t.Error("deshacer es de quien mantiene el proyecto")
	}
	beto.cpost(t, issue+"/deshacer-conversion", url.Values{"confirmar": {"si"}})
	if b := body(e.get(t, issue)); !strings.Contains(b, "Deshacer la conversión") {
		t.Fatal("quien no mantiene no deshace, y quien mantiene ve el botón")
	}
	expect(t, e.cpost(t, issue+"/deshacer-conversion", url.Values{"confirmar": {"si"}}), 303)
	if b := body(e.get(t, issue)); !strings.Contains(b, "Convertir en discusión") || strings.Contains(b, "Deshacer la conversión") {
		t.Fatal("deshecha, se puede convertir otra vez")
	}
	expect(t, e.cpost(t, issue+"/convertir", ok), 303)
	if b := body(e.get(t, issue)); !strings.Contains(b, "discusión #1") || !strings.Contains(b, "Deshacer la conversión") {
		t.Fatal("vuelve a la misma discusión")
	}
}
