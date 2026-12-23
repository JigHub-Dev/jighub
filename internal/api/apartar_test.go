package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIApartarTarea(t *testing.T) {
	f := setup(t)
	f.withTools(t) // las etiquetas viven con el tronco
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := f.acc.CreateAgent(ctx, f.caller(carla), accounts.AgentInput{Handle: "claude-carla"})
	if err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings, authz.UserRead)
	out := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	agent := f.token(t, bot, carla, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	const base = "/api/v1/projects/acme/abierto"
	want := func(code int, method, path, token, body string) map[string]any {
		t.Helper()
		got, obj, _ := f.send(method, path, token, body)
		if got != code {
			t.Fatalf("%s %s: %d %v", method, path, got, obj)
		}
		return obj
	}
	if code, obj, _ := f.send("POST", base+"/labels/defaults", maint, ""); code >= 300 {
		t.Fatalf("etiquetas: %d %v", code, obj)
	}
	want(http.StatusCreated, "POST", base+"/issues", maint, `{"title":"Corregir una tilde","labels":["buen primer cambio"]}`)
	want(http.StatusCreated, "POST", base+"/issues", maint, `{"title":"Renombrar una funcion","labels":["apto para agentes"]}`)

	// Apagado de origen, y lo enciende una persona que mantiene.
	want(http.StatusConflict, "PUT", base+"/issues/1/claim", out, "")
	want(http.StatusForbidden, "PATCH", base+"/claims/settings", out, `{"enabled":true}`)
	if obj := want(http.StatusOK, "PATCH", base+"/claims/settings", maint, `{"enabled":true,"max_per_person":1}`); obj["days"] != float64(7) {
		t.Errorf("lo que no se manda no cambia: %v", obj)
	}

	// Un agente no toma las de personas; la suya cuenta para el tope de quien responde por él.
	want(http.StatusConflict, "PUT", base+"/issues/1/claim", agent, "")
	obj := want(http.StatusOK, "PUT", base+"/issues/2/claim", agent, "")
	if obj["by"] != "claude-carla" || obj["responsible"] != "carla" {
		t.Errorf("quién la lleva y quién responde: %v", obj)
	}
	if obj := want(http.StatusConflict, "PUT", base+"/issues/1/claim", out, ""); obj["error"].(map[string]any)["code"] != "claim_limit" {
		t.Errorf("tope: %v", obj)
	}
	want(http.StatusConflict, "PUT", base+"/issues/2/claim", maint, "")

	if obj := want(http.StatusOK, "GET", base+"/claims", "", ""); len(obj["claims"].([]any)) != 1 {
		t.Errorf("lista del proyecto: %v", obj)
	}
	req := httptest.NewRequest("GET", "/api/v1/user/claims", nil)
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+out)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "claude-carla") {
		t.Errorf("las de la persona y sus agentes: %d %s", rec.Code, rec.Body.String())
	}

	// La persona suelta la de su agente.
	want(http.StatusNoContent, "DELETE", base+"/issues/2/claim", out, "")
	want(http.StatusOK, "PUT", base+"/issues/1/claim", out, "")
	// El agente no suelta la de su persona; quien mantiene la quita.
	want(http.StatusNotFound, "DELETE", base+"/issues/1/claim", agent, "")
	want(http.StatusNoContent, "DELETE", base+"/issues/1/claim", maint, "")
	want(http.StatusConflict, "PUT", base+"/issues/1/claim", out, "")

	// De un proyecto privado, sin acceso, no se sabe nada.
	want(http.StatusNotFound, "GET", "/api/v1/projects/acme/cerrado/claims", out, "")
}
