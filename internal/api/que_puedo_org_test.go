package api_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// «Qué puedo hacer» en una organización: dice por qué no y a quién pedirlo, y a quien no es de ella le contesta lo mismo que
// si no existiera.
func TestQuePuedoEnLaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mk := func(handle, role string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	olga, zoe := mk("olga", "owner"), mk("zoe", "")
	f.botEnCerrado(t, "contributor")
	const path = "/api/v1/orgs/acme/what-can-i-do"
	errorOf := func(body map[string]any) [2]string {
		e, _ := body["error"].(map[string]any)
		code, _ := e["code"].(string)
		msg, _ := e["message"].(string)
		return [2]string{code, msg}
	}
	denied := func(body map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, x := range body["cannot"].([]any) {
			d := x.(map[string]any)
			out[d["permission"].(string)] = d
		}
		return out
	}

	ana := f.token(t, f.ana, f.ana, authz.OrgRead, authz.UserRead, authz.ProjectRead)
	code, body, _, _ := f.get(path, ana)
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	if body["role"] != "contributor" {
		t.Errorf("rol: %v", body["role"])
	}
	var owners []string
	for _, o := range body["org_owners"].([]any) {
		owners = append(owners, o.(string))
	}
	if !slices.Equal(owners, []string{"olga"}) {
		t.Errorf("dueños: %v", owners)
	}
	d := denied(body)["org.settings"]
	if d == nil || d["reason"] != "token_permission" || d["needs_role"] != "owner" || !strings.Contains(d["how"].(string), "dueño de la organización") {
		t.Errorf("org.settings: %v", d)
	}
	if denied(body)["org.read"] != nil {
		t.Error("org.read lo tiene")
	}

	// Cuenta ajena: lo mismo que lo que no existe, en la organización y en el proyecto.
	ajena := f.token(t, zoe, zoe, authz.OrgRead, authz.ProjectRead)
	for _, pair := range [][2]string{
		{path, "/api/v1/orgs/nada/what-can-i-do"},
		{"/api/v1/projects/acme/cerrado/what-can-i-do", "/api/v1/projects/acme/nada/what-can-i-do"},
		{"/api/v1/projects/acme/cerrado/what-can-i-do", "/api/v1/projects/nada/nada/what-can-i-do"},
	} {
		c1, b1, _, _ := f.get(pair[0], ajena)
		c2, b2, _, _ := f.get(pair[1], ajena)
		if c1 != 404 || c2 != 404 || errorOf(b1) != errorOf(b2) {
			t.Errorf("%s: %d %v / %d %v", pair[0], c1, b1, c2, b2)
		}
	}
	// Sin org.read el «no» depende solo del token.
	sin := f.token(t, zoe, zoe, authz.ProjectRead)
	c1, b1, _, _ := f.get(path, sin)
	c2, b2, _, _ := f.get("/api/v1/orgs/nada/what-can-i-do", sin)
	if c1 != 403 || c2 != 403 || errorOf(b1) != errorOf(b2) {
		t.Errorf("sin org.read: %d %v / %d %v", c1, b1, c2, b2)
	}
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}

	jh := jhDe(t, f.servidor(t), ana)
	if code, out := jh("que-puedo", "acme"); code != 0 || !strings.Contains(out, "acme: rol Contribuidor.") || !strings.Contains(out, "Dueños de la organización: @olga.") {
		t.Errorf("jh que-puedo acme: %d %s", code, out)
	}

	// Un freno no se cuenta como si fuera cosa del rol.
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	if err := f.tok.SetAgentCeiling(ctx, f.caller(olga), f.org, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	code, body, _, _ = f.get("/api/v1/projects/acme/cerrado/what-can-i-do", bot)
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	d = denied(body)["project.land"]
	if d == nil || d["reason"] != "blocked" || !strings.Contains(d["how"].(string), "limita a sus agentes") || !strings.Contains(d["how"].(string), "dueño") {
		t.Errorf("con tope: %v", d)
	}
}
