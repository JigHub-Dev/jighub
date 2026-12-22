package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Al actualizar, nada de lo que ya estaba guardado sale por correo (20261231310500), tampoco a quien tenía encendidos los
// inmediatos sin dirección de avisos ni con el resumen semanal de la primera semana. Lo de después, sí.
func TestAlActualizarNoSaleNadaAnterior(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	email := "ana@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: u.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: u.ID, EmailImmediate: true, Digest: "dia"}); err != nil {
		t.Fatal(err)
	}
	aviso := func(kind, urgency, detail string) int64 {
		t.Helper()
		n, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u.ID, Kind: kind, Urgency: urgency, Title: kind, Detail: []byte(detail)})
		if err != nil {
			t.Fatal(err)
		}
		return n.ID
	}
	pendientes := func() (ids []int64) {
		t.Helper()
		rows, err := q.ListPendingEmail(ctx, store.ListPendingEmailParams{Ahora: pgtype.Timestamptz{Time: time.Now(), Valid: true}, MaxFilas: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		return ids
	}
	for _, k := range []string{"mencion", "decision", "reparo", "aprobacion", "incidente"} {
		aviso(k, "inmediata", `{}`)
	}
	viejo := aviso("seguridad", "inmediata", `{}`)
	if _, err := pool.Exec(ctx, "UPDATE notifications SET created_at = $1 WHERE id = $2", time.Now().Add(-48*time.Hour), viejo); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = 20261231310500"); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if got := pendientes(); len(got) != 0 {
		t.Fatalf("salen avisos anteriores a la actualización: %v", got)
	}

	nuevo := aviso("mencion", "inmediata", `{}`)
	semanal := aviso("digest-seguidos", "resumen", `{}`)
	if got := pendientes(); len(got) != 1 || got[0] != nuevo {
		t.Fatalf("sale lo nuevo y no el resumen de la semana anterior a actualizar: %v", got)
	}
	if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: "correo_desde", Value: time.Now().Add(-8 * 24 * time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if got := pendientes(); len(got) != 2 {
		t.Fatalf("pasada la semana, el resumen (%d) sale: %v", semanal, got)
	}
}
