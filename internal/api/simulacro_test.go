package api_test

import (
	"context"
	"maps"
	"testing"

	"github.com/jackc/pgx/v5"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// foto resume cada tabla (filas y md5 de su contenido): dos fotos iguales son que no se escribió nada.
func (f *fixture) foto(t *testing.T) map[string]string {
	t.Helper()
	ctx := context.Background()
	rows, err := f.pool.Query(ctx, `SELECT quote_ident(table_name) FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		t.Fatalf("tablas: %d %v", len(names), err)
	}
	out := map[string]string{}
	for _, name := range names {
		var sum string
		if err := f.pool.QueryRow(ctx, `SELECT count(*)::text || ' ' || coalesce(md5(string_agg(fila_::text, E'\n' ORDER BY fila_::text)), '') FROM `+name+` AS fila_`).Scan(&sum); err != nil {
			t.Fatal(name, err)
		}
		out[name] = sum
	}
	return out
}

// sinEscribir corre fn y falla si alguna tabla cambió, diciendo cuáles.
func (f *fixture) sinEscribir(t *testing.T, fn func()) {
	t.Helper()
	before := f.foto(t)
	fn()
	after := f.foto(t)
	if maps.Equal(before, after) {
		return
	}
	for name, sum := range after {
		if before[name] != sum {
			t.Errorf("el simulacro escribió en %s: %q → %q", name, before[name], sum)
		}
	}
	t.FailNow()
}

// dry_run en issues en lote: el mismo informe (qué cambiaría, qué está ya así y qué fallaría) y ninguna tabla cambia, tampoco
// al transferir. Lo que no se sabe simular se niega.
func TestIssueBulkDryRun(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetTools(api.Tools{Labels: labels.New(f.q, conv.New(f.pool, f.q))}) // leer las etiquetas siembra las de siempre antes de la foto
	src := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	for _, title := range []string{"uno", "dos"} {
		if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"`+title+`","body":"texto"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/comments", maint, `{"body":"un comentario"}`); code != 201 {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[2],"action":"close"}`); code != 200 {
		t.Fatalf("cerrar el segundo: %d %v", code, obj)
	}
	f.get(src+"/issues", maint)
	f.get(src+"/labels", maint)

	f.sinEscribir(t, func() {
		code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[1,2,99],"action":"close","dry_run":true}`)
		if code != 200 || obj["dry_run"] != true || len(obj["done"].([]any)) != 1 || len(obj["skipped"].([]any)) != 1 || len(obj["failed"].([]any)) != 1 {
			t.Fatalf("cerrar: %d %v", code, obj)
		}
		for _, body := range []string{
			`{"numbers":[1,2],"action":"reopen","dry_run":true}`,
			`{"numbers":[1],"action":"assign","value":"ana","dry_run":true}`,
			`{"numbers":[1],"action":"status","value":"doing","dry_run":true}`,
			`{"numbers":[1],"action":"label","value":"bug","dry_run":true}`,
			`{"numbers":[1],"action":"due_on","value":"2030-01-02","dry_run":true}`,
		} {
			code, obj, _ := f.send("POST", src+"/issues/bulk", maint, body)
			// «bug» puede no ser del juego de etiquetas: entonces se rechaza como al aplicar, y tampoco escribe.
			if code != 200 && code != 422 {
				t.Fatalf("%s: %d %v", body, code, obj)
			}
		}
		code, obj, _ = f.send("POST", src+"/issues/bulk", maint, `{"numbers":[1,99],"action":"transfer","value":"cerrado","dry_run":true}`)
		if code != 200 || len(obj["done"].([]any)) != 1 || len(obj["failed"].([]any)) != 1 || obj["moved"] != nil {
			t.Fatalf("transferir: %d %v", code, obj)
		}
		if x := obj["transfers"].([]any)[0].(map[string]any); x["number"].(float64) != 1 || x["comments"].(float64) != 1 {
			t.Fatalf("lo que viaja: %v", x)
		}
		if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[1],"action":"parent","value":"2","dry_run":true}`); code != 422 {
			t.Fatalf("sin simulacro: %d %v", code, obj)
		}
	})
	// Los mismos permisos que al aplicar (fuera de la foto: una negativa sí se apunta en la auditoría de accesos).
	if code, obj, _ := f.send("POST", src+"/issues/bulk", noLand, `{"numbers":[1],"action":"close","dry_run":true}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, obj)
	}
	before := f.foto(t)
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[1],"action":"close"}`); code != 200 {
		t.Fatalf("de verdad: %d %v", code, obj)
	}
	if maps.Equal(before, f.foto(t)) {
		t.Fatal("la foto no ve los cambios: la prueba no probaría nada")
	}
}

// dry_run en ítems de tablero en lote: ni cierra, ni pone valores, ni (con un agente) deja su línea de auditoría.
func TestBoardBulkDryRun(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	svc := boards.New(f.pool, f.q, iss, l)
	svc.Hook()
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	cp := conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: f.pub.Slug}
	if _, err := iss.Create(ctx, cp, conv.User(f.ana.ID, "ana"), issues.CreateInput{Title: "El login falla"}); err != nil {
		t.Fatal(err)
	}
	all := []authz.Action{authz.OrgRead, authz.OrgProjectCreate, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	persona := f.token(t, f.ana, f.ana, all...)
	bot := f.token(t, f.bot, f.ana, all...)
	base := "/api/v1/orgs/acme/boards"
	if code, obj, _ := f.send("POST", base, persona, `{"title":"Camino"}`); code != 201 {
		t.Fatalf("tablero: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/1/items", persona, `{"issue":"abierto#1"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/1/items", persona, `{"draft":{"title":"Idea"}}`)
	if code != 201 {
		t.Fatalf("borrador: %d %v", code, obj)
	}
	items := `"items":["abierto#1","` + obj["id"].(string) + `"]`
	if _, err := iss.Create(ctx, cp, conv.User(f.ana.ID, "ana"), issues.CreateInput{Title: "Fuera del tablero"}); err != nil {
		t.Fatal(err)
	}
	f.get(base+"/1/items", persona)
	f.get(base+"/1/items", bot)

	f.sinEscribir(t, func() {
		code, obj, _ := f.send("POST", base+"/1/items/bulk", bot, `{`+items+`,"action":"close","dry_run":true}`)
		if code != 200 || obj["dry_run"] != true || obj["changed"].(float64) != 1 || len(obj["failed"].([]any)) != 1 {
			t.Fatalf("cerrar: %d %v", code, obj)
		}
		code, obj, _ = f.send("POST", base+"/1/items/bulk", bot, `{`+items+`,"action":"field","field":"Estado","value":"En curso","dry_run":true}`)
		if code != 200 || obj["changed"].(float64) != 2 {
			t.Fatalf("campo: %d %v", code, obj)
		}
		// añadir por búsqueda: lo que ya está no entra, y no se añade nada
		code, obj, _ = f.send("POST", base+"/1/items/matching", bot, `{"project":"abierto","query":"is:open","dry_run":true}`)
		if code != 200 || obj["dry_run"] != true || obj["added"].(float64) != 1 || obj["already"].(float64) != 1 || len(obj["numbers"].([]any)) != 1 {
			t.Fatalf("por búsqueda: %d %v", code, obj)
		}
		// un valor que no sirve se rechaza como al aplicar
		if code, obj, _ := f.send("POST", base+"/1/items/bulk", bot, `{`+items+`,"action":"field","field":"Estado","value":"no-existe","dry_run":true}`); code != 422 {
			t.Fatalf("valor malo: %d %v", code, obj)
		}
	})
	before := f.foto(t)
	if code, obj, _ := f.send("POST", base+"/1/items/bulk", bot, `{`+items+`,"action":"close"}`); code != 200 || obj["changed"].(float64) != 1 {
		t.Fatalf("de verdad: %d %v", code, obj)
	}
	if maps.Equal(before, f.foto(t)) {
		t.Fatal("la foto no ve los cambios")
	}
}

// dry_run en hitos de organización: dice en qué proyectos crearía, cambiaría o cerraría y no escribe nada.
func TestOrgMilestoneDryRun(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetReleases(api.ReleaseTools{}) // las rutas de hitos de organización
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	f.maintains(t, f.ana, f.pub)
	const url = "/api/v1/orgs/acme/milestones"
	if code, obj, _ := f.send("POST", url, maint, `{"action":"create","title":"v1","projects":["abierto"]}`); code != 200 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	f.get(url, maint)
	count := func(o map[string]any, key string) int {
		list, _ := o[key].([]any)
		return len(list)
	}
	f.sinEscribir(t, func() {
		for _, x := range []struct {
			body                    string
			done, unchanged, failed int
		}{
			{`{"action":"create","title":"v1","projects":["abierto","cerrado","nadie"],"dry_run":true}`, 1, 1, 1},
			{`{"action":"close","title":"v1","dry_run":true}`, 1, 0, 0},
			{`{"action":"edit","title":"v1","due_on":"2099-03-01","dry_run":true}`, 1, 0, 0},
		} {
			code, obj, _ := f.send("POST", url, maint, x.body)
			if code != 200 || obj["dry_run"] != true || count(obj, "done") != x.done || count(obj, "unchanged") != x.unchanged || count(obj, "failed") != x.failed {
				t.Fatalf("%s: %d %v", x.body, code, obj)
			}
		}
		if code, obj, _ := f.send("POST", url, maint, `{"action":"edit","title":"v1","due_on":"mañana","dry_run":true}`); code != 422 {
			t.Fatalf("fecha mala: %d %v", code, obj)
		}
	})
}

// dry_run en «todo hecho»: cuenta lo que cerraría y no cierra nada.
func TestAllDoneDryRun(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{})
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title)
		VALUES ($1, $2, 'mention', 'resumen', 'x', 'te mencionan')`, f.ana.ID, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	mine := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	f.get("/api/v1/user/notifications", mine)
	f.sinEscribir(t, func() {
		code, obj, _ := f.send("POST", "/api/v1/user/notifications/done-all", mine, `{"dry_run":true}`)
		if code != 200 || obj["dry_run"] != true || obj["done"].(float64) != 1 {
			t.Fatalf("simulacro: %d %v", code, obj)
		}
	})
	if code, obj, _ := f.send("POST", "/api/v1/user/notifications/done-all", mine, `{}`); code != 200 || obj["done"].(float64) != 1 {
		t.Fatalf("de verdad, después: %d %v", code, obj)
	}
}
