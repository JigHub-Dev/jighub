package proposals_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Cerrar y borrar esperan cerrojos que pueden durar minutos: quien quedó suspendida entretanto ya no cierra ni borra.
func TestSuspendidaNoCierraNiBorra(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	abierta, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	cerrada, err := svc.Create(ctx, p, ana, readme("dos"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, ana, cerrada.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).SetUserDisabled(ctx, store.SetUserDisabledParams{ID: ana.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, ana, abierta.Number, proposals.ReasonAuthor, ""); !proposals.IsUserError(err) {
		t.Errorf("cerrar: %v", err)
	}
	if err := svc.Purge(ctx, ana, cerrada.ID); !proposals.IsUserError(err) {
		t.Errorf("borrar: %v", err)
	}
	if rows, err := svc.Charged(ctx, &ana.ID, nil); err != nil || len(rows) != 2 {
		t.Errorf("no se borró nada: %d %v", len(rows), err)
	}
}

// Quien deja de pagar una propuesta mientras el borrado espera no recibe un «borrado» sin que se borre nada.
func TestBorrarLoQueYaNoPagaNoDiceBorrado(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, ana, pr.Number, proposals.ReasonAuthor, ""); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	hold, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	var pid int32
	if err := hold.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, "SELECT 1 FROM proposals WHERE id = $1 FOR UPDATE", pr.ID); err != nil {
		t.Fatal(err)
	}
	purged := make(chan error, 1)
	go func() { purged <- svc.Purge(ctx, ana, pr.ID) }()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))", pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("el borrado no llegó a esperar")
		}
	}
	// Mientras espera, lo pasa a pagar otra cuenta.
	if _, err := hold.Exec(ctx, "UPDATE proposal_revisions SET charged_user = $2 WHERE proposal_id = $1", pr.ID, carmen.ID); err != nil {
		t.Fatal(err)
	}
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-purged; !proposals.IsUserError(err) {
		t.Errorf("borrar: %v", err)
	}
	if rows, err := svc.Charged(ctx, &carmen.ID, nil); err != nil || len(rows) != 1 {
		t.Errorf("no se borró nada: %d %v", len(rows), err)
	}
}

// Unir espera memoria y cerrojos: a quien le quitaron el permiso entretanto ya no une ni llega a escribir en jig.
func TestSinPermisoAlTomarLosCerrojosNoUne(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	// La petición pasó la comprobación de la ruta; el rol cambia antes de que Unir tome los cerrojos.
	setRole(t, q, p, carmen, "reader")
	tip := fj.tips["app"]
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "ya no tiene permiso") {
		t.Errorf("unir: %v", err)
	}
	if fj.tips["app"] != tip {
		t.Errorf("no se escribió nada: @%d, estaba @%d", fj.tips["app"], tip)
	}
	if got, err := svc.Get(ctx, p, pr.Number); err != nil || got.State != proposals.StateOpen {
		t.Errorf("sigue abierta: %+v %v", got.State, err)
	}
}

// El proyecto se relee con los cerrojos tomados: si pasó a privado entretanto, el rol de la organización ya no cuenta.
func TestPasadoAPrivadoAlTomarLosCerrojosNoUne(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: p.OrgID, UserID: carmen.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	version := revOf(ctx, svc, p, pr.Number)
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	// p sigue diciendo «public», como lo leyó la petición al empezar.
	tip := fj.tips["app"]
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, version); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "ya no tiene permiso") {
		t.Errorf("unir: %v", err)
	}
	if fj.tips["app"] != tip {
		t.Errorf("no se escribió nada: @%d, estaba @%d", fj.tips["app"], tip)
	}
}

// Lo mismo si lo archivaron o lo borraron mientras se esperaba: no une, y contesta lo que corresponde.
func TestArchivadoOBorradoAlTomarLosCerrojosNoUne(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	version, tip := revOf(ctx, svc, p, pr.Number), fj.tips["app"]
	if _, err := q.ArchiveProject(ctx, store.ArchiveProjectParams{ID: p.ID, ArchivedBy: &carmen.ID}); err != nil {
		t.Fatal(err)
	}
	// p no dice que esté archivado, como lo leyó la petición al empezar.
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, version); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "archivado") {
		t.Errorf("archivado: %v", err)
	}
	// Se borra con «Unir» ya esperando el cerrojo.
	unlock := svc.LockProposal(pr.ID)
	merged := make(chan error, 1)
	go func() {
		_, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, version)
		merged <- err
	}()
	time.Sleep(time.Second) // bastante menos que lo que «Unir» espera al cerrojo
	_, err = pool.Exec(ctx, "DELETE FROM projects WHERE id = $1", p.ID)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-merged; !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("borrado: %v", err)
	}
	if fj.tips["app"] != tip {
		t.Errorf("no se escribió nada: @%d, estaba @%d", fj.tips["app"], tip)
	}
}
