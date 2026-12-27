package web

// Las cadenas de propuestas al día solas (proposals/puesta_al_dia.go): lo que la web pone a proposals y corre la cola.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jobs"
	"jighub/internal/rls"
)

// wireRestacks conecta las cadenas con la cola.
func (s *Server) wireRestacks() {
	s.props.SetRestackQueue(func(ctx context.Context, tx pgx.Tx, project uuid.UUID, number int) error {
		if s.jobs == nil {
			return nil
		}
		return jobs.EnqueueRestack(ctx, s.jobs, tx, jobs.RestackArgs{ProjectID: project, Number: number})
	})
}

// RunRestack es el trabajo de la cola (jobs.Restacker).
func (s *Server) RunRestack(ctx context.Context, a jobs.RestackArgs, last bool) error {
	p, err := s.q.GetProjectByID(rls.Maintenance(ctx, "cadenas al día: el proyecto de la propuesta"), a.ProjectID) // idioma: no (registro)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil // su nombre en jig está en duda: el barrido la vuelve a pedir
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	if s.auth.EnterpriseAdminOnly {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	return s.props.RestackChain(ctx, p, a.Number, last)
}

// ChainsBehind es lo que mira el barrido (jobs.Restacker).
func (s *Server) ChainsBehind(ctx context.Context) ([]jobs.RestackArgs, error) {
	rows, err := s.props.ChainsBehind(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]jobs.RestackArgs, len(rows))
	for i, r := range rows {
		out[i] = jobs.RestackArgs{ProjectID: r.ProjectID, Number: int(r.Number)}
	}
	return out, nil
}
