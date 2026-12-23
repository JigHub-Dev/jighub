package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestAgenteConPermisoMarcadoPublicaArchivaYRenombra(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	marked := []authz.Action{authz.ProjectRead, authz.ProjectVisibility, authz.ProjectArchive, authz.ProjectRename}

	// Solo quien responde por el agente los marca: ni la administración de la instalación.
	admin := m.out
	admin.IsInstanceAdmin = true
	if _, _, err := m.tok.Create(ctx, m.caller(admin), tokens.CreateInput{Owner: m.bot, Name: "t", Permissions: marked}); err == nil {
		t.Fatal("quien no responde por el agente le marcó publicar")
	}

	bot := m.token(t, m.bot, m.ana, marked...)
	publish := func(slug string) int {
		t.Helper()
		req := httptest.NewRequest("PUT", "/api/v1/projects/acme/"+slug+"/visibility", strings.NewReader(`{"visibility":"public"}`))
		req.Header.Set("Authorization", "Bearer "+bot)
		w := httptest.NewRecorder()
		m.h.ServeHTTP(w, req)
		return w.Code
	}
	can := func(act authz.Action, p store.Project) bool {
		t.Helper()
		pr, err := m.tok.Authenticate(ctx, bot, "198.51.100.3")
		if err != nil {
			t.Fatal(err)
		}
		return authz.New(m.q).Can(ctx, pr.Actor, act, authz.ProjectRes(p))
	}

	m.projectRole(t, m.priv, m.ana, "owner")
	if code := publish("cerrado"); code != http.StatusNotFound {
		t.Fatalf("agente sin trabajar en el proyecto: %d", code)
	}
	m.projectRole(t, m.priv, m.bot, "contributor")
	m.projectRole(t, m.priv, m.ana, "maintainer")
	if code := publish("cerrado"); code != http.StatusForbidden {
		t.Fatalf("quien responde solo mantiene: %d", code)
	}
	m.projectRole(t, m.priv, m.ana, "owner")
	m.projectRole(t, m.pub, m.bot, "maintainer")
	for _, act := range marked[1:] {
		if can(act, m.pub) {
			t.Fatalf("proyecto de otro dueño: %s", act)
		}
	}
	if !can(authz.ProjectArchive, m.priv) || can(authz.ProjectRename, m.priv) {
		t.Fatal("archivar es del dueño del proyecto; renombrar, además, de un dueño de la organización")
	}
	if err := m.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: m.org.ID, UserID: m.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if !can(authz.ProjectRename, m.priv) {
		t.Fatal("con ana dueña de la organización, renombrar")
	}
	if code := publish("cerrado"); code != http.StatusOK {
		t.Fatalf("con permiso: %d", code)
	}

	// La auditoría apunta al agente y a quien responde por él.
	rows, err := m.q.ListAuditForOrg(ctx, store.ListAuditForOrgParams{OrgID: &m.org.ID, ID: 1 << 60, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Action == "project.visibility" && r.ResourceID == "cerrado" && r.Result == "ok" {
			if r.ActorID == nil || *r.ActorID != m.bot.ID || r.OnBehalfOf == nil || *r.OnBehalfOf != m.ana.ID {
				t.Fatalf("auditoría sin agente y responsable: %+v", r)
			}
			return
		}
	}
	t.Fatal("sin auditoría")
}
