package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Un agente cambia un tablero hasta donde puede la persona que responde por él, borra un campo, opción o iteración con
// valores solo confirmando cuántos se pierden y queda nombrado en la auditoría; sin permiso, o siendo de alguien que no
// puede, recibe un no.
func TestTablerosEdicionConAgente(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	svc := boards.New(f.pool, f.q, iss, l)
	svc.Hook()
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	member := func(u store.User, role string) {
		t.Helper()
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	member(f.ana, "maintainer")
	member(f.beto, "contributor")
	ajeno, err := f.acc.CreateAgent(ctx, f.caller(f.beto), accounts.AgentInput{Handle: "codex-beto"})
	if err != nil {
		t.Fatal(err)
	}
	member(ajeno, "maintainer") // más rol que su responsable no le sirve
	all := []authz.Action{authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead, authz.ProjectComment}
	persona := f.token(t, f.ana, f.ana, all...)
	bot := f.token(t, f.bot, f.ana, all...)
	otro := f.token(t, ajeno, f.beto, all...)
	base := "/api/v1/orgs/acme/boards"

	pide := func(want int, method, path, tok, body string) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, base+path, tok, body)
		if code != want {
			t.Fatalf("%s %s: %d %v, esperaba %d", method, path, code, obj, want)
		}
		return obj
	}
	pide(201, "POST", "", persona, `{"title":"Camino"}`)
	// El agente todavía no es de la organización.
	pide(404, "POST", "/1/views", bot, `{"name":"Mía","layout":"table"}`) // quien no lee el tablero no sabe que existe
	member(f.bot, "maintainer")
	pide(403, "POST", "/1/views", otro, `{"name":"Mía","layout":"table"}`)
	pide(403, "PUT", "/1/rules/assigned", otro, `{"field":"Estado","option":"En curso"}`)

	// opciones
	pide(201, "POST", "/1/fields/Estado/options", bot, `{"name":"En revisión"}`)
	pide(200, "PATCH", "/1/fields/Estado/options/En%20revisi%C3%B3n", bot, `{"color":"7c3aed"}`)
	pide(201, "POST", "/1/fields", bot, `{"name":"Sprint","kind":"iteration","starts_on":"2027-01-04","days":14,"count":1}`)
	pide(201, "POST", "/1/fields/Sprint/iterations", bot, `{"count":1}`)
	pide(200, "PATCH", "/1/fields/Sprint/iterations/Iteraci%C3%B3n%202", bot, `{"days":7}`)
	pide(204, "PATCH", "/1/fields/Sprint", bot, `{"name":"Ciclo"}`)

	// un borrador lo borra el agente; lo que tienen puesto los ítems se borra confirmando cuántos son
	borrador := pide(201, "POST", "/1/items", bot, `{"draft":{"title":"Sobra"}}`)["id"].(string)
	pide(403, "DELETE", "/1/items/"+borrador, otro, "")
	pide(204, "DELETE", "/1/items/"+borrador, bot, "")
	id := pide(201, "POST", "/1/items", bot, `{"draft":{"title":"Idea"}}`)["id"].(string)
	pide(200, "PATCH", "/1/items/"+id, bot, `{"body":"Detalle"}`)
	pide(204, "PUT", "/1/items/"+id+"/values/Ciclo", bot, `{"value":"Iteración 1"}`)
	pide(403, "DELETE", "/1/fields/Estado?confirm_values=1", otro, "")
	pide(422, "DELETE", "/1/fields/Estado", bot, "")
	pide(422, "DELETE", "/1/fields/Estado", persona, "") // tampoco una persona sin confirmar
	pide(422, "DELETE", "/1/fields/Estado/options/Por%20hacer", bot, "")
	pide(422, "DELETE", "/1/fields/Ciclo/iterations/Iteraci%C3%B3n%201?confirm_values=x", bot, "")
	aviso := pide(422, "DELETE", "/1/fields/Ciclo/iterations/Iteraci%C3%B3n%201", bot, "")
	if d, _ := aviso["error"].(map[string]any)["details"].(map[string]any); d["values"] != float64(1) {
		t.Fatalf("recuento: %v", aviso)
	}
	pide(409, "DELETE", "/1/fields/Ciclo/iterations/Iteraci%C3%B3n%201?confirm_values=2", bot, "") // ya no es ese número
	pide(204, "DELETE", "/1/fields/Ciclo/iterations/Iteraci%C3%B3n%201?confirm_values=1", bot, "")
	pide(422, "PUT", "/1/items/"+id+"/archived", bot, "")
	pide(204, "DELETE", "/1/fields/Estado/options/En%20revisi%C3%B3n", bot, "") // nadie la usa
	pide(204, "DELETE", "/1/fields/Ciclo/iterations/Iteraci%C3%B3n%202", bot, "")

	// vistas y reglas
	view := pide(201, "POST", "/1/views", bot, `{"name":"Abiertos","layout":"table","filter":"is:open"}`)["id"].(string)
	pide(200, "PATCH", "/1/views/"+view, bot, `{"name":"Solo abiertos"}`)
	pide(204, "DELETE", "/1/views/"+view, bot, "")
	pide(404, "DELETE", "/1/views/"+view, bot, "")
	pide(204, "PUT", "/1/rules/assigned", bot, `{"field":"Estado","option":"En curso"}`)
	pide(204, "DELETE", "/1/rules/assigned", bot, "")
	pide(422, "PUT", "/1/rules/nada", bot, `{"field":"Estado","option":"En curso"}`)

	// convertir pide además poder abrir issues en el proyecto
	sinComentar := f.token(t, f.bot, f.ana, authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead)
	pide(403, "POST", "/1/items/"+id+"/convert", sinComentar, `{"project":"abierto"}`)
	pide(422, "POST", "/1/items/"+id+"/convert", bot, `{"project":"no-existe"}`)
	if got := pide(200, "POST", "/1/items/"+id+"/convert", bot, `{"project":"abierto"}`); got["type"] != "issue" {
		t.Fatalf("convertir: %v", got)
	}
	pide(422, "PATCH", "/1/items/"+id, bot, `{"title":"x"}`)
	pide(204, "PUT", "/1/items/"+id+"/archived", bot, "")
	if got := pide(200, "GET", "/1/archived", bot, ""); len(got["data"].([]any)) != 1 {
		t.Fatalf("archivados: %v", got)
	}
	pide(403, "GET", "/1/archived", otro, "")
	// Se sigue con cursor, del archivado más reciente al más antiguo.
	segunda := pide(201, "POST", "/1/items", bot, `{"draft":{"title":"Otra"}}`)["id"].(string)
	pide(200, "POST", "/1/items/"+segunda+"/convert", bot, `{"project":"abierto"}`)
	pide(204, "PUT", "/1/items/"+segunda+"/archived", bot, "")
	primera := pide(200, "GET", "/1/archived?limit=1", bot, "")
	sigue, _ := primera["next_cursor"].(string)
	if d := primera["data"].([]any); len(d) != 1 || d[0].(map[string]any)["id"] != segunda || sigue == "" {
		t.Fatalf("primera página: %v", primera)
	}
	resto := pide(200, "GET", "/1/archived?limit=1&cursor="+sigue, bot, "")
	if d := resto["data"].([]any); len(d) != 1 || d[0].(map[string]any)["id"] != id || resto["next_cursor"] != nil {
		t.Fatalf("segunda página: %v", resto)
	}
	pide(400, "GET", "/1/archived?cursor=eA", bot, "")
	pide(204, "DELETE", "/1/items/"+segunda+"/archived", bot, "")
	pide(204, "DELETE", "/1/items/"+segunda, bot, "")
	pide(204, "DELETE", "/1/items/"+id+"/archived", bot, "")
	pide(204, "DELETE", "/1/items/"+id, bot, "") // un issue sigue donde estaba

	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'board.write' AND actor_id = $1 AND actor_kind = 'agent'`, f.bot.ID).Scan(&n); err != nil || n == 0 {
		t.Fatalf("auditoría del agente: %d %v", n, err)
	}

	// Público: se lee sin ser de nadie; escribir sigue pidiendo lo mismo y publicar pide su permiso (boards_publicar_test.go).
	pide(403, "PATCH", "/1", bot, `{"visibility":"public"}`)
	if _, err := f.pool.Exec(ctx, `UPDATE boards SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"", otro} {
		for _, path := range []string{"", "/1", "/1/fields", "/1/items"} {
			if code, _, _ := f.send("GET", base+path, tok, ""); code != 200 {
				t.Fatalf("GET %s público: %d", path, code)
			}
		}
	}
	pide(401, "POST", "/1/views", "", `{"name":"x","layout":"table"}`)
	pide(403, "POST", "/1/views", otro, `{"name":"x","layout":"table"}`)
}
