package api_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

func TestAPIMarcarAvisos(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{}) // las rutas de avisos las registra SetTools
	ctx := context.Background()
	var id int64
	if err := f.pool.QueryRow(ctx, `INSERT INTO notifications (user_id, kind, urgency, subject, title) VALUES ($1, 'mention', 'resumen', 's', 'Te mencionan') RETURNING id`, f.ana.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/user/notifications/" + strconv.FormatInt(id, 10)
	mine := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	readOnly := f.token(t, f.ana, f.ana, authz.UserRead)
	other := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserNotifications)
	agent := f.token(t, f.bot, f.ana, authz.UserRead, authz.UserNotifications)

	if code, obj, _ := f.send("PUT", path, readOnly, `{"state":"hecha"}`); code != http.StatusForbidden {
		t.Fatalf("sin user.notifications no se marca: %d %v", code, obj)
	}
	for name, token := range map[string]string{"otra cuenta": other, "un agente de la dueña": agent} {
		if code, obj, _ := f.send("PUT", path, token, `{"state":"hecha"}`); code != http.StatusNotFound {
			t.Fatalf("%s no lo marca: %d %v", name, code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"state":"borrada"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("estado que no existe: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"state":"hecha"}`); code != http.StatusOK || obj["state"] != "hecha" {
		t.Fatalf("marcar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"state":"vista"}`); code != http.StatusOK || obj["state"] != "hecha" {
		t.Fatalf("vista no reabre una hecha: %d %v", code, obj)
	}
	// Guardar y quitar: mismo permiso, va sin state, y una hecha no se guarda.
	if code, obj, _ := f.send("PUT", path, mine, `{"saved":true}`); code != http.StatusOK || obj["saved"] != false {
		t.Fatalf("una hecha no se guarda: %d %v", code, obj)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE notifications SET state = 'nueva', done_at = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("PUT", path, readOnly, `{"saved":true}`); code != http.StatusForbidden {
		t.Fatalf("sin user.notifications no se guarda: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, other, `{"saved":true}`); code != http.StatusNotFound {
		t.Fatalf("lo ajeno no se guarda: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, mine, `{"saved":true,"state":"hecha"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("los dos a la vez: %d %v", code, obj)
	}
	for _, want := range []bool{true, false} {
		if code, obj, _ := f.send("PUT", path, mine, `{"saved":`+strconv.FormatBool(want)+`}`); code != http.StatusOK || obj["saved"] != want || obj["state"] != "nueva" {
			t.Fatalf("saved=%v: %d %v", want, code, obj)
		}
	}
}
