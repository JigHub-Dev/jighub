package porrevisar

// Las colas de comunidad en «todo lo que espera»: ofrecimientos de ayuda, sugerencias a la wiki, reportes y apelaciones. Son las
// de «Esperan respuesta» de cada proyecto (internal/community), sin lo retenido, que ya lo junta heldPosts.

import (
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/secciones"
)

// Más motivos que solo salen en Waiting.
const (
	KindHelpOffer  = "ofrecimiento" // alguien se ofrece a ayudar y no está decidido
	KindSuggestion = "sugerencia"   // una sugerencia a la wiki sin decidir
	KindReport     = "reporte"      // un reporte abierto en un proyecto que moderas
	KindAppeal     = "apelacion"    // una apelación que puedes resolver
)

var communityKinds = map[string]string{
	community.AwaitingHelpOffer:  KindHelpOffer,
	community.AwaitingSuggestion: KindSuggestion,
	community.AwaitingReport:     KindReport,
	community.AwaitingAppeal:     KindAppeal,
}

// maxQueueProjects son los proyectos con algo en sus colas que se miran de una vez.
const maxQueueProjects = 50

func (w *waiting) queues() error {
	if w.Community == nil {
		return nil
	}
	most := maxQueueProjects
	if w.o.Projects > 0 {
		most = w.o.Projects
	}
	busy, err := w.Community.ProjectsWithQueues(w.ctx, w.ids, most)
	if err != nil || len(busy) == 0 {
		return err
	}
	w.truncated = w.truncated || len(busy) == most
	u, err := w.Q.GetUser(w.ctx, w.actor.ID)
	if err != nil {
		return err
	}
	for _, id := range busy {
		if err := w.queuesOf(id, community.AwaitingMay{Account: &u, Person: true}); err != nil {
			return err
		}
	}
	return nil
}

// queuesOf añade lo de un proyecto que actor puede resolver hoy, con su token.
func (w *waiting) queuesOf(id uuid.UUID, may community.AwaitingMay) error {
	p, ok := w.byID[id]
	if !ok || !w.may(id, authz.ProjectSettings) {
		return nil
	}
	if !secciones.Off(p, secciones.Wiki) && w.may(id, authz.ProjectWiki) && w.may(id, authz.ProjectLand) {
		role, err := w.Authz.ProjectRole(w.ctx, w.actor, authz.ProjectRes(p))
		if err != nil {
			return err
		}
		may.Wiki = role.AtLeast(authz.RoleMaintainer)
	}
	list, err := w.Community.Queues(w.ctx, p, may)
	if err != nil {
		return err
	}
	for i, x := range list {
		kind := communityKinds[x.Reason]
		if kind == "" {
			continue
		}
		key := x.Key
		if key == "" {
			key = strconv.Itoa(i)
		}
		w.add(Item{Kind: kind, Project: id, Number: int(x.Number), ID: kind + " " + key, Title: x.TitleIn(w.ctx), Author: x.Author,
			Since: x.Since, Path: x.Path})
	}
	return nil
}
