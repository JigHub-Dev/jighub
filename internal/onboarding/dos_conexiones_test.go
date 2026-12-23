package onboarding_test

// En la nube y con PROJECT_CREATION=admin, quién puede escribir en jig se lee de la base. Los cinco sitios que dan algo con el
// cerrojo de la organización tomado lo leen por su transacción: con un pool de dos conexiones y muchas peticiones a la vez
// ninguno se queda esperando una tercera.

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/oauthsrv"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/secret"
	"jighub/internal/store"
)

func TestCincoSitiosConDosConexionesYSoloAdministracion(t *testing.T) {
	e := buildEnv(t) // sin t.Parallel: la restricción es de todo el proceso
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, err := e.q.GetUserByHandle(e.ctx, "admin")
	must(err)
	must(e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: admin.ID, Role: string(authz.RoleMaintainer)}))
	project := func(slug string) store.Project {
		t.Helper()
		p, err := e.q.CreateProject(e.ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		return p
	}
	const n = 8 // por debajo del tope de intentos de código por cuenta
	origin := project("origen")
	// Al aprobar una máquina, quien administra la instalación solo ofrece los proyectos suyos.
	must(e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: origin.ID, UserID: &admin.ID, Role: string(authz.RoleMaintainer), CreatedBy: &admin.ID}))
	var assignable []store.Project
	for i := range n {
		assignable = append(assignable, project(fmt.Sprintf("probar-%d", i)))
	}
	runner, err := e.q.CreateRunner(e.ctx, store.CreateRunnerParams{OrgID: e.org.ID, OwnerUserID: admin.ID, Name: "propio", Jkt: "jkt-propio", PublicJwk: json.RawMessage(`{}`)})
	must(err)
	app, err := e.q.GetOAuthAppByClientID(e.ctx, oauthsrv.ClientRunner)
	must(err)
	code := func(i int) string { return "BCDFGHJ" + string("BCDFGHJK"[i]) }
	for i := range n {
		must(e.q.CreateDeviceCode(e.ctx, store.CreateDeviceCodeParams{DeviceHash: secret.Hash(fmt.Sprint("d", i)), UserHash: secret.Hash(code(i)), AppID: app.ID,
			Jkt: fmt.Sprint("jkt-", i), PublicJwk: json.RawMessage(`{}`), Ip: "203.0.113.9", IntervalS: 5,
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(10 * time.Minute), Valid: true}}))
	}

	two := dbtest.CloudPoolSize(t, e.db, 2)
	joined := store.New(db.Joined{Pool: two})
	authz.RestrictCode(joined)
	t.Cleanup(func() { authz.RestrictCode(nil) })
	az := authz.New(joined)
	acc := accounts.New(two, az)
	rn := runners.New(two, az, nil)
	oa := oauthsrv.New(two, az, "https://hub.example.com")
	oa.Runners = rn
	com := community.New(two, joined)
	on := &onboarding.Service{Pool: two, Q: joined, Authz: az, JD: e.svc.JD, Policy: e.svc.Policy, WorkDir: e.svc.WorkDir,
		MasterKey: e.svc.MasterKey, MaxRepoBytes: e.svc.MaxRepoBytes}
	who := e.caller(admin)

	// Con la fila de la organización tomada desde fuera, las dos conexiones acaban esperándola dentro de su transacción; al
	// soltarla, la primera que entre lee quién puede escribir en jig sin ninguna libre.
	juntas := func(t *testing.T, call func(ctx context.Context, i int) error) {
		t.Helper()
		hold, err := e.db.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(context.Background()) }()
		var pid int32
		if err := hold.QueryRow(context.Background(), "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		if _, err := hold.Exec(context.Background(), "SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE", e.org.ID); err != nil {
			t.Fatal(err)
		}
		// Como una petición web: la organización y quién actúa (lo pide la puerta del cliente de jigd).
		ctx, cancel := context.WithTimeout(authz.WithActor(rls.WithOrg(context.Background(), e.org.ID), func() authz.Actor { return who.Actor }), 30*time.Second)
		defer cancel()
		errs := make(chan error, n)
		for i := range n {
			go func() { errs <- call(ctx, i) }()
		}
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var waiting bool
			if err := e.db.QueryRow(context.Background(), "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting && two.Stat().AcquiredConns() == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("las dos conexiones no llegaron al cerrojo (tomadas: %d)", two.Stat().AcquiredConns())
			}
		}
		time.Sleep(100 * time.Millisecond)
		if err := hold.Rollback(context.Background()); err != nil {
			t.Fatal(err)
		}
		failed := 0
		for range n {
			if err := <-errs; err != nil {
				failed++
				if failed == 1 {
					t.Error(err)
				}
			}
		}
		if failed > 0 {
			t.Errorf("fallaron %d de %d; esperas de conexión vencidas: %d", failed, n, two.Stat().CanceledAcquireCount())
		}
	}

	t.Run("dar un proyecto a un runner", func(t *testing.T) {
		juntas(t, func(ctx context.Context, i int) error { return rn.Assign(ctx, who, runner.ID, assignable[i].ID) })
	})
	t.Run("aprobar un runner", func(t *testing.T) {
		juntas(t, func(ctx context.Context, i int) error {
			_, err := oa.ApproveDevice(ctx, who, oauthsrv.DeviceApproval{Code: code(i), ProjectIDs: []uuid.UUID{origin.ID}, RunnerName: fmt.Sprint("maquina-", i)})
			return err
		})
	})
	t.Run("registrar un proyecto que ya está en jig", func(t *testing.T) {
		juntas(t, func(ctx context.Context, i int) error {
			slug := fmt.Sprintf("registrado-%d", i)
			_, err := acc.CreateProject(ctx, who, e.org, slug, slug, "", slug, authz.VisPrivate)
			return err
		})
	})
	t.Run("derivar", func(t *testing.T) {
		juntas(t, func(ctx context.Context, i int) error {
			_, err := com.Derive(ctx, community.DeriveInput{Origin: origin, Target: e.org, Slug: fmt.Sprintf("derivado-%d", i), By: admin.ID})
			return err
		})
	})
	t.Run("crear un proyecto", func(t *testing.T) {
		juntas(t, func(ctx context.Context, i int) error {
			_, err := on.Create(ctx, who, onboarding.NewProject{Org: e.org, Name: fmt.Sprintf("nuevo-%d", i), Visibility: authz.VisPrivate})
			return err
		})
	})
}
