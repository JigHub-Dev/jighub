package web

// «Lo que mandaste a otros» (/enviado, community/enviado.go): en qué quedó lo de la persona y sus agentes en proyectos donde
// no es miembro, separado por a quién le toca mover.

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /enviado", s.needUser(s.sentPage))
	})
}

const sentPath = "/enviado"

var sentKindNames = map[string]string{
	community.SentProposal: "Propuesta", community.SentIssue: "Issue", community.SentDiscussion: "Discusión",
	community.SentHeld: "En espera", community.SentOffer: "Ofrecimiento", community.SentClaim: "Tarea apartada",
}

// sentForeign son los proyectos ajenos con algo de u que u puede leer.
func (s *Server) sentForeign(ctx context.Context, u store.User) (map[uuid.UUID]vbase.ProjectRef, []uuid.UUID, error) {
	candidates, err := s.com.SentProjects(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	var ids []uuid.UUID
	for _, id := range candidates {
		if len(ids) == community.SentMaxProjects {
			break
		}
		p, err := s.q.GetProjectByID(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if p.JigdDoubtMs != nil {
			continue
		}
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return nil, nil, err
		}
		ref := vbase.ProjectRef{Org: org, Project: p}
		if !s.can(ctx, &u, authz.ProjectRead, ref) || s.authz.Member(ctx, actorOf(&u), authz.ProjectRes(p)) {
			continue
		}
		refs[id] = ref
		ids = append(ids, id)
	}
	return refs, ids, nil
}

func (s *Server) sentPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	fail := func(err error) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo que mandaste", err.Error())
	}
	refs, ids, err := s.sentForeign(ctx, u)
	if err != nil {
		fail(err)
		return
	}
	list, err := s.com.Sent(ctx, u, ids)
	if err != nil {
		fail(err)
		return
	}
	vm := vbase.SentVM{Page: s.liteUser(w, r, &u, "mis-propuestas", "Lo que mandaste a otros", vbase.Crumb{Label: "Lo que mandaste a otros"})}
	for _, g := range []struct{ turn, Title, icon string }{
		{community.SentYours, "Te toca", "circle-dot"},
		{community.SentTheirs, "Esperan respuesta", "clock"},
		{community.SentDone, "Terminado en los últimos 30 días", "circle-check"},
	} {
		group := vbase.SentGroupVM{Title: g.Title, Icon: g.icon}
		for _, it := range list {
			if it.Turn != g.turn {
				continue
			}
			ref := refs[it.Project]
			row := vbase.SentRowVM{Project: ref.Org.Slug + "/" + ref.Project.Slug, ProjectHref: ref.Base(), Kind: sentKindNames[it.Kind],
				Title: it.Title, Href: ref.Base() + it.Path, By: it.By, Agent: it.By != u.Handle, Item: it}
			if it.Number > 0 {
				row.Ref = "#" + vbase.ItoaC(it.Number)
			}
			group.Rows = append(group.Rows, row)
		}
		if len(group.Rows) > 0 {
			vm.Groups = append(vm.Groups, group)
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	s.render(w, r, http.StatusOK, vbase.SentView(vm))
}
