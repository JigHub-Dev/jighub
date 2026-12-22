package web_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// La página de un hito: avance, abiertas y cerradas, orden a mano y quién puede ordenar (docs/diseno/HITOS.md).
func TestMilestonePage(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig"
	e.post(t, base+"/hitos", url.Values{"titulo": {"v1"}, "fecha": {"2027-01-31"}, "descripcion": {"lo de **enero**"}}, nil)
	id := e.lastID(t, "milestones")
	page := base + "/hitos/" + id
	for i, title := range []string{"primera", "segunda", "tercera", "ya-hecha"} {
		if w := e.post(t, base+"/issues", url.Values{"titulo": {title}, "body": {"x"}, "plantilla": {"-"}, "hito": {id}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %d: %d", i, w.Code)
		}
	}
	e.post(t, base+"/issues/4/estado", url.Values{"motivo": {"resuelto"}}, nil)

	order := func(b string) string {
		out := ""
		at := map[int]string{}
		for _, title := range []string{"primera", "segunda", "tercera"} {
			if i := strings.Index(b, ">"+title+"</a>"); i >= 0 {
				at[i] = title[:1]
			}
		}
		for i := range len(b) {
			out += at[i]
		}
		return out
	}
	b := expect(t, e.get(t, page), 200, "v1", "31 ene 2027", "<strong>enero</strong>", "25 %", "Abiertas (3)", "Cerradas (1)", "<polyline", "Al principio")
	if order(b) != "pst" || strings.Contains(b, ">ya-hecha</a>") {
		t.Fatalf("de entrada, por número y sin las cerradas: %q", order(b))
	}
	expect(t, e.get(t, page+"?ver=cerradas"), 200, ">ya-hecha</a>")
	if !strings.Contains(body(e.get(t, base+"/hitos")), `href="`+page+`"`) {
		t.Fatal("la lista de hitos lleva a la página de cada uno")
	}

	move := func(n int, how string) {
		t.Helper()
		if w := e.post(t, page+"/orden", url.Values{"n": {strconv.Itoa(n)}, "mover": {how}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("mover #%d %s: %d", n, how, w.Code)
		}
	}
	move(3, "primero")
	if got := order(body(e.get(t, page))); got != "tps" {
		t.Fatalf("al principio: %q", got)
	}
	move(3, "abajo")
	if got := order(body(e.get(t, page))); got != "pts" {
		t.Fatalf("bajar: %q", got)
	}
	// Salir del hito y volver quita el puesto: la issue vuelve al final.
	e.post(t, base+"/issues/1/hito", url.Values{"hito": {""}}, nil)
	e.post(t, base+"/issues/1/hito", url.Values{"hito": {id}}, nil)
	if got := order(body(e.get(t, page))); got != "tsp" {
		t.Fatalf("al volver, al final: %q", got)
	}

	// Quien solo lee la ve, sin botones, y no ordena.
	owner := e.cookie
	lectora := e.addUser(t, "lectora", "reader", false)
	e.cookie = e.loginAs(t, "lectora")
	// El proyecto sincronizado es privado: el rol de la organización no lo abre, hace falta uno en el proyecto.
	expect(t, e.get(t, page), http.StatusNotFound)
	p, err := e.q.GetProject(t.Context(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &lectora.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, e.get(t, page), 200, "Abiertas (3)"); strings.Contains(b, "/orden") || strings.Contains(b, "Editar el hito") {
		t.Fatal("quien solo lee no tiene botones de orden ni de edición")
	}
	// La web niega con un aviso y vuelve; solo un movimiento hecho lleva a la fila (#fila-N).
	if w := e.post(t, page+"/orden", url.Values{"n": {"2"}, "mover": {"primero"}}, nil); strings.Contains(w.Header().Get("Location"), "#fila-") {
		t.Fatalf("quien solo lee no ordena: %d %s", w.Code, w.Header().Get("Location"))
	}
	e.cookie = owner
	if got := order(body(e.get(t, page))); got != "tsp" {
		t.Fatalf("el orden no cambió: %q", got)
	}

	// Lo que no existe y lo privado.
	if w := e.get(t, base+"/hitos/"+uuid.NewString()); w.Code != http.StatusNotFound {
		t.Fatalf("hito que no existe: %d", w.Code)
	}
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	if w := e.anon(t, page); w.Code != http.StatusNotFound {
		t.Fatalf("un anónimo no ve el hito de un proyecto privado: %d", w.Code)
	}
}
