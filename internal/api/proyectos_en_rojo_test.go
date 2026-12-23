package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los rojos salen según la última corrida de cada proyecto, y solo de lo que quien llama puede leer.
func TestProyectosEnRojoPorAPI(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	run := func(p store.Project, ms int64, ok bool, tip int64) {
		t.Helper()
		if err := f.q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: ms, Ok: ok, Scope: "full", Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	run(f.pub, 1_000, true, 3)
	run(f.pub, 2_000, false, 4)
	run(f.pub, 3_000, false, 5)
	run(f.priv, 1_000, false, 9)
	cata, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "cata", DisplayName: "CATA"})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/user/red-projects"
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
	read := func(query string, u store.User) (int, string) {
		t.Helper()
		code, obj, _, _ := f.get(path+query, f.token(t, u, u, authz.ProjectRead))
		raw, _ := json.Marshal(obj)
		return code, string(raw)
	}
	code, got := read("", f.ana)
	if code != 200 || !strings.Contains(got, `"acme/abierto"`) || !strings.Contains(got, `"acme/cerrado"`) || !strings.Contains(got, `"green_tip":3`) {
		t.Fatalf("ana: %d %s", code, got)
	}
	// beto no lee el privado: ni sale ni se delata.
	if code, got = read("?org=acme", f.beto); code != 200 || !strings.Contains(got, `"acme/abierto"`) || strings.Contains(got, "cerrado") {
		t.Errorf("beto: %d %s", code, got)
	}
	// Quien no es de ningún proyecto no tiene rojos suyos; pidiendo la organización, ve el público.
	if code, got = read("", cata); code != 200 || strings.Contains(got, "acme/") {
		t.Errorf("de fuera, lo suyo: %d %s", code, got)
	}
	if code, got = read("?org=acme", cata); code != 200 || !strings.Contains(got, `"acme/abierto"`) || strings.Contains(got, "cerrado") {
		t.Errorf("de fuera, la organización: %d %s", code, got)
	}
	if code, _ = read("?org=no-existe", f.ana); code != 404 {
		t.Errorf("organización que no existe: %d", code)
	}
	run(f.pub, 4_000, true, 6)
	if _, got = read("?org=acme", f.beto); strings.Contains(got, "acme/") {
		t.Errorf("ya en verde: %s", got)
	}
}
