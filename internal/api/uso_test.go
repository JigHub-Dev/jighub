package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/apiusage"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/tokens"
)

// sesionJh autentica como el servidor OAuth una sesión de `jh`: la aplicación propia del programa de terminal.
type sesionJh struct {
	who store.User
	app uuid.UUID
}

func (o sesionJh) Authenticate(context.Context, string, string) (tokens.Principal, error) {
	scope := authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{authz.UserRead: true}}
	return tokens.Principal{Actor: authz.ActorOf(o.who).WithToken(scope), Audience: tokens.AudienceAPI, App: o.app,
		Token: store.ApiToken{ID: scope.ID, UserID: o.who.ID, Prefix: tokens.PrefixOAuthAccess}}, nil
}

func TestUsoDeLaAPI(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	rec := apiusage.NewRecorder(f.q)
	f.a.SetUsage(rec)
	flush := func() {
		t.Helper()
		if err := rec.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.OrgRead, authz.ProjectRead)
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.OrgRead)
	bot := f.token(t, f.bot, f.ana, authz.UserRead, authz.ProjectRead)

	f.get("/api/v1/projects/acme/abierto", ana)
	f.get("/api/v1/projects/acme/no-existe?dato=privado", ana)
	flush()
	f.get("/api/v1/projects/acme/abierto", ana) // en otra tanda: se suma
	f.get("/api/v1/projects/acme/abierto", bot)
	flush()

	code, obj, _, _ := f.get("/api/v1/user/usage", ana)
	data, _ := obj["data"].([]any)
	if code != http.StatusOK || len(data) != 1 {
		t.Fatalf("lo de ana: %d %v", code, obj)
	}
	mine := data[0].(map[string]any)
	if mine["kind"] != "token" || mine["requests"] != 3.0 || mine["errors"] != 1.0 || mine["rate_limited"] != 0.0 {
		t.Errorf("cifras: %v", mine)
	}
	raw, _ := json.Marshal(obj)
	if !strings.Contains(string(raw), "GET /api/v1/projects/{org}/{project}") || strings.Contains(string(raw), "no-existe") || strings.Contains(string(raw), "privado") {
		t.Errorf("la ruta sale como patrón, sin valores ni consulta: %s", raw)
	}

	// Cada quien, lo suyo.
	if _, obj, _, _ := f.get("/api/v1/user/usage", beto); strings.Contains(toJSON(obj), "projects/{org}") {
		t.Errorf("beto ve lo de otra cuenta: %v", obj)
	}
	// Lo de un agente: su responsable sí, otra persona y el propio agente por esa ruta no.
	code, obj, _, _ = f.get("/api/v1/agents/claude-ana/usage", ana)
	if data, _ := obj["data"].([]any); code != http.StatusOK || len(data) != 1 || data[0].(map[string]any)["requests"] != 1.0 {
		t.Errorf("agente, su responsable: %d %v", code, obj)
	}
	for name, tok := range map[string]string{"otra persona": beto, "el propio agente": bot} {
		if code, obj, _, _ := f.get("/api/v1/agents/claude-ana/usage", tok); code != http.StatusNotFound {
			t.Errorf("agente, %s: %d %v", name, code, obj)
		}
	}
	if code, _, _, _ := f.get("/api/v1/user/usage", bot); code != http.StatusOK {
		t.Error("un agente ve lo de sus propios tokens")
	}

	// Sin user.read, con un token recortado a un proyecto o con uno de aplicación no se piden las cifras.
	if code, _, _, _ := f.get("/api/v1/user/usage", f.token(t, f.ana, f.ana, authz.ProjectRead)); code != http.StatusForbidden {
		t.Errorf("sin user.read: %d", code)
	}
	bounded, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "uno", Permissions: []authz.Action{authz.UserRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _, _ := f.get("/api/v1/user/usage", bounded); code != http.StatusForbidden {
		t.Errorf("recortado a un proyecto: %d", code)
	}
	pr, err := f.tok.Authenticate(ctx, ana, "203.0.113.1")
	if err != nil {
		t.Fatal(err)
	}
	pr.App = uuid.New()
	req := httptest.NewRequest("GET", "/api/v1/user/usage", nil).WithContext(api.Internal(ctx, pr, "203.0.113.1"))
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("token de aplicación: %d %s", w.Code, w.Body)
	}

	// La sesión de `jh` es de la propia persona: sí las ve.
	term, err := f.q.GetOAuthAppByClientID(ctx, terminalid.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	f.tok.OAuth = sesionJh{f.ana, term.ID}
	if code, obj, _, _ := f.get("/api/v1/user/usage", tokens.PrefixOAuthAccess+"jh"); code != http.StatusOK {
		t.Errorf("sesión de jh: %d %v", code, obj)
	}

	// El total de una aplicación, solo para su dueña.
	app, err := f.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jhc_uso", Name: "Panel", HomepageUrl: "https://panel.example.com",
		OwnerUserID: &f.beto.ID, RedirectUris: []string{"https://panel.example.com/cb"}, Scopes: []string{"project.read"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO api_usage (day, kind, subject_id, user_id, route, requests, errors, limited)
		VALUES (current_date, 'app', $1, $2, 'GET /api/v1/user', 5, 1, 0), (current_date - 40, 'app', $1, $2, 'GET /api/v1/user', 9, 0, 0)`, app.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _, _ := f.get("/api/v1/apps/jhc_uso/usage", ana); code != http.StatusNotFound {
		t.Errorf("aplicación ajena: %d", code)
	}
	code, obj, _, _ = f.get("/api/v1/apps/jhc_uso/usage", beto)
	if code != http.StatusOK || obj["users"] != 1.0 || obj["requests"] != 5.0 || strings.Contains(toJSON(obj), f.ana.ID.String()) {
		t.Errorf("total de la aplicación, sin decir quiénes: %d %v", code, obj)
	}

	// Retención.
	if n, err := apiusage.Purge(ctx, f.q, time.Now()); err != nil || n != 1 {
		t.Errorf("la purga borra lo de hace 40 días: %d %v", n, err)
	}
}

func TestUsoCuentaLosRechazosPorLimite(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	rec := apiusage.NewRecorder(f.q)
	a := api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", TokenPerMinute: 1})
	a.SetUsage(rec)
	f.h = a
	tok := f.token(t, f.ana, f.ana, authz.UserRead)
	f.get("/api/v1/user", tok)
	if code, _, _, _ := f.get("/api/v1/user", tok); code != http.StatusTooManyRequests {
		t.Fatalf("quería 429: %d", code)
	}
	if err := rec.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	var requests, errored, limited int64
	if err := f.pool.QueryRow(ctx, `SELECT requests, errors, limited FROM api_usage WHERE user_id = $1`, f.ana.ID).Scan(&requests, &errored, &limited); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || errored != 0 || limited != 1 {
		t.Errorf("peticiones %d, errores %d, por límite %d", requests, errored, limited)
	}
}

func toJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
