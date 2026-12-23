package api_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Varios avisos a la vez: cada uno con su resultado; el de otra cuenta falla sin detener a los demás.
func TestAPIAvisosEnLote(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{}) // las rutas de avisos las registra SetTools
	ctx := context.Background()
	add := func(user any) string {
		t.Helper()
		var id int64
		if err := f.pool.QueryRow(ctx, `INSERT INTO notifications (user_id, kind, urgency, subject, title) VALUES ($1, 'sancion', 'inmediata', 's', 'x') RETURNING id`, user).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return strconv.FormatInt(id, 10)
	}
	one, two, other := add(f.ana.ID), add(f.ana.ID), add(f.beto.ID)
	mine := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	const path = "/api/v1/user/notifications/bulk"

	code, obj, _ := f.send("POST", path, mine, `{"ids":["`+one+`","`+two+`","`+one+`","`+other+`","nada"],"state":"hecha"}`)
	if code != http.StatusOK {
		t.Fatalf("lote: %d %v", code, obj)
	}
	done, failed := obj["done"].([]any), obj["failed"].([]any)
	if len(done) != 2 || done[0].(map[string]any)["state"] != "hecha" || len(failed) != 2 {
		t.Fatalf("resultado: %v", obj)
	}
	for _, x := range failed {
		if x.(map[string]any)["code"] != "not_found" {
			t.Errorf("fallo: %v", x)
		}
	}
	for name, body := range map[string]string{
		"sin ids":     `{"state":"hecha"}`,
		"sin cambio":  `{"ids":["1"]}`,
		"dos cambios": `{"ids":["1"],"state":"hecha","saved":true}`,
	} {
		if code, obj, _ := f.send("POST", path, mine, body); code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %v", name, code, obj)
		}
	}
	if code, _, _ := f.send("POST", path, f.token(t, f.ana, f.ana, authz.UserRead), `{"ids":["1"],"state":"hecha"}`); code != http.StatusForbidden {
		t.Errorf("sin permiso: %d", code)
	}
}
