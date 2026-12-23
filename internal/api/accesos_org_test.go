package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["DELETE /api/v1/orgs/{org}/token-access/{id}"] = struct{ api, web string }{"org.access.review", "dueño de la organización, en su página de accesos"}
	escrituras["POST /api/v1/orgs/{org}/token-access/{id}/approve"] = struct{ api, web string }{"org.access.review", "dueño de la organización, en su página de accesos"}
}

// La dueña ve y corta lo que alcanza su organización, y solo eso: otra organización ni lo ve ni lo toca, y el token sigue
// valiendo fuera.
func TestAccesosQueAlcanzanLaOrganizacion(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: m.beto.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}

	// Como en todo lo de una organización, el token necesita además org.read para verla.
	olga := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.OrgRead, authz.OrgAccessReview)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.OrgRead, authz.OrgAccessReview)
	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.UserRead)

	list := func(org, token string) (int, map[string]string) {
		code, obj, _ := m.send("GET", "/api/v1/orgs/"+org+"/token-access", token, "")
		ids := map[string]string{}
		data, _ := obj["data"].([]any)
		for _, x := range data {
			row := x.(map[string]any)
			ids[row["account"].(string)] = row["id"].(string)
		}
		return code, ids
	}
	cut := func(org, id, token string) int {
		code, _, _ := m.send("DELETE", "/api/v1/orgs/"+org+"/token-access/"+id, token, "")
		return code
	}

	code, mine := list(m.org.Slug, olga)
	target := mine[m.ana.Handle]
	if code != http.StatusOK || target == "" {
		t.Fatalf("la dueña no ve el token de un miembro: %d %v", code, mine)
	}
	if code, _ := list(m.org.Slug, beto); code == http.StatusOK {
		t.Error("la dueña de otra organización ve los accesos de esta")
	}
	if code, _ := list(m.org.Slug, m.token(t, m.out, m.out, authz.OrgRead, authz.OrgAccessReview)); code != http.StatusNotFound {
		t.Errorf("alguien de fuera: %d", code)
	}
	if code, ids := list("otra", beto); code != http.StatusOK || ids[m.ana.Handle] != "" {
		t.Errorf("en su organización salen accesos ajenos: %d %v", code, ids)
	}
	if code := cut(m.org.Slug, target, beto); code == http.StatusNoContent {
		t.Error("la dueña de otra organización corta aquí")
	}
	if code := cut("otra", target, beto); code != http.StatusNotFound {
		t.Errorf("cortar en su organización un acceso que no la alcanza: %d", code)
	}
	if code := cut(m.org.Slug, target, olga); code != http.StatusNoContent {
		t.Fatalf("la dueña no puede cortar: %d", code)
	}
	if code := cut(m.org.Slug, target, olga); code != http.StatusNotFound {
		t.Errorf("cortar dos veces: %d", code)
	}
	if _, ids := list(m.org.Slug, olga); ids[m.ana.Handle] != "" {
		t.Error("sigue en la lista")
	}
	if code, _, _ := m.send("GET", "/api/v1/user", ana, ""); code != http.StatusOK {
		t.Errorf("el token cortado en una organización dejó de valer fuera: %d", code)
	}
}

// Con la aprobación exigida, el token nuevo de un miembro no entra hasta que la dueña lo aprueba; fuera sigue sirviendo y la
// dueña de otra organización no lo aprueba.
func TestUnTokenEsperaAprobacion(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})
	if err := m.tok.SetApprovalRequired(ctx, m.caller(m.olga), m.org, true); err != nil {
		t.Fatal(err)
	}
	olga := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.OrgRead, authz.OrgAccessReview)
	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.UserRead)
	private := "/api/v1/projects/" + m.org.Slug + "/" + m.priv.Slug

	// A quien es de la organización se le dice que su token espera (como con SSO), y la respuesta es la misma exista el
	// proyecto o no. A quien no es de ella no se le dice nada.
	for _, path := range []string{private, "/api/v1/projects/" + m.org.Slug + "/no-existe"} {
		if code, obj, _ := m.send("GET", path, ana, ""); code != http.StatusForbidden || errCode(obj) != "agent_access_closed" {
			t.Fatalf("sin aprobar, %s: %d %v", path, code, obj)
		}
	}
	if code, _, _ := m.send("GET", private, m.token(t, m.out, m.out, authz.ProjectRead), ""); code != http.StatusNotFound {
		t.Errorf("alguien de fuera: %d", code)
	}
	if code, _, _ := m.send("GET", "/api/v1/user", ana, ""); code != http.StatusOK {
		t.Errorf("sin aprobar no sirve fuera: %d", code)
	}
	_, obj, _ := m.send("GET", "/api/v1/orgs/"+m.org.Slug+"/token-access?pending=true", olga, "")
	data, _ := obj["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("pendientes: %v", obj)
	}
	id := data[0].(map[string]any)["id"].(string)
	approve := "/api/v1/orgs/" + m.org.Slug + "/token-access/" + id + "/approve"
	if code, _, _ := m.send("POST", approve, ana, ""); code == http.StatusNoContent {
		t.Fatal("se aprueba solo")
	}
	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: m.out.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	foreign := m.token(t, m.out, m.out, authz.OrgRead, authz.OrgAccessReview)
	for _, path := range []string{approve, "/api/v1/orgs/otra/token-access/" + id + "/approve"} {
		if code, _, _ := m.send("POST", path, foreign, ""); code != http.StatusNotFound {
			t.Errorf("la dueña de otra organización, %s: %d", path, code)
		}
	}
	if code, _, _ := m.send("POST", approve, olga, ""); code != http.StatusNoContent {
		t.Fatalf("la dueña no aprueba: %d", code)
	}
	if code, _, _ := m.send("GET", private, ana, ""); code != http.StatusOK {
		t.Errorf("aprobado no entra: %d", code)
	}
}

// Con el tope en lector, un agente con rol de sobra deja de entrar cambios; la persona no cambia y otra organización no lo pone.
func TestElTopeDeLosAgentes(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	az := authz.New(m.q)
	bot := authz.ActorOf(m.bot).WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true, authz.ProjectPropose: true}})
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: m.priv.ID, UserID: &m.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	res := authz.ProjectRes(m.priv)
	if !az.Can(ctx, bot, authz.ProjectLand, res) {
		t.Fatal("antes del tope el agente debería entrar cambios")
	}
	if err := m.tok.SetAgentCeiling(ctx, m.caller(m.out), m.org, authz.RoleReader); err == nil {
		t.Fatal("alguien de fuera pone el tope")
	}
	if err := m.tok.SetAgentCeiling(ctx, m.caller(m.olga), m.org, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if az.Can(ctx, bot, authz.ProjectLand, res) {
		t.Error("con el tope sigue entrando cambios")
	}
	if !az.Can(ctx, bot, authz.ProjectPropose, res) || !az.Can(ctx, bot, authz.ProjectRead, res) {
		t.Error("el tope de lector no debería quitar leer ni proponer")
	}
	if !az.Can(ctx, authz.ActorOf(m.ana), authz.ProjectLand, res) {
		t.Error("el tope recorta a una persona")
	}
}
