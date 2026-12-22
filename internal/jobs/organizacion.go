package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// ProjectOrgsArgs es el repaso de D102: le dice a jig de qué organización es cada proyecto que todavía no lo sabe (recién
// creado, importado o derivado, cambiado de organización, o que falló la vez anterior).
type ProjectOrgsArgs struct{}

// Kind implementa river.JobArgs.
func (ProjectOrgsArgs) Kind() string { return "project_orgs" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (ProjectOrgsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCare) }

// WithProjectOrgs activa el repaso. issuer es el `iss` de los tokens de jighub, el mismo que traen sus runners.
func WithProjectOrgs(issuer string) Option { return func(o *options) { o.issuer = issuer } }

type projectOrgsWorker struct {
	periodicDefaults[ProjectOrgsArgs]
	q      store.Querier
	jd     *jigd.Client
	issuer string
}

func (w *projectOrgsWorker) Work(ctx context.Context, _ *river.Job[ProjectOrgsArgs]) error {
	ctx = authz.AsSystem(ctx) // pone jig al día con lo que jighub ya decidió: no actúa por nadie
	// Un jigd sin la capacidad sigue igual que antes: no se le envía nada ni se apunta nada, y al actualizarlo entra solo.
	if ok, err := w.jd.SupportsProjectOrg(ctx); err != nil || !ok {
		return err
	}
	projects, err := w.q.ListProjectsWithoutJigOrg(ctx, w.issuer)
	if err != nil {
		return err
	}
	var failed []error
	responsible := map[uuid.UUID]string{}
	// Un nombre de jig registrado en dos organizaciones (solo lo hace la administración) es de la fila más antigua: la lista
	// llega por antigüedad. Sin esto el proyecto pasaría a las máquinas de la última.
	owned := map[string]bool{}
	for _, p := range projects {
		if responsible[p.OrgID] == "" {
			if responsible[p.OrgID], err = tokens.OrgResponsible(ctx, w.q, p.OrgID); err != nil {
				return err
			}
		}
		org := tokens.JigOrg(responsible[p.OrgID])
		told := w.issuer + " " + org
		// En duda o desligada, ese nombre en jig puede ser de otro proyecto (D27): no se le dice nada hasta que se decida.
		if p.JigdDoubtMs != nil || accounts.Replaced(p.JigdProject) || owned[p.JigdProject] {
			continue
		}
		owned[p.JigdProject] = true
		if p.JigOrg != nil && *p.JigOrg == told {
			continue
		}
		if err := w.jd.SetProjectOrg(ctx, p.JigdProject, org, w.issuer); errors.Is(err, jigd.ErrUnavailable) || ctx.Err() != nil {
			return err // los que faltan, en la pasada siguiente
		} else if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", p.JigdProject, err))
			continue
		}
		if err := w.q.SetProjectJigOrg(ctx, store.SetProjectJigOrgParams{ID: p.ID, JigOrg: &told}); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		slog.Warn("jig no tomó la organización de algunos proyectos; se reintenta", "cuántos", len(failed), "primero", failed[0])
	}
	return nil
}

func registerProjectOrgs(workers *river.Workers, q store.Querier, jd *jigd.Client, issuer string) *river.PeriodicJob {
	river.AddWorker(workers, &projectOrgsWorker{q: q, jd: jd, issuer: issuer})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return ProjectOrgsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
