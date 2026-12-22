package web_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Un agente con sesión web: ni «Resolver» ni «Aplicar sugerencia» cierran un hilo que no abrió.
func TestUnAgenteNoCierraHilosAjenosEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"uno\ndos\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	w = e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"Mejor:\n\n```suggestion\ndos y medio\n```\n"}, "path": {"docs/guia.md"}, "side": {"new"}, "line": {"2"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	ana := mustUser(t, e, "ana")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "Ayudante", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: mustOrg(t, e).ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	// El proyecto que se sincroniza de jig es privado: el rol de la organización no lo abre, hace falta uno en el proyecto.
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, bot.ID)
	page := e.get(t, "/equipo/jig/propuestas/1").Body.String()
	m := regexp.MustCompile(`action="(/equipo/jig/propuestas/1/sugerencia/([0-9a-f-]{36})[^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("falta «Aplicar sugerencia»")
	}
	path, id := html.UnescapeString(m[1]), m[2]
	resolved := func() bool {
		t.Helper()
		var yes bool
		if err := e.pl.QueryRow(ctx, "SELECT resolved_at IS NOT NULL FROM conv_comments WHERE id = $1", id).Scan(&yes); err != nil {
			t.Fatal(err)
		}
		return yes
	}
	for _, route := range []string{"/equipo/jig/comentarios/" + id + "/resolver", "/equipo/jig/propuestas/1/comentarios/" + id + "/resolver"} {
		w = e.postForm(t, route, url.Values{})
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "hecho en @N") || resolved() {
			t.Fatalf("%s: %d %s", route, w.Code, body(w))
		}
	}
	if w = e.postForm(t, path, url.Values{"bloque": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("aplicar: %d %s", w.Code, body(w))
	}
	if b := e.get(t, "/equipo/jig/propuestas/1").Body.String(); !strings.Contains(b, "Aplicada en la versión 2") || resolved() {
		t.Fatal("el hilo ajeno queda contestado y abierto")
	}
}
