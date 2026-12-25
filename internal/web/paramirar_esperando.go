package web

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// «Se unirán solas», en «Para mirar»: las propuestas que la persona (o un agente suyo) dejó con «Unir cuando pase» y todavía
// esperan. No son avisos: salen mientras la petición está viva y no cuentan en el contador de la bandeja.

// inboxWaiting lee las filas. Solo las de proyectos que la persona ve hoy, con la misma regla que /propuestas; los proyectos se
// leen únicamente si hay algo que enseñar (la bandeja se refresca sola cada poco). proyecto es el filtro de la bandeja.
func (s *Server) inboxWaiting(ctx context.Context, u store.User, proyecto string) ([]vrevision.InboxWaiting, error) {
	list, err := s.props.WaitingFor(ctx, u.ID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	visible, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		return nil, err
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		return nil, err
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
		}
	}
	// Con el cupo lleno, las de proyectos que no se enseñan pueden haber dejado fuera a las demás: se piden solo las que sí.
	if len(list) >= proposals.MaxWaiting {
		var shown []uuid.UUID
		for id, ref := range refs {
			if proyecto == "" || ref.Org.Slug+"/"+ref.Project.Slug == proyecto {
				shown = append(shown, id)
			}
		}
		if len(shown) == 0 {
			return nil, nil
		}
		if list, err = s.props.WaitingFor(ctx, u.ID, shown...); err != nil {
			return nil, err
		}
	}
	var out []vrevision.InboxWaiting
	for _, w := range list {
		ref, ok := refs[w.Project]
		if !ok {
			continue
		}
		name := ref.Org.Slug + "/" + ref.Project.Slug
		if proyecto != "" && name != proyecto {
			continue
		}
		out = append(out, vrevision.InboxWaiting{Project: name, Href: ref.Base() + "/propuestas/" + strconv.Itoa(w.Number), Title: w.Title,
			Number: w.Number, Version: w.Version, Agent: w.Agent})
	}
	return out, nil
}
