package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Suscribir o silenciar un issue y fijarlo (hasta 3) desde la ficha y la lista.
func TestIssueInteractionWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	for _, title := range []string{"Uno", "Dos", "Tres", "Cuatro"} {
		if w := e.post(t, base, url.Values{"titulo": {title}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}

	// Quien abre el issue lo sigue: la ficha ofrece silenciar.
	b := body(e.get(t, base+"/1"))
	for _, want := range []string{`id="avisos"`, "Sigues este issue", "Silenciar", `action="/equipo/jig/issues/1/suscripcion"`, "Fijar arriba"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la ficha no tiene %q", want)
		}
	}
	if w := e.post(t, base+"/1/suscripcion", url.Values{"accion": {"silenciar"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("silenciar: %d", w.Code)
	}
	b = body(e.get(t, base+"/1"))
	if !strings.Contains(b, "Lo silenciaste") || !strings.Contains(b, "Suscribirme") || strings.Contains(b, "Sigues este issue") {
		t.Fatal("tras silenciar, la ficha ofrece suscribirse")
	}
	e.post(t, base+"/1/suscripcion", url.Values{"accion": {"suscribir"}}, nil)
	if !strings.Contains(body(e.get(t, base+"/1")), "Sigues este issue") {
		t.Fatal("tras suscribirse, la ficha dice que lo sigue")
	}
	// Un anónimo no ve el panel ni puede suscribirse.
	anon := *e
	anon.cookie = nil
	if strings.Contains(body(anon.get(t, base+"/1")), `id="avisos"`) {
		t.Fatal("un anónimo no tiene avisos que gestionar")
	}
	if w := anon.post(t, base+"/1/suscripcion", url.Values{"accion": {"silenciar"}}, nil); w.Code == http.StatusOK {
		t.Fatalf("anónimo suscribe: %d", w.Code)
	}

	// Fijar: hasta 3; el cuarto avisa. Los fijados van arriba con su «Fijado».
	for _, n := range []string{"1", "2", "3"} {
		if w := e.post(t, base+"/"+n+"/fijar", url.Values{"accion": {"fijar"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("fijar #%s: %d", n, w.Code)
		}
	}
	w := e.post(t, base+"/4/fijar", url.Values{"accion": {"fijar"}}, nil)
	if !strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), ";"), "issue-fijar-tope") || strings.Contains(body(e.get(t, base+"/4")), "lo fijó") {
		t.Fatal("el cuarto fijado avisa del tope y no se fija")
	}
	l := body(e.get(t, base))
	if strings.Count(l, `class="iss-fijado"`) != 3 || strings.Index(l, ">Cuatro<") < strings.LastIndex(l, `class="iss-fijado"`) {
		t.Fatalf("la lista pone los 3 fijados arriba: %d", strings.Count(l, `class="iss-fijado"`))
	}
	b = body(e.get(t, base+"/1"))
	if !strings.Contains(b, "Desfijar") || !strings.Contains(b, "lo fijó arriba de la lista") {
		t.Fatal("la ficha ofrece desfijar y la línea de tiempo lo registra")
	}
	e.post(t, base+"/1/fijar", url.Values{"accion": {"desfijar"}}, nil)
	if b := body(e.get(t, base+"/1")); !strings.Contains(b, "lo desfijó") || !strings.Contains(b, "Fijar arriba") {
		t.Fatal("desfijar deja su evento")
	}
	if w := anon.post(t, base+"/2/fijar", url.Values{"accion": {"desfijar"}}, nil); w.Code == http.StatusOK {
		t.Fatalf("anónimo fija: %d", w.Code)
	}
}
