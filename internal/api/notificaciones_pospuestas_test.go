package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un aviso pospuesto no es «abierto»: la API no lo lista hasta que vence, salvo con ?snoozed=true, y entonces dice hasta cuándo.
func TestNotificationsRespectSnoozed(t *testing.T) {
	f := setup(t)
	f.withTools(t) // la ruta de avisos se registra con las herramientas
	ctx := context.Background()
	mk := func(title string) int64 {
		n, err := f.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: f.beto.ID, ProjectID: &f.pub.ID, Kind: "aprobacion", Urgency: "inmediata",
			Subject: title, Title: title, Href: "/acme/abierto/aprobaciones", Detail: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		return n.ID
	}
	mk("abierto")
	snoozed := mk("pospuesto")
	vencido := mk("vencido")
	for id, interval := range map[int64]string{snoozed: "1 hour", vencido: "-1 hour"} {
		if _, err := f.pool.Exec(ctx, `UPDATE notifications SET snoozed_until = now() + $2::interval WHERE id = $1`, id, interval); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE notifications SET saved_at = now() WHERE id = $1`, vencido); err != nil {
		t.Fatal(err)
	}
	tk := f.token(t, f.beto, f.beto, authz.UserRead)

	titles := func(arr []any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, x := range arr {
			m := x.(map[string]any)
			out[m["title"].(string)] = m
		}
		return out
	}
	code, _, arr := f.send("GET", "/api/v1/user/notifications", tk, "")
	got := titles(arr)
	if code != 200 || len(got) != 2 || got["abierto"] == nil || got["vencido"] == nil || got["pospuesto"] != nil {
		t.Fatalf("por defecto sale lo abierto y lo ya vencido, no lo pospuesto: %d %v", code, got)
	}
	if got["vencido"]["saved"] != true || got["vencido"]["snoozed_until"] != nil || got["abierto"]["saved"] != false {
		t.Errorf("campos de guardado y posposición: %v", got)
	}
	var want string
	if err := f.pool.QueryRow(ctx, `SELECT o.slug || '/' || p.slug FROM projects p JOIN organizations o ON o.id = p.org_id WHERE p.id = $1`, f.pub.ID).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if got["abierto"]["project"] != want {
		t.Errorf("el aviso nombra organización/proyecto: %v, esperaba %q", got["abierto"]["project"], want)
	}
	code, _, arr = f.send("GET", "/api/v1/user/notifications?snoozed=true", tk, "")
	got = titles(arr)
	if code != 200 || len(got) != 3 || got["pospuesto"]["snoozed_until"] == nil {
		t.Fatalf("con ?snoozed=true sale también lo pospuesto, con su hora: %d %v", code, got)
	}
}
