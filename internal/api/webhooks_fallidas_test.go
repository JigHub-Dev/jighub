package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Reenviar en tanda las fallidas pasa lo mismo que reenviar una: ni el agente que la pide ni el que puso el destino sacan lo
// de un proyecto que no ven. Además pide el webhook encendido, y lo que ya llegó no se repite.
func TestReenviarLasFallidasDeUnWebhook(t *testing.T) {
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
	code, obj, _ := f.send("POST", orgHooks, owner, `{"name":"h","url":"`+rcv.srv.URL+`/h","events":["issue.opened"]}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	hook := obj["id"].(string)
	one := orgHooks + "/" + hook
	for _, p := range []store.Project{f.pub, f.priv} {
		wh.Emit(ctx, webhooks.Event{Org: f.org, Project: p, Type: webhooks.IssueOpened, Actor: "ana", Data: map[string]any{"number": 1, "title": "x"}})
	}
	// El receptor estuvo caído: las dos se dieron por perdidas.
	lose := func() {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `UPDATE webhook_deliveries SET state = 'failed' WHERE webhook_id = $1::uuid`, hook); err != nil {
			t.Fatal(err)
		}
	}
	lose()
	batch := func(tok, body string) (int, map[string]any, []any) {
		t.Helper()
		code, obj, _ := f.send("POST", one+"/redeliver-failed", tok, body)
		data, _ := obj["data"].([]any)
		return code, obj, data
	}
	total := func() (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM webhook_deliveries WHERE webhook_id = $1::uuid`, hook).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if code, obj, data := batch(owner, `{"dry_run":true}`); code != 200 || len(data) != 2 || obj["remaining"] != float64(2) {
		t.Fatalf("simulacro de la dueña: %d %v", code, obj)
	}
	// El agente que no ve el privado ni lo cuenta, y enviar le está negado como al reenviar una.
	if code, obj, data := batch(bot, `{"dry_run":true}`); code != 200 || len(data) != 1 || obj["remaining"] != float64(1) {
		t.Fatalf("simulacro del agente: %d %v", code, obj)
	}
	if code, obj, _ := batch(bot, ""); code != 403 {
		t.Fatalf("un agente que no ve todo no reenvía: %d %v", code, obj)
	}
	// Apagado no sale nada; reenviar una suelta sigue pudiéndose.
	if code, obj, _ := f.send("PATCH", one, owner, `{"active":false}`); code != 200 {
		t.Fatalf("apagar: %d %v", code, obj)
	}
	if code, obj, _ := batch(owner, ""); code != 409 || errCode(obj) != "conflict" || total() != 2 {
		t.Fatalf("apagado: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", one, owner, `{"active":true}`); code != 200 {
		t.Fatalf("encender: %d %v", code, obj)
	}
	// Con el destino puesto por el agente, lo del privado no sale ni lo pide la dueña.
	if _, err := f.pool.Exec(ctx, `UPDATE webhooks SET agent_authors = ARRAY[$2::uuid] WHERE id = $1::uuid`, hook, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	code, obj, data := batch(owner, "")
	if code != 202 || len(data) != 1 || obj["remaining"] != float64(0) || total() != 3 {
		t.Fatalf("limitado: %d %v", code, obj)
	}
	if code, obj, data := batch(owner, ""); code != 202 || len(data) != 0 || total() != 3 {
		t.Fatalf("lo que ya llegó no se repite: %d %v", code, obj)
	}
	if code, obj, _ := batch(owner, `{"since":"ayer"}`); code != 422 {
		t.Fatalf("fecha inventada: %d %v", code, obj)
	}
	if code, _, arr := f.send("GET", one+"/deliveries?state=failed", owner, ""); code != 200 || len(arr) != 2 {
		t.Fatalf("filtro por estado: %d %v", code, arr)
	}
	if code, obj, _ := f.send("GET", one+"/deliveries?state=rotas", owner, ""); code != 422 {
		t.Fatalf("estado inventado: %d %v", code, obj)
	}
}
