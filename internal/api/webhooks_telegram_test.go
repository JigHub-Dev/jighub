package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// El token del bot entra y no vuelve a salir; sin project.settings no se crea ni se ve. No se manda nada a Telegram.
func TestElTokenDeTelegramNoVuelve(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	base := "/api/v1/projects/acme/abierto/webhooks"
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	hooks := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	const key = "AAAAbbbbCCCCddddEEEEffff_gggg-hhh"
	body := `{"name":"tg","format":"telegram","token":"123456:` + key + `","chat_id":"-100123"}`
	if code, _, _ := f.send("POST", base, rd, body); code != 403 {
		t.Fatalf("crear sin project.settings: %d", code)
	}
	check := func(what string, v any) {
		t.Helper()
		if raw, _ := json.Marshal(v); strings.Contains(string(raw), key) {
			t.Fatalf("%s devuelve el token: %s", what, raw)
		}
	}
	code, obj, _ := f.send("POST", base, hooks, body)
	if code != 201 || obj["chat_id"] != "-100123" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	check("crear", obj)
	if ev, _ := obj["events"].([]any); len(ev) == 0 || ev[0] == "*" {
		t.Fatalf("un chat recibe solo excepciones: %v", obj["events"])
	}
	id := obj["id"].(string)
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
	code, obj, _ = f.send("PATCH", base+"/"+id, hooks, `{"chat_id":"@guardia"}`)
	if code != 200 || obj["chat_id"] != "@guardia" {
		t.Fatalf("editar: %d %v", code, obj)
	}
	check("editar", obj)
	code, obj, _ = f.send("POST", base+"/"+id+"/rotate-secret", hooks, "")
	if code != 200 {
		t.Fatalf("rotar: %d", code)
	}
	check("rotar", obj)
	if code, obj, _ = f.send("POST", base, hooks, `{"name":"x","format":"telegram","token":"`+key+`","chat_id":"1"}`); code != 422 {
		t.Fatalf("token mal formado: %d", code)
	}
	check("el error", obj)
}
