package web

import "testing"

// La versión que se marca sin leer es la primera de la página: quien añade una versión cambia newsTitle y newsSince.
func TestNovedadesVersionAlDia(t *testing.T) {
	p, ok := helpDocs().Page(newsSlug)
	if !ok || len(p.Headings) == 0 || p.Headings[0].Text != newsTitle {
		t.Fatalf("la primera versión de ayuda/novedades.md debe ser %q", newsTitle)
	}
}
