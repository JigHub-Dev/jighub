package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Lote «Padre…» y «Bloqueado por…»: aplica a los marcados con las mismas reglas, dice por issue qué pasó y deja marcados los rechazados.
func TestIssuesBulkRelationsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	for _, title := range []string{"Epica", "Pieza uno", "Pieza dos", "Previo"} {
		if w := e.post(t, base, url.Values{"titulo": {title}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}
	lote := func(v url.Values) (string, string) {
		w := e.post(t, base+"/lote", v, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("lote: %d", w.Code)
		}
		return w.Header().Get("Location"), strings.Join(w.Header().Values("Set-Cookie"), ";")
	}

	// Padre #1 para #2 y #3: se aplica a los dos y el resultado lo dice por issue.
	loc, cookie := lote(url.Values{"n": {"2", "3"}, "accion": {"padre"}, "valor-padre": {"#1"}, "volver": {base + "?q=is%3Aopen"}})
	if !strings.Contains(cookie, "jighub_flash=lote-ok") || !strings.HasPrefix(loc, base+"?") {
		t.Fatalf("aplicado a todos: %s %s", loc, cookie)
	}
	b := body(e.get(t, loc))
	for _, want := range []string{"Padre #1: 2 issues aplicados", "Aplicado", "#2 y #3"} {
		if !strings.Contains(b, want) {
			t.Fatalf("el resultado no dice %q", want)
		}
	}
	if !strings.Contains(body(e.get(t, base+"/2")), "sub-issue de") {
		t.Fatal("#2 cuelga de #1")
	}

	// Repetir no cambia nada: «ya estaban así».
	loc, cookie = lote(url.Values{"n": {"2", "3"}, "accion": {"padre"}, "valor-padre": {"1"}})
	if !strings.Contains(cookie, "lote-rel-igual") || !strings.Contains(body(e.get(t, loc)), "ya estaban así") {
		t.Fatalf("sin cambio: %s", cookie)
	}

	// Un ciclo (#1 colgando de #2) y el propio issue (#2 de #2) se rechazan; #4 sí entra. Los rechazados vuelven marcados.
	loc, cookie = lote(url.Values{"n": {"1", "2", "4"}, "accion": {"padre"}, "valor-padre": {"2"}})
	if !strings.Contains(cookie, "lote-rel-parcial") {
		t.Fatalf("parcial: %s", cookie)
	}
	b = body(e.get(t, loc))
	for _, want := range []string{"Rechazado", "crearía un ciclo", "no puede relacionarse consigo mismo", "Los rechazados siguen marcados"} {
		if !strings.Contains(b, want) {
			t.Fatalf("falta %q en el resultado", want)
		}
	}
	if !strings.Contains(b, `value="1" aria-label="Marcar #1" checked`) || !strings.Contains(b, `value="2" aria-label="Marcar #2" checked`) || strings.Contains(b, `value="4" aria-label="Marcar #4" checked`) {
		t.Fatal("quedan marcados los rechazados (#1 y #2) y no el aplicado (#4)")
	}

	// Bloqueado por: #3 y #4 bloqueados por #2; el ciclo (#2 bloqueado por #3) se rechaza.
	_, cookie = lote(url.Values{"n": {"3", "4"}, "accion": {"bloqueado-por"}, "valor-bloqueador": {"2"}})
	if !strings.Contains(cookie, "lote-ok") {
		t.Fatalf("bloqueado por: %s", cookie)
	}
	loc, cookie = lote(url.Values{"n": {"2"}, "accion": {"bloqueado-por"}, "valor-bloqueador": {"3"}})
	if !strings.Contains(cookie, "lote-rel-nada") || !strings.Contains(body(e.get(t, loc)), "ciclo de dependencias") {
		t.Fatalf("ciclo de dependencias: %s", cookie)
	}

	// Un destino que no existe o no es número no toca nada y deja la selección.
	loc, cookie = lote(url.Values{"n": {"2", "3"}, "accion": {"padre"}, "valor-padre": {"99"}})
	if !strings.Contains(cookie, "lote-rel-nada") || !strings.Contains(body(e.get(t, loc)), "no es un issue de este proyecto") {
		t.Fatalf("destino inexistente: %s", cookie)
	}
	loc, cookie = lote(url.Values{"n": {"2", "3"}, "accion": {"padre"}, "valor-padre": {"abc"}})
	if !strings.Contains(cookie, "rel-numero") || !strings.Contains(loc, "marcados=2%2C3") {
		t.Fatalf("destino sin número: %s %s", loc, cookie)
	}

	// Una dirección inventada no mete texto en la página.
	b = body(e.get(t, base+"?"+url.Values{"lote": {"padre"}, "valor": {"1"}, "no": {"5:<script>alert(1)</script>,6:ciclo-padre"}, "ok": {"<b>"}}.Encode()))
	if strings.Contains(b, "<script>alert") || !strings.Contains(b, "no se pudo aplicar") {
		t.Fatal("los motivos salen de una tabla fija")
	}
}

// Un lote que no entra entero dice cuáles no y por qué, y deja marcados los rechazados con la misma acción elegida.
func TestIssuesBulkSaysWhichAndWhy(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	for _, title := range []string{"Uno", "Dos", "Tres", "Cuatro"} {
		if w := e.post(t, base, url.Values{"titulo": {title}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}
	lote := func(v url.Values, flash string, want ...string) string {
		w := e.post(t, base+"/lote", v, nil)
		loc, cookie := w.Header().Get("Location"), strings.Join(w.Header().Values("Set-Cookie"), ";")
		if w.Code != http.StatusSeeOther || !strings.Contains(cookie, "jighub_flash="+flash) {
			t.Fatalf("lote %v: %d %s", v, w.Code, cookie)
		}
		b := body(e.get(t, loc))
		for _, s := range want {
			if !strings.Contains(b, s) {
				t.Fatalf("lote %v: falta %q en %s", v, s, loc)
			}
		}
		return b
	}
	lote(url.Values{"n": {"1"}, "accion": {"cerrar"}}, "lote-ok")
	lote(url.Values{"n": {"1", "2"}, "accion": {"cerrar"}}, "lote-ok", "Cerrar como resuelto: 1 issue aplicado, 1 ya estaba así")
	lote(url.Values{"n": {"1"}, "accion": {"columna"}, "valor-columna": {"doing"}}, "lote-cola-igual", "están cerrados o ya estaban así")
	b := lote(url.Values{"n": {"3", "4"}, "accion": {"asignar"}, "valor-asignado": {"nadie-de-nada"}}, "lote-rel-nada",
		"no encontré a esa persona", `value="3" aria-label="Marcar #3" checked`, `value="4" aria-label="Marcar #4" checked`, "Pulsa Aplicar para volver a probar")
	if !strings.Contains(b, `<option value="asignar" selected`) {
		t.Fatal("la acción que no entró vuelve elegida")
	}
	lote(url.Values{"n": {"3"}, "accion": {"tipo"}, "valor-tipo": {"no-hay-tal"}}, "lote-rel-nada", "Poner tipo: 1 rechazado", "ese tipo de issue no existe")
}
