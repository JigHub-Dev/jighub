package web

// /orgs/{org}/enjambre: cómo va cada proyecto de la organización, en una pantalla (internal/panorama). Solo salen los proyectos
// de los que quien mira es miembro. Lo arma lo mismo que GET /api/v1/orgs/{org}/swarm.

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/panorama"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/enjambre", s.needUser(s.orgSwarmPage))
	})
}

func (s *Server) orgSwarmPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, &u) {
		s.notFound(w, r)
		return
	}
	rep, err := panorama.Load(ctx, s.pool, s.authz, swarmReportActor(r, u), org, time.Now())
	if err != nil {
		slog.ErrorContext(ctx, "enjambre de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.RevisionUnionNoArmamos.T(ctx), textos.RevisionUnionFalloLectura.T(ctx))
		return
	}
	vm := vrevision.OrgSwarmVM{Org: org, R: rep,
		Page: s.pageFor(w, r, u, textos.RevisionUnionEnjambreDe.T(ctx, org.Name), "", vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.BarraEnjambre.T(ctx)})}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vrevision.OrgSwarmView(vm))
}

// recordNow anota lo que el vigilante acaba de leer de un proyecto, para la pantalla de su organización.
func (s *Server) recordNow(ctx context.Context, p store.Project, f jigd.Folders, in *jigd.Incident, approvals, held int) {
	if s.pool == nil {
		return
	}
	now := time.Now()
	scripts := s.scriptsHeld(ctx, p, f.Tip, now)
	if err := panorama.Save(ctx, s.pool, p.ID, f, in, approvals, held, scripts, now); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "vivo: no se pudo anotar cómo está el proyecto", "proyecto", p.Slug, "error", err)
	}
}

// stillNow confirma los proyectos que siguen como los dejó recordNow.
func (s *Server) stillNow(ctx context.Context, projects []uuid.UUID) {
	if s.pool == nil {
		return
	}
	if err := panorama.Confirm(ctx, s.pool, projects, time.Now()); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "vivo: no se pudieron confirmar los proyectos sin novedades", "error", err)
	}
}

const (
	// scriptsEvery es cada cuánto se vuelven a mirar las tareas que esperan, con la punta quieta.
	scriptsEvery = time.Minute
	// scriptsSince es hasta cuándo atrás cuenta el aviso de que una tarea esperaba.
	scriptsSince = 90 * 24 * time.Hour
)

type scriptsRead struct {
	tip uint64
	At  time.Time `json:"-"`
	N   int       `json:"-"`
}

// scriptsHeld son las tareas de un proyecto que no corren hasta que alguien las apruebe. Como en «Lo que espera de mí», solo se
// pregunta a jig si el proyecto avisó de alguna; si jig no contesta, vale lo último leído.
func (s *Server) scriptsHeld(ctx context.Context, p store.Project, tip uint64, now time.Time) int {
	runs := s.TaskRuns()
	if runs == nil || p.JigdUnlinkedName != nil || p.ArchivedAt.Valid {
		return 0
	}
	var last scriptsRead
	if v, ok := s.vivo.scripts.Load(p.ID); ok {
		last = v.(scriptsRead)
		if last.tip == tip && now.Sub(last.At) < scriptsEvery {
			return last.N
		}
	}
	noisy, err := s.q.ListProjectsWithEventsOfKind(ctx, store.ListProjectsWithEventsOfKindParams{ProjectIds: []uuid.UUID{p.ID},
		Kind: string(notify.KindTaskHold), Since: pgtype.Timestamptz{Time: now.Add(-scriptsSince), Valid: true}, MaxRows: 1})
	n := 0
	if err == nil && len(noisy) > 0 {
		n, err = runs.WaitingApproval(authz.AsSystem(ctx), p)
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.WarnContext(ctx, "vivo: no se pudieron mirar las tareas que esperan", "proyecto", p.Slug, "error", err)
		}
		n = last.N
	}
	s.vivo.scripts.Store(p.ID, scriptsRead{tip: tip, At: now, N: n})
	return n
}
