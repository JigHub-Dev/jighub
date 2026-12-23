package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Un agente no saca por un webhook de organización lo que no puede ver: ni creándolo, ni redirigiéndolo, ni leyendo entregas,
// ni después, cuando pierde el acceso o aparece un proyecto privado. Con acceso a todo, sí, y queda avisado quien responde.
func TestOrgWebhooksDeAgenteSoloLoQueVe(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	ctx := context.Background()
	rcv := newRecv()
	defer rcv.srv.Close()
	owner := f.ownerToken(t, authz.OrgWebhooks)
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, f.bot, f.ana, authz.OrgWebhooks)

	emit := func(p store.Project) {
		wh.Emit(ctx, webhooks.Event{Org: f.org, Project: p, Type: webhooks.IssueOpened, Actor: "ana", Data: map[string]any{"number": 1, "title": "x"}})
	}
	count := func(hook string, p store.Project, state string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM webhook_deliveries WHERE webhook_id = $1::uuid AND project_id = $2 AND state = $3`, hook, p.ID, state).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	create := func(tok, name string) (int, map[string]any) {
		code, obj, _ := f.send("POST", orgHooks, tok, `{"name":"`+name+`","url":"`+rcv.srv.URL+`/`+name+`","events":["issue.opened"]}`)
		return code, obj
	}

	// Sin acceso al privado no crea.
	if code, obj := create(bot, "a"); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("crear sin acceso: %d %v", code, obj)
	}
	// Ni redirige el de una persona: dirección, eventos, secreto, encender y reenviar.
	code, obj := create(owner, "persona")
	if code != 201 {
		t.Fatalf("crear de persona: %d %v", code, obj)
	}
	hook := obj["id"].(string)
	emit(f.pub)
	var delivery string
	if err := f.pool.QueryRow(ctx, `SELECT id::text FROM webhook_deliveries WHERE webhook_id = $1::uuid AND project_id = $2`, hook, f.pub.ID).Scan(&delivery); err != nil {
		t.Fatal(err)
	}
	refused := func(method, path, body string) {
		t.Helper()
		if code, obj, _ := f.send(method, path, bot, body); code != 403 {
			t.Errorf("%s %s %s: %d %v", method, path, body, code, obj)
		}
	}
	one := orgHooks + "/" + hook
	refused("PATCH", one, `{"url":"https://ejemplo.com/otro"}`)
	refused("PATCH", one, `{"events":["*"]}`)
	refused("POST", one+"/rotate-secret", "")
	refused("POST", one+"/deliveries/"+delivery+"/redeliver", "")
	if code, obj, _ := f.send("PATCH", one, owner, `{"active":false}`); code != 200 {
		t.Fatalf("apagar: %d %v", code, obj)
	}
	refused("PATCH", one, `{"active":true}`)
	if code, obj, _ := f.send("PATCH", one, owner, `{"active":true}`); code != 200 {
		t.Fatalf("encender: %d %v", code, obj)
	}
	// Lo que no ensancha, sí.
	if code, obj, _ := f.send("PATCH", one, bot, `{"name":"otro nombre"}`); code != 200 {
		t.Fatalf("cambiar el nombre: %d %v", code, obj)
	}
	// Ni lee las entregas de lo que no ve.
	emit(f.priv)
	var secretDelivery string
	if err := f.pool.QueryRow(ctx, `SELECT id::text FROM webhook_deliveries WHERE webhook_id = $1::uuid AND project_id = $2`, hook, f.priv.ID).Scan(&secretDelivery); err != nil {
		t.Fatal(err)
	}
	if code, _, arr := f.send("GET", one+"/deliveries", bot, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("el agente solo lista lo que ve: %d %v", code, arr)
	}
	if code, _, _ := f.send("GET", one+"/deliveries/"+secretDelivery, bot, ""); code != 404 {
		t.Fatalf("una entrega del privado: %d", code)
	}

	// Con acceso a todo, crea y redirige, con auditoría y aviso a quien responde.
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	code, obj = create(bot, "bot")
	if code != 201 {
		t.Fatalf("crear con acceso: %d %v", code, obj)
	}
	own := obj["id"].(string)
	var audited, told int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_kind = 'webhook' AND resource_id = $1 AND action = $2`, own, audit.WebhookCreated).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("auditoría: %d %v", audited, err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = 'ana' AND detail->>'responsable' = 'ana' AND detail->>'limitado' <> ''`, audit.OrgWebhookNotice).Scan(&told); err != nil || told != 1 {
		t.Fatalf("aviso a quien responde: %d %v", told, err)
	}
	emit(f.priv)
	if n := count(own, f.priv, "delivered"); n != 1 {
		t.Fatalf("con acceso entrega el privado: %d", n)
	}

	// Al perder el acceso, y con un privado nuevo, deja de entregar lo que no ve; lo demás sigue.
	if _, err := f.pool.Exec(ctx, `DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, f.priv.ID, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	later, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "nuevo", Name: "Nuevo", JigdProject: "nuevo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	emit(f.priv)
	emit(later)
	emit(f.pub)
	if a, b, c := count(own, f.priv, "delivered"), count(own, later, "delivered")+count(own, later, "failed"), count(own, f.pub, "delivered"); a != 1 || b != 0 || c != 1 {
		t.Fatalf("tras perder el acceso: privado %d, nuevo %d, público %d", a, b, c)
	}
	// Tampoco reenviando una persona lo que ya estaba guardado: el destino sigue siendo el que puso el agente.
	var old string
	if err := f.pool.QueryRow(ctx, `SELECT id::text FROM webhook_deliveries WHERE webhook_id = $1::uuid AND project_id = $2`, own, f.priv.ID).Scan(&old); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("POST", orgHooks+"/"+own+"/deliveries/"+old+"/redeliver", owner, "")
	if code != 202 || obj["state"] != "failed" || !strings.Contains(obj["error"].(string), "agente") {
		t.Fatalf("reenvío en un webhook limitado: %d %v", code, obj)
	}
	// Una persona escribe el destino: el límite se quita.
	if code, obj, _ := f.send("PATCH", orgHooks+"/"+own, owner, `{"url":"`+rcv.srv.URL+`/de-la-duena"}`); code != 200 {
		t.Fatalf("redirige la dueña: %d %v", code, obj)
	}
	emit(later)
	if n := count(own, later, "delivered"); n != 1 {
		t.Fatalf("con destino de persona entrega todo: %d", n)
	}
}
