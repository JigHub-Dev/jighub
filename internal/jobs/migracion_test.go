package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

func TestMigrateArgsPideColaPropiaYNoSeDuplica(t *testing.T) {
	a := MigrateArgs{MigrationID: uuid.New()}
	if a.Kind() != "migrate_project" || (SweepMigrationsArgs{}).Kind() != "sweep_migrations" {
		t.Errorf("tipos de trabajo: %q, %q", a.Kind(), SweepMigrationsArgs{}.Kind())
	}
	o := a.InsertOpts()
	if o.Queue != QueueMigrate || o.MaxAttempts != 4 || !o.UniqueOpts.ByArgs || len(o.UniqueOpts.ByState) == 0 {
		t.Errorf("opciones = %+v", o)
	}
	// Un trabajo en espera (límite de peticiones, importación del código en marcha) sigue vivo: no se puede encolar otro encima.
	for _, st := range []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled} {
		found := false
		for _, have := range o.UniqueOpts.ByState {
			found = found || have == st
		}
		if !found {
			t.Errorf("la unicidad debe cubrir el estado %s", st)
		}
	}
	if d := (&migrateWorker{}).Timeout(nil); d < time.Hour {
		t.Errorf("una migración grande tarda horas: plazo %v", d)
	}
}

func TestRegisterMigrationsAgregaTrabajadoresYElBarridoDeTokens(t *testing.T) {
	periodic := registerMigrations(river.NewWorkers(), &migrate.Service{})
	if len(periodic) != 1 {
		t.Fatalf("trabajos periódicos = %d, quería 1 (el barrido de tokens vencidos)", len(periodic))
	}
}

// migrationRow crea la fila de una migración a proyecto nuevo cuyo código lo trae una importación que la prueba termina a mano.
func migrationRow(t *testing.T, q *store.Queries) (store.Migration, store.ProjectImport) {
	t.Helper()
	ctx := context.Background()
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	// Quien migra tiene que poder crear proyectos en la organización.
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	imp, err := q.CreateImport(ctx, store.CreateImportParams{ID: uuid.New(), OrgID: org.ID, RequestedBy: &u.ID, SourceUrl: "https://github.com/acme/app.git", History: true,
		Slug: "nuevo", Name: "nuevo", Visibility: "private", JigdProject: "equipo-nuevo"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := q.CreateMigration(ctx, store.CreateMigrationParams{ID: uuid.New(), OrgID: org.ID, RequestedBy: &u.ID, Provider: "github", Source: "github.com/acme/app",
		Repo: "acme/app", Pieces: []string{migrate.PieceCode, migrate.PieceLabels}, IncludeClosed: true, Target: migrate.TargetNew, Slug: "nuevo", Name: "nuevo",
		Visibility: "private", ImportID: &imp.ID})
	if err != nil {
		t.Fatal(err)
	}
	return m, imp
}

func migrationJob(id uuid.UUID, attempt int) *river.Job[MigrateArgs] {
	return &river.Job[MigrateArgs]{JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: 4}, Args: MigrateArgs{MigrationID: id}}
}

func TestTrabajoDeMigracion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	w := &migrateWorker{svc: &migrate.Service{Pool: pool, Q: q, Authz: authz.New(q)}}

	// Una migración que ya no existe (se borró la organización) no es un error: el trabajo termina.
	if err := w.Work(ctx, migrationJob(uuid.New(), 1)); err != nil {
		t.Errorf("migración inexistente: %v", err)
	}

	// Mientras el código sigue importándose, el trabajo se pospone sin gastar un intento.
	m, imp := migrationRow(t, q)
	err := w.Work(ctx, migrationJob(m.ID, 1))
	var snooze *rivertype.JobSnoozeError
	if !errors.As(err, &snooze) || snooze.Duration <= 0 {
		t.Fatalf("debía posponerse con JobSnooze: %v", err)
	}
	if got, err := q.GetMigration(ctx, m.ID); err != nil || got.State != migrate.StRunning {
		t.Errorf("tras posponerse sigue en marcha: %s, %v", got.State, err)
	}

	// Si la importación falla, la migración falla y el trabajo termina bien: reintentarlo no arreglaría nada.
	if _, err := q.FinishImport(ctx, store.FinishImportParams{ID: imp.ID, State: onboarding.StFailed, Detail: "Falló"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Work(ctx, migrationJob(m.ID, 1)); err != nil {
		t.Fatalf("un fallo permanente no se reintenta: %v", err)
	}
	if got, err := q.GetMigration(ctx, m.ID); err != nil || got.State != migrate.StFailed || got.ErrorCode != "codigo" {
		t.Errorf("migración = %s (%s), %v", got.State, got.ErrorCode, err)
	}
	// Despertada otra vez, ya no hace nada.
	if err := w.Work(ctx, migrationJob(m.ID, 2)); err != nil {
		t.Errorf("trabajo sobre una migración terminada: %v", err)
	}
}
