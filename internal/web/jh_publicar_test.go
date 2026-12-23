package web_test

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/oauthsrv"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/terminalid"
)

// Publicar desde `jh` pide que la persona lo marque al aprobar, alcanza solo a lo que ella ya puede publicar y no abre nada
// más del dueño (archivar, credenciales, accesos).
func TestPublicarDesdeLaTerminal(t *testing.T) {
	e := newDeviceEnvAt(t, "", func(c *config.Config) { c.OpenOrgs = true })
	ctx := rls.Maintenance(context.Background(), "prueba: publicar")
	e.srv.Bootstrap(ctx)
	space, err := e.q.GetOrgBySlug(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: space.ID, Slug: "cuaderno", Name: "cuaderno", JigdProject: "ana.cuaderno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	connect := func(who, ip string, perms ...string) string {
		e.as(t, who)
		m := nuevaMaquina(t, ip)
		device, user := e.begin(t, m, terminalid.ClientID)
		page := expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "Publicar proyectos y cambiar quién los ve", "cualquiera lo leerá")
		if regexp.MustCompile(`value="project\.visibility"\s+checked`).MatchString(page) {
			t.Error("publicar no sale marcado")
		}
		all := expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}, "marcar": {"todo"}}), 200, "Quedó marcado todo")
		for _, p := range oauthsrv.TerminalPermissions {
			if p != authz.ProjectRead && !regexp.MustCompile(`value="`+regexp.QuoteMeta(string(p))+`"\s+checked`).MatchString(all) {
				t.Errorf("«todo» no marcó %s", p)
			}
		}
		expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}, "permiso": perms}), 200, "Terminal conectada")
		code, out := e.poll(t, m, terminalid.ClientID, device)
		if code != 200 {
			t.Fatalf("recoger: %d %v", code, out)
		}
		return out["access_token"].(string)
	}
	visibility := func(p store.Project) string {
		var v string
		if err := e.pl.QueryRow(ctx, `SELECT visibility FROM projects WHERE id = $1`, p.ID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	denied := func(token string, p store.Project, why string) {
		t.Helper()
		before := visibility(p)
		if err := e.srv.SetVisibilityWithToken(context.Background(), token, p, "public"); err == nil || visibility(p) != before {
			t.Errorf("%s: publicó (%v)", why, err)
		}
	}

	unmarked := connect("ana", "203.0.113.31", "project.comment", "project.land")
	denied(unmarked, e.jig, "sin marcarlo")
	denied(unmarked, mine, "sin marcarlo, en su espacio")
	if n := e.cuenta(t, `SELECT count(*) FROM organizations WHERE slug = 'ana' AND private`); n != 1 {
		t.Error("un intento sin permiso abrió el espacio")
	}

	marked := connect("ana", "203.0.113.32", "project.visibility")
	for _, p := range []store.Project{e.jig, mine} {
		if err := e.srv.SetVisibilityWithToken(context.Background(), marked, p, "public"); err != nil || visibility(p) != "public" {
			t.Errorf("marcado, %s: %v (%s)", p.Slug, err, visibility(p))
		}
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'project.visibility' AND token_id IS NOT NULL`); n != 2 {
		t.Errorf("la auditoría apunta el token: %d", n)
	}
	denied(marked, e.secreto, "proyecto de otra organización")
	for _, act := range []authz.Action{authz.ProjectArchive, authz.ProjectCredentials, authz.ProjectAccess, authz.ProjectDelete, authz.ProjectSettings} {
		if ok, err := e.srv.TokenCan(context.Background(), marked, act, e.jig); ok || err != nil {
			t.Errorf("el token no lleva %s: %v %v", act, ok, err)
		}
	}
	if strings.Contains(strings.Join(oauthAllScopes(), " "), "project.visibility") {
		t.Error("una aplicación de terceros no puede pedir project.visibility")
	}

	// Lo demás que la persona marque: llega eso, y ni accesos ni credenciales.
	more := []authz.Action{authz.ProjectSettings, authz.ProjectChecks, authz.ProjectRename, authz.ProjectArchive, authz.ProjectExport,
		authz.ProjectTasksRun, authz.ProjectDeploy}
	var names []string
	for _, a := range more {
		names = append(names, string(a))
	}
	can := func(token string, act authz.Action) bool {
		t.Helper()
		ok, err := e.srv.TokenCan(context.Background(), token, act, e.jig)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	full := connect("ana", "203.0.113.34", names...)
	contributor := connect("beto", "203.0.113.35", names...)
	for _, a := range more {
		if !can(full, a) {
			t.Errorf("marcado y sin efecto: %s", a)
		}
		if can(marked, a) {
			t.Errorf("sin marcar y con efecto: %s", a)
		}
		ofContributor := a == authz.ProjectChecks || a == authz.ProjectDeploy || a == authz.ProjectTasksRun
		if !ofContributor && can(contributor, a) {
			t.Errorf("quien solo contribuye: %s", a)
		}
	}
	for _, a := range []authz.Action{authz.ProjectAccess, authz.ProjectCredentials, authz.ProjectDelete} {
		if can(full, a) {
			t.Errorf("no puede ir en un token: %s", a)
		}
	}
	if err := e.srv.RenameWithToken(context.Background(), marked, e.jig, "jig-2"); err == nil {
		t.Error("renombró sin el permiso")
	}
	if err := e.srv.RenameWithToken(context.Background(), full, e.jig, "jig-2"); err != nil {
		t.Errorf("renombrar con el permiso: %v", err)
	}

	other := connect("beto", "203.0.113.33", "project.visibility")
	if err := e.srv.SetVisibilityWithToken(context.Background(), other, e.jig, "private"); err == nil || visibility(e.jig) != "public" {
		t.Errorf("quien solo contribuye cambió la visibilidad (%v)", err)
	}
}

func oauthAllScopes() []string {
	var out []string
	for _, s := range oauthsrv.AllScopes() {
		out = append(out, s.Scope)
	}
	return out
}
