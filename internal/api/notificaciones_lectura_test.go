package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Ataque: la API no enseña avisos de un proyecto que la persona ya no lee, ni los guardados antes ni lo que pase después.
func TestAPINoEnsenaAvisosDeLoQueYaNoLee(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(f.q, nil, nil)
	comment := func(key string) {
		t.Helper()
		if _, err := hub.Publish(ctx, notify.Event{Project: f.priv, Kind: notify.KindProposal, Targets: []uuid.UUID{f.beto.ID}, Actor: "ana",
			Subject: "propuesta #" + key, Title: "comentario " + key, Body: "extracto privado", Key: "c:" + key}); err != nil {
			t.Fatal(err)
		}
	}
	tk := f.token(t, f.beto, f.beto, authz.UserRead)
	list := func() int {
		t.Helper()
		code, _, arr := f.send("GET", "/api/v1/user/notifications", tk, "")
		if code != 200 {
			t.Fatalf("HTTP %d", code)
		}
		return len(arr)
	}
	comment("1")
	if n := list(); n != 1 {
		t.Fatalf("con acceso se ve: %d", n)
	}
	if _, err := f.pool.Exec(ctx, "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", f.priv.ID, f.beto.ID); err != nil {
		t.Fatal(err)
	}
	if n := list(); n != 0 {
		t.Fatalf("lo guardado no se enseña a quien no lee: %d", n)
	}
	comment("2")
	var rows int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1", f.beto.ID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("no se guarda un aviso nuevo del proyecto: %d filas", rows)
	}
}
