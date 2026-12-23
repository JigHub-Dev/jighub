package onboarding_test

import (
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// Programar archiva, cancelar o reabrir lo anula, y solo se borra lo vencido que el trabajo venía viendo.
func TestBorradoProgramado(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	p, err := e.svc.Create(ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "viejo", Visibility: authz.VisPrivate, Initial: onboarding.Initial{Readme: true}})
	if err != nil {
		t.Fatal(err)
	}
	seen := e.visto(p)
	pending := func() *onboarding.ScheduledDeletion {
		t.Helper()
		d, err := e.svc.PendingDeletion(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	run := func(want int) {
		t.Helper()
		if n, err := e.svc.RunDueDeletions(ctx); err != nil || n != want {
			t.Fatalf("cumplir: %d %v, se esperaban %d", n, err, want)
		}
	}
	schedule := func() {
		t.Helper()
		if _, err := e.svc.ScheduleDelete(ctx, e.caller(e.owner), p, "viejo", seen); err != nil {
			t.Fatal(err)
		}
	}
	due := func(unseen string) {
		t.Helper()
		if _, err := e.svc.Pool.Exec(ctx, `UPDATE project_deletions SET delete_at = now() - interval '1 minute', seen_at = now() - $1::interval`, unseen); err != nil {
			t.Fatal(err)
		}
	}
	archived := func() bool {
		t.Helper()
		row, err := e.q.GetProjectByID(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return row.ArchivedAt.Valid
	}

	if _, err := e.svc.ScheduleDelete(ctx, e.caller(e.reader), p, "viejo", seen); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector programa: %v", err)
	}
	if _, err := e.svc.ScheduleDelete(ctx, e.caller(e.owner), p, "otro", seen); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("confirmación equivocada: %v", err)
	}

	if _, err := e.svc.Pool.Exec(ctx, "UPDATE users SET email = 'dueno@ejemplo.test' WHERE id = $1", e.owner.ID); err != nil {
		t.Fatal(err)
	}
	schedule()
	var mails int
	if err := e.svc.Pool.QueryRow(ctx, "SELECT count(*) FROM security_mails WHERE user_id = $1 AND subject LIKE '% se va a borrar'", e.owner.ID).Scan(&mails); err != nil || mails != 1 {
		t.Errorf("correo a los dueños: %d %v", mails, err)
	}
	if d := pending(); d == nil || d.WasArchived || d.By != "dueno" || time.Until(d.DeleteAt) < onboarding.DeletionGrace-time.Hour {
		t.Fatalf("programado: %+v", d)
	}
	if !archived() {
		t.Error("programar no archivó")
	}
	if _, err := e.svc.ScheduleDelete(ctx, e.caller(e.owner), p, "viejo", seen); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("programar dos veces: %v", err)
	}
	run(0) // todavía no vence
	if err := e.svc.CancelDelete(ctx, e.caller(e.reader), p); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector cancela: %v", err)
	}
	if err := e.svc.CancelDelete(ctx, e.caller(e.owner), p); err != nil {
		t.Fatal(err)
	}
	if pending() != nil || archived() {
		t.Error("cancelar no dejó el proyecto como estaba")
	}

	// Reabrir por el camino de siempre también lo anula.
	schedule()
	row, err := e.q.GetProjectByID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Archive(ctx, e.caller(e.owner), row, false); err != nil {
		t.Fatal(err)
	}
	if pending() != nil {
		t.Error("reabrir no anuló el borrado")
	}

	// Vencido pero sin verse en un día (respaldo restaurado): se aplaza.
	schedule()
	due("1 day")
	run(0)
	if d := pending(); d == nil || time.Until(d.DeleteAt) < onboarding.DeletionGrace-time.Hour {
		t.Fatalf("no se aplazó: %+v", d)
	}

	// El margen obligatorio lo cambia un dueño.
	if err := e.svc.SetRequiresGrace(ctx, e.caller(e.reader), e.org, true); accounts.KindOf(err) != accounts.KindForbidden {
		t.Errorf("un lector exige margen: %v", err)
	}
	for range 2 {
		if err := e.svc.SetRequiresGrace(ctx, e.caller(e.owner), e.org, true); err != nil {
			t.Fatal(err)
		}
	}
	if on, err := e.svc.RequiresGrace(ctx, e.org); err != nil || !on {
		t.Errorf("margen: %v %v", on, err)
	}

	due("0 seconds")
	run(1)
	if _, err := e.q.GetProjectByID(ctx, p.ID); err == nil {
		t.Error("el proyecto sigue")
	}
	var told int
	if err := e.svc.Pool.QueryRow(ctx, "SELECT count(*) FROM security_mails WHERE user_id = $1 AND subject LIKE '% se borró'", e.owner.ID).Scan(&told); err != nil || told != 1 {
		t.Errorf("aviso de que se borró: %d %v", told, err)
	}
}
