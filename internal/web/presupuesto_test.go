package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// El presupuesto lo pone y lo levanta una persona con permiso de ajustes en la web; al llegar, el agente queda frenado aunque
// borre lo enviado o alguien suba el tope. Un token no puede ponerlo ni levantarlo, y alguien de otro proyecto no lo ve.
func TestPresupuestoDeTokens(t *testing.T) {
	e := newTrunksEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	project, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "pv"})
	if err != nil {
		t.Fatal(err)
	}
	az := authz.New(e.q)
	caller := accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}
	bot, err := accounts.New(e.pl, az).CreateAgent(ctx, caller, accounts.AgentInput{Handle: "claude-ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: project.ID, UserID: &bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	token := func(owner store.User, perms ...authz.Action) string {
		raw, _, err := tokens.New(e.pl, az).Create(ctx, caller, tokens.CreateInput{Owner: owner, Name: "t", Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	agent := token(bot, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment)
	owner := token(ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment)

	send := func(method, path, tok, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	const api, page = "/api/v1/projects/equipo/pv", "/equipo/pv/gasto/presupuesto"
	budget := func() map[string]any {
		t.Helper()
		code, out := send("GET", api+"/token-budget", agent, "")
		if code != http.StatusOK {
			t.Fatalf("ver el presupuesto: %d %v", code, out)
		}
		return out
	}
	report := func(key, n string) {
		t.Helper()
		body := `{"entries":[{"key":"` + key + `","day":"` + time.Now().UTC().Format(time.DateOnly) + `","model":"m","input_tokens":` + n + `}]}`
		if code, out := send("POST", api+"/token-usage", agent, body); code != http.StatusOK {
			t.Fatalf("anotar: %d %v", code, out)
		}
	}

	if w := e.cpost(t, page, url.Values{"periodo": {"month"}, "tokens": {"1.000"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("poner: %d %s", w.Code, body(w))
	}
	report("a", "400")
	if out := budget(); out["stopped"] != false || out["remaining"] != float64(600) {
		t.Fatalf("queda: %v", out)
	}
	report("b", "600")
	out := budget()
	if out["stopped"] != true || out["remaining"] != float64(0) || !strings.Contains(out["reason"].(string), "persona") {
		t.Fatalf("frenado: %v", out)
	}
	// Tomar de la cola y entrar cambios quedan cerrados; leer, no.
	if code, out := send("POST", api+"/queue/next", agent, ""); code != http.StatusForbidden || out["error"].(map[string]any)["code"] != "budget_exhausted" {
		t.Fatalf("tomar: %d %v", code, out)
	}
	code, status := send("GET", api+"/land-status", agent, "")
	if raw, _ := json.Marshal(status["reasons"]); code != http.StatusOK || status["can_land"] != false || !strings.Contains(string(raw), "presupuesto de tokens") {
		t.Fatalf("entrar: %d %v", code, status)
	}
	// Un agente no borra lo enviado; una persona sí, y tampoco levanta el freno.
	if code, _ := send("DELETE", api+"/token-usage", agent, ""); code != http.StatusForbidden {
		t.Fatalf("borrar siendo un agente: %d", code)
	}
	if code, _ := send("DELETE", api+"/token-usage", owner, ""); code != http.StatusOK {
		t.Fatalf("borrar: %d", code)
	}
	if out := budget(); out["stopped"] != true {
		t.Fatalf("borrar levantó el freno: %v", out)
	}

	var id string
	if err := e.pl.QueryRow(ctx, `SELECT id::text FROM token_budgets WHERE project_id = $1`, project.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	lift := page + "/" + id + "/levantar"
	// Un token no pone ni levanta: la web pide sesión y la API no tiene esas rutas.
	for _, tok := range []string{agent, owner} {
		send("POST", lift, tok, "")
		send("POST", page, tok, "")
		if code, _ := send("POST", api+"/token-budget", tok, `{"tokens":1}`); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Fatalf("la API no debe escribir el presupuesto: %d", code)
		}
	}
	if out := budget(); out["stopped"] != true {
		t.Fatalf("un token levantó el freno: %v", out)
	}
	// Subirlo no lo levanta.
	if w := e.cpost(t, page, url.Values{"periodo": {"month"}, "tokens": {"5000"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("subir: %d", w.Code)
	}
	if out := budget(); out["stopped"] != true {
		t.Fatalf("subir levantó el freno: %v", out)
	}
	// Sin permiso de ajustes, no.
	setRole := func(role string) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, `UPDATE org_members SET role = $1 WHERE user_id = $2`, role, ana.ID); err != nil {
			t.Fatal(err)
		}
	}
	setRole("contributor")
	e.cpost(t, lift, url.Values{})
	if out := budget(); out["stopped"] != true {
		t.Fatalf("sin ajustes se levantó: %v", out)
	}
	setRole("owner")
	if w := e.cpost(t, lift, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("levantar: %d", w.Code)
	}
	if out := budget(); out["stopped"] != false || out["remaining"] != float64(5000) {
		t.Fatalf("levantado: %v", out)
	}
	var lifted int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'token_budget.lifted'`).Scan(&lifted); err != nil || lifted != 1 {
		t.Fatalf("auditoría: %d %v", lifted, err)
	}

	// En el proyecto de otro no se ve ni se pone.
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "de-otro", Name: "De otro", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "ajeno", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := send("GET", "/api/v1/projects/de-otro/ajeno/token-budget", owner, ""); code != http.StatusNotFound {
		t.Fatalf("ver el de otro: %d", code)
	}
	if w := e.cpost(t, "/de-otro/ajeno/gasto/presupuesto", url.Values{"periodo": {"day"}, "tokens": {"1"}}); w.Code != http.StatusNotFound {
		t.Fatalf("poner en el de otro: %d", w.Code)
	}
}
