package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func (e *env) bearer(t *testing.T, method, path, token, send string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, origin+path, strings.NewReader(send))
	r.Header.Set("Authorization", "Bearer "+token)
	if send != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Retirar una invitación por token (API, jh, MCP) quita su aviso de los pendientes de la persona invitada, igual que la web.
func TestRetirarInvitacionPorTokenQuitaElAviso(t *testing.T) {
	e := newCloudEnv(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil)
	e.login(t) // ana: dueña de «equipo»
	ana := e.cookie
	beto := e.addUser(t, "beto", "", false)
	caro := e.addUser(t, "caro", "", false)
	ctx := context.Background()

	expect(t, e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"contributor"}}), http.StatusSeeOther)
	rows, err := e.q.ListMyMemberInvites(ctx, beto.ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("la invitación: %+v %v", rows, err)
	}
	path := "/api/v1/orgs/equipo/invitations/" + rows[0].ID.String()
	mine := e.newToken(t, "invitaciones", "project.read", "org.invites")

	e.sessionFor(t, caro.ID)
	theirs := e.newToken(t, "ajeno", "project.read", "org.invites")
	e.sessionFor(t, beto.ID)
	betoCookie := e.cookie
	const title = "Te invitaron a la organización @equipo"
	expect(t, e.get(t, "/para-mirar"), 200, title)

	if w := e.bearer(t, http.MethodDelete, path, theirs, ""); w.Code == http.StatusNoContent {
		t.Fatalf("otra cuenta retiró la invitación: %d", w.Code)
	}
	expect(t, e.get(t, "/para-mirar"), 200, title)

	e.cookie = ana
	expect(t, e.bearer(t, http.MethodDelete, path, mine, ""), http.StatusNoContent)
	e.cookie = betoCookie
	if b := expect(t, e.get(t, "/para-mirar"), 200); strings.Contains(b, title) {
		t.Error("retirada por token, el aviso sigue pendiente")
	}
}

// Pedir acceso por token avisa a quien puede contestar, igual que pedirlo en la web.
func TestPedirAccesoPorTokenAvisaAQuienContesta(t *testing.T) {
	e := newEnv(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, nil, bus), bus, nil)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "abierto", Name: "Abierto", JigdProject: "abierto", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	beto := e.addUser(t, "beto", "", false)
	e.sessionFor(t, beto.ID)
	token := e.newToken(t, "pedir", "project.read", "project.comment")

	expect(t, e.bearer(t, http.MethodPost, "/api/v1/projects/equipo/abierto/access-requests", token, `{"role":"contributor"}`), http.StatusCreated)
	e.cookie = ana
	expect(t, e.get(t, "/para-mirar"), 200, "@beto pide acceso a equipo/abierto")
}
