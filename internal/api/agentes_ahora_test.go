package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/aparatos"
	"jighub/internal/api"
	"jighub/internal/authz"
)

// La lista de agentes dice qué hace cada uno ahora, si está atascado y qué pregunta espera respuesta; otra cuenta no ve nada de
// eso.
func TestAgentesQueHacenAhora(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc,
		Sessions: aparatos.New(f.pool, authz.New(f.q))})
	f.h = f.a
	ago := func(d time.Duration) int64 { return time.Now().Add(-d).UnixMilli() }
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		project, _ := args["project"].(string)
		folders := []any{}
		if project == "cerrado" {
			folders = append(folders, map[string]any{"folder": "cerrado-1", "agent": f.bot.Handle + "/sub", "state": "busy", "task": "arreglar el login",
				"base_tx": 8, "busy_since_ms": ago(3 * time.Hour), "last_photo_ms": ago(2 * time.Hour), "paths": []string{}})
		}
		switch op {
		case "folders":
			return map[string]any{"project": project, "tip": 9, "folders": folders}, ""
		case "board":
			return map[string]any{"project": project, "now_ms": time.Now().UnixMilli(), "folders": []any{}, "approvals": map[string]any{}}, ""
		}
		return nil, "InvalidArgument"
	})
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead) // preguntar es comentar
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/questions", bot, `{"question":"¿Borro la tabla?","blocked":true}`); code != 201 {
		t.Fatalf("preguntar: %d %v", code, obj)
	}
	list := func(token string) string {
		code, obj, _ := f.send("GET", "/api/v1/user/agents", token, "")
		if code != http.StatusOK {
			t.Fatalf("%d %v", code, obj)
		}
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	got := list(f.token(t, f.ana, f.ana, authz.ProjectRead, authz.AccountSessions))
	for _, want := range []string{`"arreglar el login"`, `"stalled":true`, `¿Borro la tabla?`, `/acme/cerrado/preguntas#p-`, `"credentials_expire_at"`} {
		if !strings.Contains(got, want) {
			t.Errorf("Ana no ve %s: %s", want, got)
		}
	}
	if got := list(f.token(t, f.beto, f.beto, authz.ProjectRead, authz.AccountSessions)); strings.Contains(got, "login") || strings.Contains(got, "tabla") {
		t.Errorf("Beto ve lo ajeno: %s", got)
	}
}
