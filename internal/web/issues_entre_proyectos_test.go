package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Recorrido de la transferencia de un issue a otro proyecto por la web: el botón, el issue nuevo, la redirección permanente de la
// dirección vieja, el rastro en las dos líneas de tiempo y los rechazos.
func TestIssueTransferWeb(t *testing.T) {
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
	if w := e.post(t, src, url.Values{"titulo": {"Esto era de otro proyecto"}, "body": {"Mira #2"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	if w := e.post(t, src+"/1/comentarios", url.Values{"body": {"Un comentario que viaja"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d", w.Code)
	}
	flash := func(w interface{ Header() http.Header }) string {
		return strings.Join(w.Header().Values("Set-Cookie"), ";")
	}

	// el botón aparece con un destino posible
	if b := body(e.get(t, src+"/1")); !strings.Contains(b, "Transferir…") || !strings.Contains(b, `value="otro"`) {
		t.Fatal("la ficha ofrece «Transferir…» con el otro proyecto")
	}
	// sin destino, el mismo proyecto o uno que no existe: aviso y el issue sigue donde estaba
	for _, c := range []struct{ proyecto, flash string }{
		{"", "issue-transfer-sin-valor"},
		{"jig", "issue-transfer-mismo"},
		{"no-existe", "issue-transfer-proyecto"},
	} {
		w := e.post(t, src+"/1/transferir", url.Values{"proyecto": {c.proyecto}}, nil)
		if w.Code != http.StatusSeeOther || !strings.Contains(flash(w), c.flash) {
			t.Fatalf("transferir a %q: %d %s", c.proyecto, w.Code, flash(w))
		}
	}
	if w := e.get(t, src+"/1"); w.Code != http.StatusOK {
		t.Fatalf("el issue no debió moverse: %d", w.Code)
	}

	// transferir: lleva al issue nuevo, con su comentario y la nota de dónde viene
	w := e.post(t, src+"/1/transferir", url.Values{"proyecto": {"otro"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != dst+"/1" || !strings.Contains(flash(w), "issue-transferido") {
		t.Fatalf("transferir: %d %q %s", w.Code, w.Header().Get("Location"), flash(w))
	}
	nuevo := body(e.get(t, dst+"/1"))
	for _, want := range []string{"Esto era de otro proyecto", "Un comentario que viaja", "lo transfirió desde", "jig#1"} {
		if !strings.Contains(nuevo, want) {
			t.Fatalf("el issue nuevo no tiene %q", want)
		}
	}
	if strings.Contains(nuevo, "Transferir…") == false {
		t.Fatal("el nuevo puede volver a transferirse")
	}
	// la dirección vieja redirige para siempre; con ?original se ve el cerrado, con su rastro
	if w := e.get(t, src+"/1"); w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != dst+"/1" {
		t.Fatalf("redirección permanente: %d %q", w.Code, w.Header().Get("Location"))
	}
	viejo := body(e.get(t, src+"/1?original"))
	for _, want := range []string{"lo transfirió a", "otro#1", "Cerrado"} {
		if !strings.Contains(viejo, want) {
			t.Fatalf("el original no tiene %q", want)
		}
	}
	if strings.Contains(viejo, "Transferir…") {
		t.Fatal("un issue ya transferido no ofrece transferirse otra vez")
	}
	// un segundo intento sobre el original avisa
	if w := e.post(t, src+"/1/transferir", url.Values{"proyecto": {"otro"}}, nil); !strings.Contains(flash(w), "issue-transfer-hecho") {
		t.Fatalf("doble transferencia: %d %s", w.Code, flash(w))
	}
}

// Una referencia `otro#1` en un issue se enlaza al otro proyecto cuando quien mira lo puede leer.
func TestIssueCrossProjectReferenceWeb(t *testing.T) {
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
	if w := e.post(t, "/equipo/otro/issues", url.Values{"titulo": {"Pieza del otro"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear en otro: %d", w.Code)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Depende de fuera"}, "body": {"Espera a otro#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear en jig: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/issues/1")); !strings.Contains(b, `href="/equipo/otro/issues/1"`) {
		t.Fatal("la referencia a otro#1 enlaza al otro proyecto")
	}
}

// Una pestaña abierta antes de la transferencia sigue mandando a la ficha vieja, donde nadie vería lo escrito: comentar, comentar y
// reabrir, y editar el título, la descripción o un comentario contestan 409 con dónde está ahora, y no se guarda nada.
func TestIssueTransferStaleTabWeb(t *testing.T) {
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
	expect(t, e.postForm(t, src, url.Values{"titulo": {"Se mueve"}, "body": {"Antes"}}), http.StatusSeeOther)
	expect(t, e.postForm(t, src+"/1/comentarios", url.Values{"body": {"Ya estaba"}}), http.StatusSeeOther)
	m := regexp.MustCompile(`action="(/equipo/jig/comentarios/[^/"]+/editar)"`).FindStringSubmatch(body(e.get(t, src+"/1")))
	if m == nil {
		t.Fatal("no hay formulario de edición")
	}
	expect(t, e.postForm(t, src+"/1/transferir", url.Values{"proyecto": {"otro"}}), http.StatusSeeOther)

	for _, c := range []struct {
		at   string
		form url.Values
	}{
		{src + "/1/comentarios", url.Values{"body": {"tarde"}}},
		{src + "/1/comentarios", url.Values{"body": {"tarde"}, "accion": {"reabrir"}}},
		{src + "/1/titulo", url.Values{"titulo": {"tarde"}, "titulo_antes": {"Se mueve"}}},
		{src + "/1/descripcion", url.Values{"body": {"tarde"}}},
		{m[1], url.Values{"body": {"tarde"}}},
	} {
		w := e.post(t, c.at, c.form, map[string]string{"HX-Request": "true"})
		notice, err := url.PathUnescape(w.Header().Get("X-Jighub-Aviso"))
		if err != nil || w.Code != http.StatusConflict || !strings.Contains(notice, "otro#1") || w.Header().Get("X-Jighub-Destino") != dst+"/1" {
			t.Errorf("%s %v: %d %q %q", c.at, c.form, w.Code, notice, w.Header().Get("X-Jighub-Destino"))
		}
	}
	for _, at := range []string{src + "/1?original", dst + "/1"} {
		if strings.Contains(body(e.get(t, at)), "tarde") {
			t.Errorf("%s guardó lo mandado desde la pestaña vieja", at)
		}
	}
}
