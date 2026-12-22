package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La dirección de un webhook es un secreto: ninguna respuesta la devuelve entera, ni a quien lo administra, y sin
// project.settings no se ve nada.
func TestLaDireccionDelWebhookNoVuelve(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	base := "/api/v1/projects/acme/abierto/webhooks"
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	hooks := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	check := func(what string, v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if strings.Contains(string(raw), "FIRMA-secreta") || strings.Contains(string(raw), "workflows") {
			t.Fatalf("%s devuelve la dirección: %s", what, raw)
		}
	}
	code, obj, _ := f.send("POST", base, hooks, `{"name":"teams","url":"https://flujos.example.com/workflows/abc?sig=FIRMA-secreta_123","format":"teams"}`)
	if code != 201 || obj["url"] != "https://flujos.example.com/…" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	check("crear", obj)
	id := obj["id"].(string)
	if ev, _ := obj["events"].([]any); len(ev) == 0 || ev[0] == "*" {
		t.Fatalf("un chat recibe solo excepciones: %v", obj["events"])
	}
	for _, path := range []string{base, base + "/" + id} {
		code, obj, _ := f.send("GET", path, hooks, "")
		if code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
		check(path, obj)
		if code, _, _ := f.send("GET", path, rd, ""); code != 403 {
			t.Fatalf("%s sin project.settings: %d", path, code)
		}
	}
	// Cambiar otra cosa conserva la dirección.
	code, obj, _ = f.send("PATCH", base+"/"+id, hooks, `{"name":"teams 2"}`)
	if code != 200 || obj["url"] != "https://flujos.example.com/…" {
		t.Fatalf("editar: %d %v", code, obj)
	}
	check("editar", obj)
}
