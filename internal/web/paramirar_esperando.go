package web

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// «Se unirán solas», en «Para mirar»: las propuestas que la persona (o un agente suyo) dejó con «Unir cuando pase» y todavía
// esperan. No son avisos: salen mientras la petición está viva y no cuentan en el contador de la bandeja.

// InboxWaiting es una fila de «Se unirán solas».
type InboxWaiting struct {
	Project string // organización/proyecto
	Href    string
	Title   string
	Number  int
	Version int
	Agent   string // el agente que la pidió, si no fue la persona
}

// inboxWaitingMeta es la segunda línea de una fila: dónde está, qué versión se pidió y quién la dejó si no fue la persona.
func inboxWaitingMeta(w InboxWaiting) string {
	s := w.Project + " #" + strconv.Itoa(w.Number) + ", versión " + strconv.Itoa(w.Version) + ": se une cuando pase la verificación"
	if w.Agent != "" {
		s += ". La dejó pedida @" + w.Agent
	}
	return s
}

// inboxWaiting lee las filas. Solo las de proyectos que la persona ve hoy, con la misma regla que /propuestas; los proyectos se
// leen únicamente si hay algo que enseñar (la bandeja se refresca sola cada poco). proyecto es el filtro de la bandeja.
func (s *Server) inboxWaiting(ctx context.Context, u store.User, proyecto string) ([]InboxWaiting, error) {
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
	refs := map[uuid.UUID]ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = ProjectRef{Org: org, Project: p}
		}
	}
	var out []InboxWaiting
	for _, w := range list {
		ref, ok := refs[w.Project]
		if !ok {
			continue
		}
		name := ref.Org.Slug + "/" + ref.Project.Slug
		if proyecto != "" && name != proyecto {
			continue
		}
		out = append(out, InboxWaiting{Project: name, Href: ref.Base() + "/propuestas/" + strconv.Itoa(w.Number), Title: w.Title,
			Number: w.Number, Version: w.Version, Agent: w.Agent})
	}
	return out, nil
}
