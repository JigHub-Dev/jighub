package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// La página de una propuesta solo ofrece a cada quien lo que puede hacer: sin cuenta y con una cuenta sin rol se dice qué
// falta, sin mandar a pedir revisión ni a unir.
func TestPropuestaOfreceSoloLoQueCadaQuienPuede(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 300)])
	}
	hacerPublico(t, e)
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertProposalReviewSettings(ctx, store.UpsertProposalReviewSettingsParams{ProjectID: p.ID, ReviewRequired: true, ReviewMin: 1}); err != nil {
		t.Fatal(err)
	}
	const page = "/equipo/jig/propuestas/1"
	orders := []string{"Pide una revisión", "Pide que la revisen", "Tú no puedes unirla", "Se puede unir sin él", "Márcala", "Sube una versión nueva",
		`action="` + page + `/unir"`, `action="` + page + `/revisores"`, `action="` + page + `/cerrar"`}
	notOffered := func(who, html string, extra ...string) {
		t.Helper()
		for _, o := range append(orders, extra...) {
			if strings.Contains(html, o) {
				t.Errorf("%s: se le ofrece %q", who, o)
			}
		}
		for _, want := range []string{"Falta para unir", "Falta el visto bueno"} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: no se dice %q", who, want)
			}
		}
	}

	// Quien puede unir sigue viendo qué hacer.
	mustContain(t, "quien mantiene", expect(t, e.get(t, page), http.StatusOK), "Pide una revisión", `action="`+page+`/revisores"`)

	anon := expect(t, e.anon(t, page), http.StatusOK)
	notOffered("sin cuenta", anon, "Entra para revisarla")
	mustContain(t, "sin cuenta", anon, "Falta que la unan", "No impide que se una.", `href="/entrar"`)

	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, eva.ID)
	none := expect(t, e.get(t, page), http.StatusOK)
	notOffered("sin rol", none)
	mustContain(t, "sin rol", none, "Falta que la unan")
	t.Logf("sin rol, proponer encima: %d", e.get(t, "/equipo/jig/propuestas/nueva?sobre=1").Code)
	for _, path := range []string{page + "/unir", page + "/revisores"} {
		if w := e.postSeen(t, path, url.Values{"version": {"1"}, "quien": {"ana"}}); w.Code == http.StatusOK {
			t.Errorf("%s sin rol: %d", path, w.Code)
		}
	}

	// La misma cuenta como autora de fuera: puede con lo suyo (cerrarla), pero no pedir revisión ni unir.
	if _, err := e.pool(t).Exec(ctx, `UPDATE proposals SET author_id = $1, author_name = 'eva' WHERE project_id = $2`, eva.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	author := expect(t, e.get(t, page), http.StatusOK)
	mustContain(t, "autora de fuera", author, "Espera a que la revisen y la unan", `action="`+page+`/cerrar"`)
	notContain(t, "autora de fuera", author, "aprueba correr las pruebas", "Pide una revisión", "Pide que la revisen", `action="`+page+`/revisores"`, `action="`+page+`/unir"`)
	if testing.Verbose() {
		for who, html := range map[string]string{"sin cuenta": anon, "sin rol": none, "autora de fuera": author} {
			t.Logf("== %s ==\n%s", who, textOf(html))
		}
	}
}

// Lo que el motor revierte solo va firmado por el sistema, no por un nombre «sin cuenta», en los dos idiomas.
func TestLaReversionDelSistemaDiceQueLaHizoElSistema(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.mu.Lock()
	of := toy.push("jigd", "revertido: la prueba fallaba", toy.trees[1])
	toy.revOf = map[int]int{of: 2}
	toy.undone = map[int]int{2: of}
	toy.mu.Unlock()
	for _, lang := range []string{"es", "en"} {
		who, none := "el sistema", "sin cuenta"
		if lang == "en" {
			who, none = "the system", "no account"
		}
		for _, path := range []string{"/equipo/jig/cambio/3", "/equipo/jig/tronco", "/equipo/jig/historia/a.go"} {
			r := httptest.NewRequest(http.MethodGet, origin+path, nil)
			r.Header.Set("Accept-Language", lang)
			r.AddCookie(e.cookie)
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			html := expect(t, w, http.StatusOK)
			mustContain(t, lang+" "+path, html, "<span>"+who+"</span>")
			notContain(t, lang+" "+path, html, "<span>jigd</span>")
			if path == "/equipo/jig/cambio/3" {
				notContain(t, lang+" "+path, html, ">"+none+"<")
			}
		}
	}
}

// textOf es el texto visible de una página, para leerla en el registro de la prueba.
func textOf(html string) string {
	if _, main, ok := strings.Cut(html, "<main"); ok {
		html = "<main" + main
	}
	return strings.Join(strings.Fields(regexp.MustCompile(`(?s)<svg.*?</svg>|<[^>]*>`).ReplaceAllString(html, " ")), " ")
}
