package web

import (
	"context"
	"net/http"
	"slices"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// PropOrigin es lo que quien mira puede saber del origen de una propuesta entre proyectos. Sin Name no lleva nada del proyecto
// (ni nombre, ni dirección, ni rango): es uno que no puede ver o, con Gone, uno que ya no existe.
type PropOrigin struct {
	Gone     bool
	Name     string // «org/proyecto»
	Base     string // su dirección
	Trunk    string // "" es `principal`
	From, To uint64
	Rev      int // la versión que trajo el rango, si no es la que se mira (0: es esa)
}

// PropMoved es el aviso de que el original avanzó y choca, con adónde ir para traerlo.
type PropMoved struct {
	Behind  int
	Derived string // organización/proyecto
	Href    string // su página de traer
}

// propMoved solo dice algo a quien puede leer este proyecto y traer a la copia de la que salió (proposals.OriginMoved).
func (s *Server) propMoved(ctx context.Context, ref ProjectRef, u *store.User, pr proposals.Proposal, checks []proposals.Check) *PropMoved {
	if u == nil {
		return nil
	}
	m := s.props.OriginMoved(ctx, ref.Project, pr, checks, func(ctx context.Context, act authz.Action, p store.Project) bool {
		if act == authz.ProjectRead {
			return s.canViewThere(ctx, p, u)
		}
		return s.can(ctx, u, act, ProjectRef{Project: p})
	})
	if m == nil {
		return nil
	}
	return &PropMoved{Behind: int(m.Behind), Derived: m.Path(), Href: "/" + m.Path() + "/traer"}
}

// propSources son, de los proyectos de origen de esas propuestas, los que puede ver quien mira. Pueden ser de otras
// organizaciones; las consultas son las mismas para una propuesta que para una página entera. Si algo falla, no se nombra ninguno.
func (s *Server) propSources(ctx context.Context, r *http.Request, u *store.User, prs ...proposals.Proposal) map[uuid.UUID]ProjectRef {
	var ids []uuid.UUID
	for _, pr := range prs {
		if pr.Source != nil && !slices.Contains(ids, pr.Source.ProjectID) {
			ids = append(ids, pr.Source.ProjectID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx = rls.Maintenance(ctx, "propuestas entre proyectos: de dónde viene cada una, solo lo que puede ver quien mira")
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
	out := make(map[uuid.UUID]ProjectRef, len(ps))
	for _, p := range ps {
		if slug := orgs[p.ID]; slug != "" {
			out[p.ID] = ProjectRef{Org: store.Organization{ID: p.OrgID, Slug: slug}, Project: p}
		}
	}
	return out
}

// propOrigenTx son los atributos de un @N del proyecto de origen. El @0 es el proyecto vacío: sin cambio que abrir, no enlaza.
func propOrigenTx(o *PropOrigin, tx uint64) templ.Attributes {
	if tx == 0 {
		return nil
	}
	href := txHref(o.Base, tx)
	if o.Trunk != "" { // el @N es de ese tronco: /ir lo resuelve
		href = o.Base + "/ir?ref=" + qs(jigd.Ref(o.Trunk, tx))
	}
	return templ.Attributes{"href": templ.SafeURL(href), "aria-label": jigd.Ref(o.Trunk, tx) + " de " + o.Name}
}

func propOriginOf(pr proposals.Proposal, seen map[uuid.UUID]ProjectRef) *PropOrigin {
	switch {
	case pr.SourceGone:
		return &PropOrigin{Gone: true}
	case pr.Source == nil:
		return nil
	}
	ref, ok := seen[pr.Source.ProjectID]
	if !ok {
		return &PropOrigin{}
	}
	return &PropOrigin{Name: ref.Org.Slug + "/" + ref.Project.Slug, Base: ref.Base(), Trunk: pr.Source.Trunk, From: pr.Source.From, To: pr.Source.To}
}

// propOriginRev anota de qué versión es el rango cuando la que se mira no lo trajo (se escribió aquí o se puso al día): la
// propuesta guarda el de la última versión que vino de otro proyecto.
func (s *Server) propOriginRev(ctx context.Context, r *http.Request, pr proposals.Proposal, o *PropOrigin) {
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
