package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Mover varios issues marcados a otro proyecto: la opción de la barra, el destino, los rechazos y que cada uno queda transferido.
func TestIssuesBulkMoveWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	src, dst := "/equipo/jig/issues", "/equipo/otro/issues"
	for _, title := range []string{"Uno", "Dos", "Tres"} {
		if w := e.post(t, src, url.Values{"titulo": {title}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}
	b := body(e.get(t, src))
	for _, want := range []string{"Mover a otro proyecto…", "otro (público)"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la barra de lote no ofrece %q", want)
		}
	}
	lote := func(v url.Values) string {
		w := e.post(t, src+"/lote", v, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("lote: %d", w.Code)
		}
		return strings.Join(w.Header().Values("Set-Cookie"), ";")
	}
	for _, destino := range []string{"", "jig", "no-existe"} {
		if c := lote(url.Values{"n": {"1"}, "accion": {"mover"}, "valor-proyecto": {destino}}); !strings.Contains(c, "lote-mover-destino") {
			t.Fatalf("destino %q: %s", destino, c)
		}
	}
	if c := lote(url.Values{"n": {"2", "1", "9"}, "accion": {"mover"}, "valor-proyecto": {"otro"}}); !strings.Contains(c, "lote-mover-parte") {
		t.Fatalf("mover con uno que no existe: %s", c)
	}
	for path, title := range map[string]string{dst + "/1": "Uno", dst + "/2": "Dos"} {
		if !strings.Contains(body(e.get(t, path)), title) {
			t.Fatalf("%s no es %q", path, title)
		}
	}
	if w := e.get(t, src+"/1"); w.Code != http.StatusPermanentRedirect {
		t.Fatalf("la dirección vieja redirige: %d", w.Code)
	}
	if w := e.get(t, src+"/3"); w.Code != http.StatusOK {
		t.Fatalf("el no marcado se queda: %d", w.Code)
	}
}
