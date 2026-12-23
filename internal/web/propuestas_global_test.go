package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestPropuestasEntreProyectos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"zzguia"}, "descripcion": {""}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}

	ver := func(query string) string {
		t.Helper()
		w := e.get(t, "/propuestas"+query)
		if w.Code != http.StatusOK {
			t.Fatalf("/propuestas%s: %d", query, w.Code)
		}
		return w.Body.String()
	}
	// Lo propio no espera la revisión de quien lo propuso.
	if b := ver(""); strings.Contains(b, "zzguia") || !strings.Contains(b, "Nada por revisar") {
		t.Error("por revisar enseña lo propio")
	}
	if !strings.Contains(ver("?ver=mias"), "zzguia") {
		t.Error("mías no la enseña")
	}
	if strings.Contains(ver("?ver=mias&estado=merged"), "zzguia") {
		t.Error("una abierta sale entre las unidas")
	}

	cuenta := func(handle, rol string) {
		t.Helper()
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if rol != "" {
			org, _ := e.q.GetOrgBySlug(ctx, "equipo")
			if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: rol}); err != nil {
				t.Fatal(err)
			}
		}
		e.sessionFor(t, u.ID)
	}
	cuenta("beto", "owner")
	if !strings.Contains(ver(""), "zzguia") {
		t.Error("quien puede unir no la ve por revisar")
	}
	if strings.Contains(ver("?ver=mias"), "zzguia") {
		t.Error("sale como de quien no la propuso")
	}

	// Pedir revisión: a quien puede unir sí; a quien no existe y a quien no puede, la misma negativa.
	beto := e.cookie
	cuenta("dani", "")
	e.cookie = ana
	pedir := func(ruta, quien string) {
		t.Helper()
		if w := e.postForm(t, "/equipo/jig/propuestas/1/"+ruta, url.Values{"quien": {quien}}); w.Code != http.StatusSeeOther {
			t.Fatalf("%s %s: %d", ruta, quien, w.Code)
		}
	}
	pedidas := func() (n int) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM proposal_review_requests`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	pedir("revisores", "nadie")
	pedir("revisores", "dani")
	pedir("revisores", "ana")
	if pedidas() != 0 {
		t.Fatal("se pidió a quien no puede unir o a quien propuso")
	}
	pedir("revisores", "@beto")
	pedir("revisores", "beto")
	if pedidas() != 1 {
		t.Fatal("no quedó una sola petición")
	}
	var avisos int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM conv_notices WHERE kind = 'review_request' AND subject_kind = 'proposal'`).Scan(&avisos); err != nil {
		t.Fatal(err)
	}
	if avisos != 1 {
		t.Errorf("avisos: %d", avisos)
	}
	e.cookie = beto
	if !strings.Contains(ver(""), "Te pidieron revisarla") {
		t.Error("la petición no sale marcada")
	}
	e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"La miro"}})
	if strings.Contains(ver(""), "Te pidieron revisarla") {
		t.Error("sigue marcada después de comentar")
	}
	// Quien ve el proyecto pero no la propuso ni puede unir no retira la petición de otro.
	// Interno: la organización lo lee (en un privado, su rol de la organización no cuenta).
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'internal'`); err != nil {
		t.Fatal(err)
	}
	cuenta("eva", "reader")
	pedir("revisores/quitar", "beto")
	if pedidas() != 1 {
		t.Error("alguien de solo lectura retiró la petición")
	}
	// Quien no es de la organización ni llega a la ruta: para él el proyecto no existe.
	cuenta("fran", "")
	if w := e.postForm(t, "/equipo/jig/propuestas/1/revisores/quitar", url.Values{"quien": {"beto"}}); w.Code != http.StatusNotFound || pedidas() != 1 {
		t.Fatalf("un extraño: %d, pedidas %d", w.Code, pedidas())
	}
	e.cookie = beto
	pedir("revisores/quitar", "beto")
	if pedidas() != 0 {
		t.Error("quien fue pedido no pudo quitarse")
	}

	// Responsables: asigna quien puede, con el permiso de los issues; quien solo lee no.
	asignados := func() (n int) {
		t.Helper()
		if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM proposal_assignees`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	e.postForm(t, "/equipo/jig/propuestas/1/asignados", url.Values{"asignado": {"beto"}})
	if asignados() != 1 {
		t.Error("el dueño no pudo asignar")
	}
	cuenta("gus", "reader")
	e.postForm(t, "/equipo/jig/propuestas/1/asignados", url.Values{"quitar": {"beto"}})
	if asignados() != 1 {
		t.Error("alguien de solo lectura quitó al responsable")
	}
	e.cookie = beto

	// Quien no puede leer el proyecto no la ve en ninguna pestaña.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private'`); err != nil {
		t.Fatal(err)
	}
	cuenta("carla", "")
	for _, q := range []string{"", "?ver=mias", "?ver=todas", "?ver=todas&pagina=999999999"} {
		if strings.Contains(ver(q), "zzguia") {
			t.Errorf("un extraño la ve en /propuestas%s", q)
		}
	}

	e.cookie = nil
	if w := e.get(t, "/propuestas"); w.Code == http.StatusOK {
		t.Errorf("sin entrar: %d", w.Code)
	}
	e.cookie = ana
}
