package web_test

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Recorrido de sub-issues y dependencias por la web: añadir y crear hijos, progreso en la lista, bloqueo y avisos al cerrar.
func TestIssuesRelationsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	for _, title := range []string{"Epica", "Pieza uno", "Previo"} {
		if w := e.post(t, base, url.Values{"titulo": {title}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}
	// #2 como hijo existente del #1 y un hijo nuevo (#4) abierto desde la ficha del padre.
	if w := e.post(t, base+"/1/hijos", url.Values{"agregar": {"#2"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("añadir hijo: %d", w.Code)
	}
	if w := e.post(t, base+"/1/hijos", url.Values{"titulo": {"Pieza dos"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear hijo: %d", w.Code)
	}
	// Un ciclo se rechaza con aviso, sin romper la página.
	if w := e.post(t, base+"/2/hijos", url.Values{"agregar": {"1"}}, nil); !strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), ";"), "rel-ciclo-padre") {
		t.Fatal("el ciclo se rechaza")
	}
	if !strings.Contains(body(e.get(t, base+"/2")), "sub-issue de") {
		t.Fatal("el hijo muestra su padre")
	}
	b := body(e.get(t, base+"/1"))
	for _, want := range []string{"id=\"sub-issues\"", "Pieza uno", "Pieza dos", "0/2", "role=\"progressbar\"", "Abrir sub-issue", "id=\"plan-avance\"", "2 sin empezar"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la ficha del padre no tiene %q", want)
		}
	}
	if !strings.Contains(body(e.get(t, base+"?q=is:open")), "0/2") {
		t.Fatal("la lista muestra 0/2 junto al título del padre")
	}
	if b := body(e.get(t, base+"?q="+url.QueryEscape("padre:#1"))); !strings.Contains(b, "Pieza uno") || strings.Contains(b, "Previo") {
		t.Fatal("padre:#1 lista solo los hijos")
	}

	// Dependencia: #3 bloquea a #2. La ficha del #2 y la lista lo marcan; el tablero lo lleva en la tarjeta.
	if w := e.post(t, base+"/2/dependencias", url.Values{"rel": {"bloqueado-por"}, "destino": {"#3"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("dependencia: %d", w.Code)
	}
	if b := body(e.get(t, base+"/2")); !strings.Contains(b, "Bloqueado por") || !strings.Contains(b, ": 1 abierto") {
		t.Fatal("la ficha avisa del bloqueo")
	}
	if b := body(e.get(t, base+"?q=bloqueado:si")); !strings.Contains(b, "Pieza uno") || strings.Contains(b, "Epica") {
		t.Fatal("bloqueado:si lista solo el bloqueado")
	}
	if b := html.UnescapeString(body(e.get(t, base+"/tablero"))); !strings.Contains(b, `"bloqueadores":1`) {
		t.Fatal("la tarjeta del tablero lleva los bloqueadores")
	}
	// Cerrar el padre con hijos abiertos avisa y cierra igual.
	w := e.post(t, base+"/1/estado", url.Values{"motivo": {"resuelto"}}, nil)
	if !strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), ";"), "issue-cerrado-con-hijos") || !strings.Contains(body(e.get(t, base+"/1")), "Cerrado · resuelto") {
		t.Fatal("cerrar con hijos abiertos avisa y cierra")
	}
	// Cerrar al bloqueador libera al #2 y deja el evento.
	e.post(t, base+"/3/estado", url.Values{"motivo": {"resuelto"}}, nil)
	if b := body(e.get(t, base+"/2")); strings.Contains(b, "iss-aviso-bloq") || !strings.Contains(b, "lo desbloqueó") {
		t.Fatal("al cerrar el último bloqueador el issue queda libre y lo dice la línea de tiempo")
	}
	// Quitar el padre.
	e.post(t, base+"/2/padre", url.Values{"quitar": {"1"}}, nil)
	if b := body(e.get(t, base+"/2")); strings.Contains(b, "sub-issue de") {
		t.Fatal("sin padre ya no lo dice")
	}
}
