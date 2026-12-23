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

func TestBoardMyViewsAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgProjectCreate)
	reader := f.token(t, f.beto, f.beto, authz.OrgRead)
	noOrg := f.token(t, f.beto, f.beto, authz.ProjectRead)
	base := "/api/v1/orgs/acme/boards"
	if code, _, _ := f.send("POST", base, maint, `{"title":"Plan","visibility":"internal"}`); code != 201 {
		t.Fatalf("tablero: %d", code)
	}
	mine := base + "/1/my-views"
	def := base + "/1/default-view"
	count := func(table string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	shared := count("board_views")

	// Basta leer el tablero; sin token, o sin org.read, no.
	if code, _, _ := f.send("POST", mine, "", `{"name":"x","layout":"table"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _ := f.send("POST", mine, noOrg, `{"name":"x","layout":"table"}`); code < 400 {
		t.Fatalf("sin org.read: %d", code)
	}
	code, obj, _ := f.send("POST", mine, reader, `{"name":"  Lo mío ","layout":"table","filter":" is:open ","columns":["title"]}`)
	if code != 201 || obj["name"] != "Lo mío" || obj["filter"] != "is:open" || obj["mine"] != true {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)

	for body, want := range map[string]int{
		`{"name":" ","layout":"table"}`:                                              422,
		`{"name":"x","layout":"otro"}`:                                               422,
		`{"nombre":"x","layout":"table"}`:                                            400,
		`{"name":"x","layout":"table","filter":"` + strings.Repeat("a", 5000) + `"}`: 422,
	} {
		if code, _, _ := f.send("POST", mine, reader, body); code != want {
			t.Fatalf("validación %.40s: %d, se esperaba %d", body, code, want)
		}
	}

	if code, _, _ := f.send("PUT", def, reader, `{"view":"`+id+`"}`); code != 204 {
		t.Fatalf("por omisión: %d", code)
	}
	code, obj, _ = f.send("PATCH", mine+"/"+id, reader, `{"name":"Abiertos","desc":true}`)
	if code != 200 || obj["name"] != "Abiertos" || obj["filter"] != "is:open" || obj["desc"] != true || obj["default"] != true {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	// Un cambio con algo inválido no escribe nada.
	if code, _, _ := f.send("PATCH", mine+"/"+id, reader, `{"name":"Otro","scale":"siglos"}`); code != 422 {
		t.Fatalf("escala: %d", code)
	}
	if n := count("board_user_views WHERE name = 'Abiertos'"); n != 1 {
		t.Fatalf("no cambia a medias: %d", n)
	}

	// La de otra persona no existe, tampoco para quien mantiene.
	for _, call := range [][3]string{{"PATCH", mine + "/" + id, `{"name":"robada"}`}, {"DELETE", mine + "/" + id, ""}, {"PUT", def, `{"view":"` + id + `"}`}, {"DELETE", mine + "/no-es-id", ""}} {
		if code, _, _ := f.send(call[0], call[1], maint, call[2]); code != 404 {
			t.Fatalf("%s %s de otra: %d", call[0], call[1], code)
		}
	}
	if n := count("board_view_defaults"); n != 1 {
		t.Fatalf("elegidas: %d", n)
	}

	for range boards.MaxMyViews - 1 {
		if code, _, _ := f.send("POST", mine, reader, `{"name":"v","layout":"board"}`); code != 201 {
			t.Fatalf("hasta el tope: %d", code)
		}
	}
	if code, _, _ := f.send("POST", mine, reader, `{"name":"de más","layout":"board"}`); code != 422 {
		t.Fatalf("tope: %d", code)
	}

	if code, _, _ := f.send("DELETE", mine+"/"+id, reader, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	if n := count("board_view_defaults"); n != 0 {
		t.Fatalf("borrar la elegida la quita: %d", n)
	}
	if n := count("board_views"); n != shared {
		t.Fatalf("las del tablero no cambian: %d de %d", n, shared)
	}

	// Un agente guarda las suyas si su responsable lee el tablero; las de él no existen para nadie más.
	bot := f.token(t, f.bot, f.ana, authz.OrgRead)
	if code, _, _ := f.send("POST", mine, bot, `{"name":"x","layout":"table"}`); code < 400 {
		t.Fatalf("agente fuera de la organización: %d", code)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("POST", mine, bot, `{"name":"Del agente","layout":"table"}`)
	if code != 201 || obj["mine"] != true {
		t.Fatalf("el agente guarda la suya: %d %v", code, obj)
	}
	suya := mine + "/" + obj["id"].(string)
	for _, tok := range []string{maint, reader} {
		if code, _, _ := f.send("PATCH", suya, tok, `{"name":"robada"}`); code != 404 {
			t.Fatalf("la del agente es suya: %d", code)
		}
	}
	if code, _, _ := f.send("DELETE", suya, f.otroAgente(t), ""); code < 400 {
		t.Fatalf("agente de otro dueño: %d", code)
	}
	if code, _, _ := f.send("DELETE", suya, bot, ""); code != 204 {
		t.Fatalf("el agente borra la suya: %d", code)
	}
}
