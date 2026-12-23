package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Informes de estado por la API y jh: se leen con el tablero, los publica quien puede cambiarlo y borrarlos es de una persona.
func TestInformesDeTablero(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	f.maintains(t, f.ana, f.pub)
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	// El agente ve el tablero, para que el no al borrar sea por ser agente.
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	all := []authz.Action{authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead, authz.UserRead}
	person, bot := f.token(t, f.ana, f.ana, all...), f.token(t, f.bot, f.ana, all...)
	reader := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead)
	if code, obj, _ := f.send("POST", "/api/v1/orgs/acme/boards", person, `{"title":"Plan"}`); code != 201 {
		t.Fatalf("tablero: %d %v", code, obj)
	}
	const url = "/api/v1/orgs/acme/boards/1/status-updates"

	if code, obj, _ := f.send("POST", url, reader, `{"status":"on_track"}`); code != 403 {
		t.Fatalf("publicar sin permiso: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", url, person, `{"status":"bien"}`); code != 422 {
		t.Fatalf("estado inventado: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", url, person, `{"status":"at_risk","body":"falta lo de red","target_on":"2099-01-01"}`)
	if code != 201 || obj["status"] != "at_risk" || obj["target_on"] != "2099-01-01" {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	id := obj["id"].(string)
	code, o, _, _ := f.get(url, reader)
	if code != 200 || len(o["data"].([]any)) != 1 {
		t.Fatalf("leer: %d %v", code, o)
	}
	if code, _, _, _ := f.get(url, ""); code != 404 {
		t.Fatalf("un tablero interno sin token: %d", code)
	}
	if code, obj, _ := f.send("DELETE", url+"/"+id, bot, ""); code != 403 {
		t.Fatalf("un agente no borra: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", url+"/"+id, person, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, obj)
	}

	base := f.servidor(t)
	jh := jhDe(t, base, person)
	for _, args := range [][]string{
		{"tablero", "informe", "publicar", "acme", "1", "--estado", "en-plazo", "--texto", "vamos bien"},
		{"tablero", "informes", "acme", "1"},
	} {
		if code, out := jh(args...); code != 0 {
			t.Fatalf("jh %s: %d %s", strings.Join(args, " "), code, out)
		}
	}
	if _, out := jh("tablero", "informes", "acme", "1"); !strings.Contains(out, "vamos bien") || !strings.Contains(out, "en-plazo") {
		t.Fatalf("lista: %s", out)
	}
}
