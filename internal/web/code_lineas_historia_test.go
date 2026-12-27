package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
	"jighub/internal/web"
)

func TestHistoriaDeLineas(t *testing.T) {
	e := newCodeEnv(t)
	expect(t, e.get(t, "/equipo/jig/historia-lineas/@3/a.go?l=3"), http.StatusOK,
		"Como están en @3", `href="/equipo/jig/cambio/3"`, "A llama a x", `class="hlin-f hlin-mas"`, `class="hlin-f hlin-menos"`)
	expect(t, e.get(t, "/equipo/jig/historia-lineas/@3/a.go"), http.StatusOK, "Escribe qué líneas")
	expect(t, e.get(t, "/equipo/jig/historia-lineas/@3/a.go?l=cero"), http.StatusBadRequest, "de 1000 líneas como mucho")
	expect(t, e.get(t, "/equipo/jig/historia-lineas/@3/a.go?l=900"), http.StatusBadRequest, "El archivo tiene 4 líneas")
	for _, p := range []string{"/equipo/jig/historia-lineas/@3/no.go?l=1", "/equipo/jig/historia-lineas/@99/a.go?l=1"} {
		if w := e.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, quería 404", p, w.Code)
		}
	}
	// «Ver antes»: al archivo justo antes de ese cambio; si no es uno de los que tocaron la línea, la historia.
	w := e.get(t, "/equipo/jig/historia-lineas/@3/a.go?l=3&antes=3")
	if to := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/equipo/jig/archivo/@2/") || !strings.Contains(to, "#L") {
		t.Errorf("antes de @3: %d %q", w.Code, to)
	}
	expect(t, e.get(t, "/equipo/jig/historia-lineas/@3/a.go?l=3&antes=99"), http.StatusOK, "A llama a x")
	// Desde el archivo se llega con las líneas elegidas.
	expect(t, e.get(t, "/equipo/jig/archivo/@3/a.go"), http.StatusOK, `data-historia-lineas="/equipo/jig/historia-lineas/@3/a.go"`)
}

func TestHistoriaDeLineasTapaLasClaves(t *testing.T) {
	e := newCodeEnv(t)
	b := expect(t, e.get(t, "/equipo/jig/historia-lineas/@3/claves.go?l=1-20"), http.StatusOK, "••••••")
	if strings.Contains(b, tokenDeMentira[:12]) || strings.Contains(b, pemDeMentira[:20]) {
		t.Errorf("enseña una clave:\n%s", b)
	}
}

// Quien no puede leer el proyecto ve lo mismo que si no existiera: sin nombre, código ni motivos.
func TestHistoriaDeLineasPorLector(t *testing.T) {
	e := newCodeEnv(t)
	ctx := context.Background()
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []store.CreateProjectParams{
		{OrgID: ajena.ID, Slug: "zzoculto", Name: "Zzsecreto", JigdProject: "zzoculto", Visibility: "private"},
		{OrgID: mustOrg(t, e).ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"},
	} {
		if _, err := e.q.CreateProject(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	w := e.get(t, "/zzajena/zzoculto/historia-lineas/@3/a.go?l=3")
	if b := body(w); w.Code != http.StatusNotFound || strings.Contains(b, "Zzsecreto") || strings.Contains(b, "A llama a x") || strings.Contains(b, "hlin-") {
		t.Errorf("privado ajeno: %d\n%s", w.Code, b)
	}
	expect(t, e.get(t, "/equipo/cerrado/historia-lineas/@3/a.go?l=3"), http.StatusOK, "A llama a x") // la dueña sí
	w = e.anon(t, "/equipo/cerrado/historia-lineas/@3/a.go?l=3")
	if b := body(w); w.Code != http.StatusNotFound || strings.Contains(b, "A llama a x") || strings.Contains(b, "hlin-") {
		t.Errorf("sin sesión en privado: %d\n%s", w.Code, b)
	}
}

func TestBlockSpan(t *testing.T) {
	for _, c := range []struct {
		from, count int
		want        string
	}{{3, 1, "3"}, {3, 4, "3-6"}, {1, 5000, "1-1000"}} {
		if got := web.BlockSpan(c.from, c.count); got != c.want {
			t.Errorf("%d %d: %q", c.from, c.count, got)
		}
	}
}
