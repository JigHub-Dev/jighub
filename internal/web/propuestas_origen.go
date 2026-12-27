package web

import (
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// propMoved solo dice algo a quien puede leer este proyecto y traer a la copia de la que salió (proposals.OriginMoved).
func (s *Server) propMoved(ctx context.Context, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal, checks []proposals.Check) *vbase.PropMoved {
	if u == nil {
		return nil
	}
	m := s.props.OriginMoved(ctx, ref.Project, pr, checks, func(ctx context.Context, act authz.Action, p store.Project) bool {
		if act == authz.ProjectRead {
			return s.canViewThere(ctx, p, u)
		}
		return s.can(ctx, u, act, vbase.ProjectRef{Project: p})
	})
	if m == nil {
		return nil
	}
	return &vbase.PropMoved{Behind: int(m.Behind), Derived: m.Path(), Href: "/" + m.Path() + "/traer"}
}

// propSources son, de los proyectos de origen de esas propuestas, los que puede ver quien mira. Pueden ser de otras
// organizaciones; las consultas son las mismas para una propuesta que para una página entera. Si algo falla, no se nombra ninguno.
func (s *Server) propSources(ctx context.Context, r *http.Request, u *store.User, prs ...proposals.Proposal) map[uuid.UUID]vbase.ProjectRef {
	var ids []uuid.UUID
	for _, pr := range prs {
		if pr.Source != nil && !slices.Contains(ids, pr.Source.ProjectID) {
			ids = append(ids, pr.Source.ProjectID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx = rls.Maintenance(ctx, "propuestas entre proyectos: de dónde viene cada una, solo lo que puede ver quien mira") // idioma: no (interno)
	ps, err := s.authz.VisibleAmong(ctx, actorOf(u), ids)
	if err != nil {
		s.logErr(r, err)
		return nil
	}
	if len(ps) == 0 {
		return nil
	}
	seen := make([]uuid.UUID, len(ps))
	for i, p := range ps {
		seen[i] = p.ID
	}
	rows, err := s.q.ListOrgSlugsOfProjects(ctx, seen)
	if err != nil {
		s.logErr(r, err)
		return nil
	}
	orgs := make(map[uuid.UUID]string, len(rows))
	for _, o := range rows {
		orgs[o.ID] = o.OrgSlug
	}
	out := make(map[uuid.UUID]vbase.ProjectRef, len(ps))
	for _, p := range ps {
		if slug := orgs[p.ID]; slug != "" {
			out[p.ID] = vbase.ProjectRef{Org: store.Organization{ID: p.OrgID, Slug: slug}, Project: p}
		}
	}
	return out
}

func propOriginOf(pr proposals.Proposal, seen map[uuid.UUID]vbase.ProjectRef) *vbase.PropOrigin {
	switch {
	case pr.SourceGone:
		return &vbase.PropOrigin{Gone: true}
	case pr.Source == nil:
		return nil
	}
	ref, ok := seen[pr.Source.ProjectID]
	if !ok {
		return &vbase.PropOrigin{}
	}
	return &vbase.PropOrigin{Name: ref.Org.Slug + "/" + ref.Project.Slug, Base: ref.Base(), Trunk: pr.Source.Trunk, From: pr.Source.From, To: pr.Source.To}
}

// propOriginRev anota de qué versión es el rango cuando la que se mira no lo trajo (se escribió aquí o se puso al día): la
// propuesta guarda el de la última versión que vino de otro proyecto.
func (s *Server) propOriginRev(ctx context.Context, r *http.Request, pr proposals.Proposal, o *vbase.PropOrigin) {
	if o == nil || o.Name == "" {
		return
	}
	revs, err := s.props.Revisions(ctx, pr)
	if err != nil {
		s.logErr(r, err)
		return
	}
	for _, v := range slices.Backward(revs) {
		if v.Source == pr.Source.ProjectID {
			if v.Rev != pr.Rev {
				o.Rev = v.Rev
			}
			return
		}
	}
}
