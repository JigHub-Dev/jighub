package web

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"jighub/internal/jobs"
	"jighub/internal/store"
)

// SetJobs conecta la cola de trabajos en segundo plano (River). Sin ella, lo que se calcularía en la cola (la autoría por
// línea) se calcula en la misma petición.
func (s *Server) SetJobs(rc *river.Client[pgx.Tx]) {
	s.jobs = rc
	if s.cfg.OSV && s.deps != nil { // revisar una propuesta con un ecosistema nuevo pide su base
		s.deps.Want = jobs.WantOSV(rc)
	}
}

func (s *Server) enqueueBlame(ctx context.Context, p store.Project, rel string, vtx uint64) error {
	if s.jobs == nil {
		return errors.New("sin cola de trabajos") // idioma: no
	}
	return jobs.EnqueueBlame(ctx, s.jobs, jobs.BlameFileArgs{ProjectID: p.ID, Path: rel, Tx: vtx})
}
